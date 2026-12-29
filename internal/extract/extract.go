// Package extract finds people and account names inside whatever a web server
// returns: HTML, scripts, JSON, plain text, PDF and Office documents.
package extract

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/benbusby/namebuster/internal/names"
)

// Confidence levels, expressed as the minimum score a person needs.
const (
	High   = 5
	Medium = 3
	Low    = 0
)

// Person is a name found somewhere, with a score that says how sure we are.
type Person struct {
	Tokens  []string `json:"-"`
	Name    string   `json:"name"`
	Score   int      `json:"score"`
	Sources []string `json:"sources"`
}

// Account is a ready-made username seen on the site (email, author page...).
type Account struct {
	User    string   `json:"user"`
	Sources []string `json:"sources"`
}

// Collector accumulates findings from many pages and merges duplicates.
type Collector struct {
	people   map[string]*Person
	accounts map[string]*Account
	// Loose also accepts weak evidence: lowercase names, names split across
	// two elements and lone first names. The last pass turns it on.
	Loose bool
}

// NewCollector returns an empty Collector.
func NewCollector() *Collector {
	return &Collector{people: map[string]*Person{}, accounts: map[string]*Account{}}
}

func (c *Collector) addPerson(tokens []string, score int, source string) {
	key := names.Key(tokens)
	if key == "" || score < Low {
		return
	}
	p := c.people[key]
	if p == nil {
		p = &Person{Tokens: append([]string(nil), tokens...), Name: names.Pretty(tokens)}
		c.people[key] = p
	}
	if score > p.Score {
		p.Score = score
	}
	p.Sources = addUnique(p.Sources, source)
}

func (c *Collector) addAccount(user, source string) {
	user = strings.ToLower(strings.Trim(user, " .-_"))
	if len(user) < 2 || len(user) > 40 {
		return
	}
	a := c.accounts[user]
	if a == nil {
		a = &Account{User: user}
		c.accounts[user] = a
	}
	a.Sources = addUnique(a.Sources, source)
}

func addUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// People returns everybody with at least min score, best first.
func (c *Collector) People(min int) []Person {
	var out []Person
	for _, p := range c.people {
		if p.Score >= min {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Accounts returns the ready-made usernames in alphabetical order.
func (c *Collector) Accounts() []Account {
	out := make([]Account, 0, len(c.accounts))
	for _, a := range c.accounts {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
	return out
}

// Count is the number of distinct findings, used to tell whether a pass helped.
func (c *Collector) Count() int { return len(c.people) + len(c.accounts) }

// Add inspects one downloaded resource and returns the links it contains.
func (c *Collector) Add(u *url.URL, contentType string, body []byte) []string {
	src := u.Path
	if src == "" {
		src = "/"
	}
	if u.RawQuery != "" {
		src += "?" + u.RawQuery
	}
	c.fromPath(u.Path, src)
	return c.AddContent(src, contentType, body)
}

// AddContent is Add for data that did not come from a URL, such as local files.
func (c *Collector) AddContent(src, contentType string, body []byte) []string {
	ct := strings.ToLower(contentType)
	ext := strings.ToLower(path.Ext(strings.SplitN(src, "?", 2)[0]))
	is := func(kinds ...string) bool {
		for _, k := range kinds {
			if strings.Contains(ct, k) {
				return true
			}
		}
		return false
	}
	switch {
	case ext == ".pdf" || is("application/pdf"):
		c.fromPDF(src, body)
	case isOffice(ext) || is("officedocument", "opendocument"):
		c.fromOffice(src, body)
	case is("text/html", "xhtml") || ext == ".html" || ext == ".htm":
		return c.fromHTML(src, body)
	case is("json") || ext == ".json":
		c.fromJSON(src, body)
		return pathsIn(string(body))
	case is("javascript") || ext == ".js":
		return c.fromScript(src, string(body))
	case is("text/css", "image/", "font", "audio/", "video/", "octet-stream", "zip") || ext == ".css":
		return nil
	case is("xml") || ext == ".xml":
		text := string(body)
		c.fromText(src, tagRE.ReplaceAllString(text, "\n"), 0)
		return locsIn(text)
	default:
		c.fromText(src, string(body), 0)
	}
	return nil
}

var (
	tagRE   = regexp.MustCompile(`<[^>]*>`)
	locRE   = regexp.MustCompile(`(?i)<loc>\s*([^<\s]+)\s*</loc>`)
	emailRE = regexp.MustCompile(`(?i)([a-z0-9][a-z0-9._+\-]*)(?:@|\s*[\[(]\s*at\s*[\])]\s*)([a-z0-9][a-z0-9\-]*(?:(?:\.|\s*[\[(]\s*dot\s*[\])]\s*)[a-z0-9\-]+)+)`)
	assetRE = regexp.MustCompile(`(?i)^(png|jpe?g|gif|svg|webp|css|js|ico|woff2?)$`)
	domUser = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9.\-]*\\([A-Za-z0-9._\-]+)$`)
	oneWord = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._\-]{2,30}$`)
)

func locsIn(xml string) []string {
	var out []string
	for _, m := range locRE.FindAllStringSubmatch(xml, -1) {
		out = append(out, strings.ReplaceAll(m[1], "&amp;", "&"))
	}
	return out
}

// emails records every mailbox. "laura.bennett@" also reveals a person.
func (c *Collector) emails(src, text string) {
	for _, m := range emailRE.FindAllStringSubmatch(text, -1) {
		user, domain := m[1], m[2]
		if assetRE.MatchString(domain[strings.LastIndexByte(domain, '.')+1:]) {
			continue // logo@2x.png
		}
		c.addAccount(user, src)
		tokens := strings.FieldsFunc(user, func(r rune) bool { return r == '.' || r == '_' || r == '-' })
		if len(tokens) == 2 && len(tokens[0]) > 1 && len(tokens[1]) > 1 &&
			allLetters(tokens) && !names.IsCommon(tokens[0]) && !names.IsCommon(tokens[1]) {
			c.addPerson(tokens, High, src)
		}
	}
}

func allLetters(tokens []string) bool {
	for _, t := range tokens {
		for _, r := range t {
			if !unicode.IsLetter(r) {
				return false
			}
		}
	}
	return true
}

// metadata handles author fields, which hold a full name or a login name.
func (c *Collector) metadata(src, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if m := domUser.FindStringSubmatch(value); m != nil {
		c.addAccount(m[1], src)
		return
	}
	c.emails(src, value)
	tokens := strings.Fields(value)
	if len(tokens) == 1 {
		if oneWord.MatchString(value) && !names.IsCommon(value) {
			c.addAccount(value, src)
		}
		return
	}
	if tokens, ok := wholeName(value, true); ok {
		c.addPerson(tokens, nameScore(tokens)+3, src)
	}
}

var camelRE = regexp.MustCompile(`([\p{Ll}])([\p{Lu}])`)

// fromPath reads names out of file names: /img/team/laura-bennett.jpg.
func (c *Collector) fromPath(p, src string) {
	if un, err := url.PathUnescape(p); err == nil {
		p = un
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, seg := range segs {
		if strings.HasPrefix(seg, "~") {
			c.addAccount(seg[1:], src)
			continue
		}
		if i > 0 {
			switch strings.ToLower(segs[i-1]) {
			case "author", "user", "users", "profile", "profiles", "members", "u":
				slug := strings.TrimSuffix(seg, path.Ext(seg))
				if oneWord.MatchString(slug) && !names.IsCommon(slug) {
					c.addAccount(slug, src)
				}
			}
		}
	}
	base := segs[len(segs)-1]
	base = strings.TrimSuffix(base, path.Ext(base))
	base = camelRE.ReplaceAllString(base, "$1 $2")
	words := strings.FieldsFunc(base, func(r rune) bool { return !unicode.IsLetter(r) })
	for i := 0; i+1 < len(words); i++ {
		a, b := words[i], words[i+1]
		if len(a) < 3 || len(b) < 3 || !names.IsFirst(a) || names.IsCommon(a) || names.IsCommon(b) {
			continue
		}
		score := 2
		if names.IsLast(b) {
			score++
		}
		if peoplePath(p) {
			score += 2
		}
		c.addPerson([]string{strings.ToLower(a), strings.ToLower(b)}, score, src)
	}
}

var peopleRE = regexp.MustCompile(`(?i)(^|[^a-z])(team|staff|people|person|employees?|members?|authors?|about|leadership|management|directors?|crew|bio|equipo|nosotros|personal|testimonials?|contact|speakers?|faculty|profiles?)([^a-z]|$)`)

func peoplePath(p string) bool { return peopleRE.MatchString(p) }
