// Namebuster crawls a website looking for people and turns their names into a
// list of candidate usernames, sorted by how likely they are.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/benbusby/namebuster/internal/crawl"
	"github.com/benbusby/namebuster/internal/extract"
	"github.com/benbusby/namebuster/internal/names"
)

const version = "2.0.0"

const usage = `namebuster %s - from a website to a username list

Usage:
  namebuster [options] <url|file|names>

Examples:
  namebuster http://10.10.10.10                 crawl the whole site
  namebuster corp.htb -o users.txt              same, saving the list
  namebuster corp.htb -names                    only show the people found
  namebuster "Laura Bennett, Ana Ruiz"            build usernames from names
  namebuster staff.pdf -format f.last,flast     read a file, two formats only

Output:
  -o FILE          write usernames to FILE instead of the screen
  -names           print people instead of usernames
  -json            print people, accounts and usernames as JSON
  -format LIST     only these formats, e.g. f.last,flast (default: all)
  -level LEVEL     high, medium or low confidence needed (default: medium)
  -case            also add Capitalised and UPPERCASE variants
  -v               show every request
  -q               no progress, only results

Crawling:
  -passes N        1 links, 2 + hidden paths, 3 + second look (default: 3)
                   more than 3 keeps revisiting while new names appear
  -w FILE          wordlist for hidden paths (default: built in)
  -depth N         how many links deep to go (default: 8)
  -max N           maximum pages to download (default: 1000)
  -t N             parallel requests (default: 10)
  -delay DURATION  wait after each request, e.g. 200ms
  -timeout DURATION  per request (default: 10s)
  -H "K: V"        extra header, repeatable (Cookie, Host...)
  -proxy URL       send traffic through a proxy such as Burp
  -k               accept invalid TLS certificates

Only use it against systems you are authorised to test.
`

type config struct {
	target                  string
	out, format, level      string
	wordlist, proxy         string
	onlyNames, asJSON       bool
	anyCase, verbose, quiet bool
	insecure                bool
	passes, depth, max      int
	threads                 int
	delay, timeout          time.Duration
	headers                 headerList
}

type headerList []string

func (h *headerList) String() string { return strings.Join(*h, ", ") }
func (h *headerList) Set(v string) error {
	if !strings.Contains(v, ":") {
		return errors.New(`headers look like "Name: value"`)
	}
	*h = append(*h, v)
	return nil
}

// parseArgs allows options before and after the target.
func parseArgs(args []string, stderr io.Writer) (config, error) {
	var c config
	fs := flag.NewFlagSet("namebuster", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintf(stderr, usage, version) }
	fs.StringVar(&c.out, "o", "", "")
	fs.StringVar(&c.format, "format", "", "")
	fs.StringVar(&c.level, "level", "medium", "")
	fs.StringVar(&c.wordlist, "w", "", "")
	fs.StringVar(&c.proxy, "proxy", "", "")
	fs.BoolVar(&c.onlyNames, "names", false, "")
	fs.BoolVar(&c.asJSON, "json", false, "")
	fs.BoolVar(&c.anyCase, "case", false, "")
	fs.BoolVar(&c.verbose, "v", false, "")
	fs.BoolVar(&c.quiet, "q", false, "")
	fs.BoolVar(&c.insecure, "k", false, "")
	fs.IntVar(&c.passes, "passes", 3, "")
	fs.IntVar(&c.depth, "depth", 8, "")
	fs.IntVar(&c.max, "max", 1000, "")
	fs.IntVar(&c.threads, "t", 10, "")
	fs.DurationVar(&c.delay, "delay", 0, "")
	fs.DurationVar(&c.timeout, "timeout", 10*time.Second, "")
	fs.Var(&c.headers, "H", "")
	showVersion := fs.Bool("version", false, "")

	var targets []string
	for {
		if err := fs.Parse(args); err != nil {
			return c, err
		}
		if fs.NArg() == 0 {
			break
		}
		targets = append(targets, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *showVersion {
		fmt.Fprintln(stderr, "namebuster", version)
		return c, flag.ErrHelp
	}
	if len(targets) == 0 {
		fs.Usage()
		return c, errors.New("missing target")
	}
	c.target = strings.Join(targets, " ")
	return c, nil
}

var hostRE = regexp.MustCompile(`^(?:[A-Za-z0-9\-]+\.)+[A-Za-z0-9\-]+(?::\d+)?(?:/\S*)?$|^localhost(?::\d+)?(?:/\S*)?$`)

// candidates returns the URLs to try for a target, or nil if it is not a site.
func candidates(target string) []string {
	if l := strings.ToLower(target); strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
		return []string{target}
	}
	if hostRE.MatchString(target) {
		return []string{"http://" + target, "https://" + target}
	}
	return nil
}

func run(args []string, stdout, stderr io.Writer) error {
	cfg, err := parseArgs(args, stderr)
	if err != nil {
		return err
	}
	formats, err := names.SelectFormats(cfg.format)
	if err != nil {
		return err
	}
	min, ok := map[string]int{"high": extract.High, "medium": extract.Medium, "low": extract.Low}[cfg.level]
	if !ok {
		return fmt.Errorf("unknown level %q (use high, medium or low)", cfg.level)
	}
	say := func(format string, a ...interface{}) {
		if !cfg.quiet {
			fmt.Fprintf(stderr, format+"\n", a...)
		}
	}

	col := extract.NewCollector()
	if info, err := os.Stat(cfg.target); err == nil && !info.IsDir() {
		body, err := os.ReadFile(cfg.target)
		if err != nil {
			return err
		}
		readFile(col, cfg.target, body)
	} else if urls := candidates(cfg.target); urls != nil {
		if err := scan(cfg, col, urls, say); err != nil {
			return err
		}
	} else {
		col.FromInput("input", cfg.target)
	}

	people := col.People(min)
	accounts := col.Accounts()
	hidden := len(col.People(extract.Low)) - len(people)
	report(say, people, accounts, hidden)

	var tokens [][]string
	for _, p := range people {
		tokens = append(tokens, p.Tokens)
	}
	var users []string
	for _, a := range accounts {
		users = append(users, a.User)
	}
	inferred := names.InferFormats(tokens, users, formats)
	if len(inferred) > 0 {
		var list []string
		for _, f := range inferred {
			list = append(list, f.Name)
		}
		say("[+] Accounts on the site follow: %s (placed first)", strings.Join(list, ", "))
	}
	usernames := merge(users, names.Usernames(tokens, append(inferred, formats...), cfg.anyCase))

	out := stdout
	if cfg.out != "" {
		f, err := os.Create(cfg.out)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	w := bufio.NewWriter(out)
	total, what := len(usernames), "usernames"
	switch {
	case cfg.asJSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]interface{}{"people": people, "accounts": accounts, "usernames": usernames}); err != nil {
			return err
		}
	case cfg.onlyNames:
		total, what = len(people), "names"
		for _, p := range people {
			fmt.Fprintln(w, p.Name)
		}
	default:
		for _, u := range usernames {
			fmt.Fprintln(w, u)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if cfg.out != "" {
		say("[+] %d %s saved to %s", total, what, cfg.out)
	} else {
		say("[+] %d %s", total, what)
	}
	return nil
}

func merge(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for _, s := range append(append([]string(nil), a...), b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var docRE = regexp.MustCompile(`(?i)\.(html?|xml|json|js|pdf|docx|xlsx|pptx|docm|xlsm|pptm|odt|ods|odp)$`)

func readFile(col *extract.Collector, name string, body []byte) {
	if docRE.MatchString(name) {
		col.AddContent(name, "", body)
		return
	}
	col.FromInput(name, string(body))
}

func scan(cfg config, col *extract.Collector, urls []string, say func(string, ...interface{})) error {
	opt := crawl.Options{
		Threads: cfg.threads, Depth: cfg.depth, MaxPages: cfg.max, Timeout: cfg.timeout, Delay: cfg.delay,
		Insecure: cfg.insecure, Headers: cfg.headers, Proxy: cfg.proxy,
		Handle: func(u *url.URL, ct string, body []byte) []string { return col.Add(u, ct, body) },
	}
	if cfg.verbose {
		opt.Logf = func(f string, a ...interface{}) { say("    "+f, a...) }
	}
	if cfg.wordlist != "" {
		raw, err := os.ReadFile(cfg.wordlist)
		if err != nil {
			return err
		}
		opt.Paths = []string{}
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
				opt.Paths = append(opt.Paths, line)
			}
		}
	}

	var c *crawl.Crawler
	var err error
	for _, u := range urls {
		if c, err = crawl.New(u, opt); err != nil {
			return err
		}
		say("[*] Pass 1: following links from %s", u)
		if err = c.Links(); err == nil {
			break
		}
	}
	if err != nil {
		if crawl.IsCertError(err) {
			return fmt.Errorf("%w (add -k to accept it)", err)
		}
		return err
	}
	say("    %d pages, %d findings", len(c.Pages), col.Count())
	for host := range c.OffSite {
		say("[!] The site redirects to %s. If that is your target, add it to /etc/hosts and scan it by name.", host)
	}

	if cfg.passes >= 2 {
		say("[*] Pass 2: trying common hidden paths")
		n := c.Discover()
		say("    %d hits, %d pages, %d findings", n, len(c.Pages), col.Count())
	}
	if cfg.passes >= 3 {
		say("[*] Pass 3: second look with another browser and looser rules")
		col.Loose = true
		for _, p := range c.Pages {
			col.Add(p.URL, p.Type, p.Body)
		}
		n := c.Revisit(crawl.AgentMobile)
		say("    %d pages changed, %d findings", n, col.Count())
	}
	for i := 4; i <= cfg.passes; i++ {
		before := col.Count()
		say("[*] Pass %d: checking for rotating content", i)
		c.Revisit(crawl.AgentBrowser)
		if col.Count() == before {
			say("    nothing new, stopping")
			break
		}
		say("    %d findings", col.Count())
	}
	if c.Capped {
		say("[!] Stopped at %d pages. Raise it with -max.", cfg.max)
	}
	say("[*] %d requests sent", c.Requests)
	return nil
}

func report(say func(string, ...interface{}), people []extract.Person, accounts []extract.Account, hidden int) {
	if len(people) > 0 {
		say("[+] People")
		for _, p := range people {
			level := "medium"
			if p.Score >= extract.High {
				level = "high"
			} else if p.Score < extract.Medium {
				level = "low"
			}
			say("    %-28s %-7s %s", p.Name, level, brief(p.Sources))
		}
	}
	if len(accounts) > 0 {
		say("[+] Accounts seen as is")
		for _, a := range accounts {
			say("    %-28s %-7s %s", a.User, "", brief(a.Sources))
		}
	}
	if len(people)+len(accounts) == 0 {
		say("[-] No names found")
	}
	if hidden > 0 {
		say("[*] %d low-confidence names left out. Show them with -level low", hidden)
	}
}

func brief(sources []string) string {
	if len(sources) > 2 {
		return fmt.Sprintf("%s (+%d more)", strings.Join(sources[:2], ", "), len(sources)-2)
	}
	return strings.Join(sources, ", ")
}

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "[-]", err)
		os.Exit(1)
	}
}
