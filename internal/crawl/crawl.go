// Package crawl downloads everything reachable on one web server: linked pages,
// robots.txt and sitemap entries, parent directories, and common paths that
// nothing links to.
package crawl

import (
	"crypto/tls"
	_ "embed"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed paths.txt
var defaultPaths string

// Options controls a crawl. Zero values are replaced by sensible defaults.
type Options struct {
	Threads  int
	Depth    int
	MaxPages int
	Timeout  time.Duration
	Delay    time.Duration
	Insecure bool
	Headers  []string // "Name: value"
	Proxy    string
	Paths    []string // wordlist for the discovery pass
	Logf     func(format string, args ...interface{})
	// Handle receives every downloaded resource and returns the links in it.
	// Calls are never concurrent.
	Handle func(u *url.URL, contentType string, body []byte) []string
}

// Page is a downloaded resource kept for later passes.
type Page struct {
	URL  *url.URL
	Type string
	Body []byte
	hash uint64
}

// Crawler holds the state shared by the passes over one site.
type Crawler struct {
	opt    Options
	client *http.Client
	start  *url.URL
	seen   map[string]bool
	exts   map[string]bool
	dirs   map[string]bool
	// Pages holds everything downloaded so far, in order.
	Pages []*Page
	// OffSite lists hosts the server redirected us to but we did not follow.
	OffSite map[string]bool
	// Requests counts HTTP requests, Capped tells if MaxPages was reached.
	Requests int
	Capped   bool
}

const (
	maxBody = 15 << 20
	// AgentBrowser and AgentMobile are the identities used by the passes.
	AgentBrowser = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
	AgentMobile  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
)

// New prepares a crawler for the site that start belongs to.
func New(start string, opt Options) (*Crawler, error) {
	u, err := url.Parse(start)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("not a valid URL: %s", start)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment = ""
	if opt.Threads < 1 {
		opt.Threads = 10
	}
	if opt.Depth < 1 {
		opt.Depth = 8
	}
	if opt.MaxPages < 1 {
		opt.MaxPages = 1000
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 10 * time.Second
	}
	if opt.Paths == nil {
		opt.Paths = strings.Fields(defaultPaths)
	}
	if opt.Logf == nil {
		opt.Logf = func(string, ...interface{}) {}
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = opt.Threads
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: opt.Insecure} // #nosec G402 -- opt-in flag for lab certificates
	if opt.Proxy != "" {
		p, err := url.Parse(opt.Proxy)
		if err != nil || p.Host == "" {
			return nil, fmt.Errorf("not a valid proxy URL: %s", opt.Proxy)
		}
		tr.Proxy = http.ProxyURL(p)
	}
	c := &Crawler{
		opt: opt, start: u,
		seen: map[string]bool{}, exts: map[string]bool{}, dirs: map[string]bool{"/": true},
		OffSite: map[string]bool{},
	}
	c.client = &http.Client{
		Transport:     tr,
		Timeout:       opt.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

type result struct {
	u        *url.URL
	depth    int
	status   int
	ctype    string
	location string
	body     []byte
	err      error
}

func (c *Crawler) fetch(u *url.URL, agent string) result {
	r := result{u: u}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		r.err = err
		return r
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	for _, h := range c.opt.Headers {
		k, v, _ := strings.Cut(h, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.EqualFold(k, "host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		r.err = err
		return r
	}
	defer resp.Body.Close()
	r.status, r.ctype, r.location = resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Location")
	r.body, _ = io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if r.ctype == "" {
		r.ctype = http.DetectContentType(r.body)
	}
	return r
}

// fetchAll downloads a batch in parallel and returns results in request order.
func (c *Crawler) fetchAll(urls []*url.URL, agent string) []result {
	out := make([]result, len(urls))
	sem := make(chan struct{}, c.opt.Threads)
	var wg sync.WaitGroup
	for i, u := range urls {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int, u *url.URL) {
			defer func() { <-sem; wg.Done() }()
			out[i] = c.fetch(u, agent)
			time.Sleep(c.opt.Delay)
		}(i, u)
	}
	wg.Wait()
	c.Requests += len(urls)
	return out
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// inScope keeps the crawl on the host it was pointed at. Moving between the
// default http and https ports is fine; other hosts and ports are not.
func (c *Crawler) inScope(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	a, b := strings.ToLower(u.Hostname()), strings.ToLower(c.start.Hostname())
	if strings.TrimPrefix(a, "www.") != strings.TrimPrefix(b, "www.") {
		return false
	}
	p, q := port(u), port(c.start)
	std := func(s string) bool { return s == "80" || s == "443" }
	return p == q || std(p) && std(q)
}

var (
	// Links that could change something or end an authenticated session.
	unsafeRE = regexp.MustCompile(`(?i)(log[-_]?out|sign[-_]?out|log[-_]?off|delete|remove|destroy|unsubscribe)`)
	// Files that cannot contain readable names. Their file names still count.
	mediaRE = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|svg|webp|bmp|ico|avif|css|less|scss|woff2?|ttf|eot|otf|mp[34]|webm|avi|mov|ogg|wav|zip|gz|tgz|rar|7z|exe|msi|iso|dll|bin|map|swf)$`)
	// Fonts are named after typefaces, which are often named after people.
	fontRE = regexp.MustCompile(`(?i)\.(woff2?|ttf|eot|otf)$|/OFL\.txt$`)
	// Third-party libraries: only their authors' names, which are just noise.
	vendorRE = regexp.MustCompile(`(?i)(jquery|bootstrap|modernizr|popper|slick|owl\.carousel|swiper|font-?awesome|angular|react|vue|lodash|moment|polyfill|respond|html5shiv|wow|isotope|waypoints|easing|magnific|fancybox|lightbox|flexslider|nivo|counterup|aos|gsap)[^/]*\.js$`)
)

func key(u *url.URL) string {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	return host + u.EscapedPath() + "?" + u.RawQuery
}

// resolve turns a raw link into a URL worth visiting, or nil.
func (c *Crawler) resolve(base *url.URL, link string) *url.URL {
	link = strings.TrimSpace(link)
	if link == "" || link[0] == '#' {
		return nil
	}
	ref, err := url.Parse(strings.ReplaceAll(link, `\`, "/"))
	if err != nil {
		return nil
	}
	u := base.ResolveReference(ref)
	u.Fragment, u.User = "", nil
	if u.Path == "" {
		u.Path = "/"
	}
	if !c.inScope(u) || unsafeRE.MatchString(u.Path+"?"+u.RawQuery) || vendorRE.MatchString(u.Path) {
		return nil
	}
	return u
}

type job struct {
	u     *url.URL
	depth int
}

// enqueue adds a link and the directories above it, skipping known ones.
func (c *Crawler) enqueue(queue []job, base *url.URL, link string, depth int) []job {
	u := c.resolve(base, link)
	if u == nil || depth > c.opt.Depth {
		return queue
	}
	push := func(u *url.URL) {
		if k := key(u); !c.seen[k] {
			c.seen[k] = true
			queue = append(queue, job{u, depth})
		}
	}
	push(u)
	if ext := strings.ToLower(path.Ext(u.Path)); ext != "" && !mediaRE.MatchString(u.Path) {
		c.exts[ext] = true
	}
	for dir := path.Dir(strings.TrimSuffix(u.Path, "/")); dir != "/" && dir != "."; dir = path.Dir(dir) {
		d := *u
		d.Path, d.RawPath, d.RawQuery = dir+"/", "", ""
		c.dirs[d.Path] = true
		push(&d)
	}
	return queue
}

// run processes a queue level by level until there is nothing left to visit.
func (c *Crawler) run(queue []job, agent string) error {
	var firstErr error
	for len(queue) > 0 {
		var next []job
		var batch []*url.URL
		var depths []int
		for _, j := range queue {
			if fontRE.MatchString(j.u.Path) {
				continue
			}
			if mediaRE.MatchString(j.u.Path) {
				c.opt.Handle(j.u, "image/", nil) // the file name alone may help
				continue
			}
			if len(c.Pages)+len(batch) >= c.opt.MaxPages {
				c.Capped = true
				break
			}
			batch, depths = append(batch, j.u), append(depths, j.depth)
		}
		for i, r := range c.fetchAll(batch, agent) {
			if r.err != nil {
				if firstErr == nil {
					firstErr = r.err
				}
				c.opt.Logf("error %s: %v", r.u, r.err)
				continue
			}
			c.opt.Logf("%d %s", r.status, r.u)
			r.depth = depths[i]
			next = c.accept(next, r)
		}
		queue = next
	}
	return firstErr
}

func (c *Crawler) accept(queue []job, r result) []job {
	if r.location != "" && r.status >= 300 && r.status < 400 {
		if ref, err := url.Parse(r.location); err == nil {
			if to := r.u.ResolveReference(ref); !c.inScope(to) {
				c.OffSite[to.Host] = true
			}
		}
		return c.enqueue(queue, r.u, r.location, r.depth+1)
	}
	if r.status != http.StatusOK {
		return queue
	}
	c.Pages = append(c.Pages, &Page{URL: r.u, Type: r.ctype, Body: r.body, hash: sum(r.body)})
	for _, link := range c.opt.Handle(r.u, r.ctype, r.body) {
		queue = c.enqueue(queue, r.u, link, r.depth+1)
	}
	return queue
}

func sum(b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	return h.Sum64()
}

var sitemapRE = regexp.MustCompile(`(?im)^\s*(?:sitemap|allow|disallow)\s*:\s*(\S+)`)

// Links is the first pass: follow everything the site itself points to.
func (c *Crawler) Links() error {
	queue := c.enqueue(nil, c.start, c.start.String(), 0)
	before := len(c.Pages)
	err := c.run(queue, AgentBrowser)
	if len(c.Pages) == before && c.Requests <= 1 && err != nil {
		return err
	}
	if c.start.Path != "/" {
		queue = c.enqueue(nil, c.start, "/", 1)
	} else {
		queue = nil
	}
	robots := *c.start
	robots.Path, robots.RawPath, robots.RawQuery = "/robots.txt", "", ""
	c.seen[key(&robots)] = true
	if r := c.fetchAll([]*url.URL{&robots}, AgentBrowser)[0]; r.err == nil && r.status == http.StatusOK && !strings.Contains(r.ctype, "html") {
		c.opt.Logf("200 %s", r.u)
		c.opt.Handle(r.u, "text/plain", r.body)
		for _, m := range sitemapRE.FindAllStringSubmatch(string(r.body), -1) {
			if p := strings.SplitN(m[1], "*", 2)[0]; p != "" && p != "/" {
				queue = c.enqueue(queue, c.start, strings.TrimSuffix(p, "$"), 1)
			}
		}
	}
	for _, s := range []string{"/sitemap.xml", "/sitemap_index.xml", "/wp-sitemap.xml"} {
		queue = c.enqueue(queue, c.start, s, 1)
	}
	_ = c.run(queue, AgentBrowser)
	return nil
}

var tagRE = regexp.MustCompile(`<[^>]*>`)

// signature describes a page loosely, so that two "not found" pages that only
// differ in the path they echo back are considered equal.
func signature(r result) string {
	last := path.Base(r.u.Path)
	text := strings.ReplaceAll(string(r.body), r.u.Path, "")
	text = strings.ReplaceAll(text, last, "")
	return fmt.Sprintf("%d %d", r.status, len(strings.Fields(tagRE.ReplaceAllString(text, " "))))
}

// Discover is the second pass: request common paths that nothing links to, in
// the root and in the directories found so far, then follow what turns up.
func (c *Crawler) Discover() int {
	exts := []string{""}
	for _, e := range []string{".html", ".htm", ".php", ".aspx", ".asp", ".jsp"} {
		if c.exts[e] {
			exts = append(exts, e)
		}
	}
	if len(exts) == 1 {
		exts = append(exts, ".html", ".php", ".aspx")
	}

	dirs := make([]string, 0, len(c.dirs))
	for d := range c.dirs {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool {
		a, b := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/")
		return a < b || a == b && dirs[i] < dirs[j]
	})
	if len(dirs) > 6 {
		dirs = dirs[:6]
	}

	hits := 0
	for _, dir := range dirs {
		at := func(p string) *url.URL {
			u := *c.start
			u.Path, u.RawPath, u.RawQuery = dir+p, "", ""
			return &u
		}
		// Learn what this directory answers for things that do not exist.
		missing := map[string]string{}
		var probes []*url.URL
		for _, e := range exts {
			probes = append(probes, at("nb-7f3a9c1e-missing"+e))
		}
		for i, r := range c.fetchAll(probes, AgentBrowser) {
			if r.err == nil {
				missing[exts[i]] = signature(r)
			}
		}
		var urls []*url.URL
		var kinds []string
		for _, p := range c.opt.Paths {
			p = strings.TrimPrefix(p, "/")
			for _, e := range exts {
				if e != "" && path.Ext(p) != "" {
					continue
				}
				u := at(p + e)
				if k := key(u); !c.seen[k] {
					c.seen[k] = true
					urls, kinds = append(urls, u), append(kinds, e)
				}
			}
		}
		var queue []job
		for i, r := range c.fetchAll(urls, AgentBrowser) {
			if r.err != nil || r.status == http.StatusNotFound || r.status >= 400 || signature(r) == missing[kinds[i]] {
				continue
			}
			if len(c.Pages) >= c.opt.MaxPages {
				c.Capped = true
				break
			}
			hits++
			c.opt.Logf("%d %s (guessed)", r.status, r.u)
			queue = c.accept(queue, r)
		}
		_ = c.run(queue, AgentBrowser)
	}
	return hits
}

// Revisit downloads every page again as another client and handles those that
// changed: rotating testimonials, mobile versions, content served at random.
func (c *Crawler) Revisit(agent string) int {
	var urls []*url.URL
	var old []*Page
	for _, p := range c.Pages {
		if strings.Contains(p.Type, "html") || strings.Contains(p.Type, "json") {
			urls, old = append(urls, p.URL), append(old, p)
		}
	}
	changed := 0
	var queue []job
	for i, r := range c.fetchAll(urls, agent) {
		if r.err != nil || r.status != http.StatusOK || sum(r.body) == old[i].hash {
			continue
		}
		changed++
		old[i].hash = sum(r.body)
		for _, link := range c.opt.Handle(r.u, r.ctype, r.body) {
			queue = c.enqueue(queue, r.u, link, 1)
		}
	}
	_ = c.run(queue, agent)
	return changed
}

// IsCertError reports whether err is about an untrusted TLS certificate.
func IsCertError(err error) bool {
	var ce *tls.CertificateVerificationError
	return errors.As(err, &ce)
}
