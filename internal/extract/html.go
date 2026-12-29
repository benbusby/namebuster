package extract

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/benbusby/namebuster/internal/names"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// inline elements do not interrupt a sentence; anything else does.
var inline = map[atom.Atom]bool{
	atom.A: true, atom.Abbr: true, atom.B: true, atom.Bdi: true, atom.Cite: true, atom.Code: true,
	atom.Em: true, atom.Font: true, atom.I: true, atom.Mark: true, atom.Q: true, atom.S: true,
	atom.Small: true, atom.Span: true, atom.Strong: true, atom.Sub: true, atom.Sup: true, atom.U: true,
}

// segment is a run of text that a visitor sees as one unit.
type segment struct {
	text   string
	shape  string // tags and classes around it; team cards share one
	people bool   // inside something called "team", "staff"...
}

type page struct {
	segs     []segment
	buf      strings.Builder
	links    []string
	attrs    []string
	metas    []string
	comments []string
	scripts  []string
	ld       []string
}

func (p *page) flush(shape string, people bool) {
	if t := strings.Join(strings.Fields(p.buf.String()), " "); t != "" {
		p.segs = append(p.segs, segment{t, shape, people})
	}
	p.buf.Reset()
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

var cssURL = regexp.MustCompile(`url\(\s*['"]?([^'")]+)`)

func (p *page) walk(n *html.Node, shape string, people bool) {
	switch n.Type {
	case html.TextNode:
		p.buf.WriteString(n.Data)
		return
	case html.CommentNode:
		p.comments = append(p.comments, n.Data)
		return
	case html.ElementNode:
		for _, a := range n.Attr {
			v := strings.TrimSpace(a.Val)
			switch a.Key {
			case "href", "src", "action", "data-src", "data-href", "data-url", "poster":
				if !strings.HasPrefix(v, "data:") {
					p.links = append(p.links, v)
				}
			case "srcset":
				for _, item := range strings.Split(v, ",") {
					if f := strings.Fields(item); len(f) > 0 {
						p.links = append(p.links, f[0])
					}
				}
			case "style":
				for _, m := range cssURL.FindAllStringSubmatch(v, -1) {
					p.links = append(p.links, m[1])
				}
			case "alt", "title", "aria-label", "data-name", "data-author", "data-title", "data-user", "data-username":
				p.attrs = append(p.attrs, v)
			case "class", "id":
				people = people || peopleRE.MatchString(v)
			}
		}
		switch n.DataAtom {
		case atom.Script:
			if n.FirstChild != nil {
				if strings.Contains(attr(n, "type"), "json") {
					p.ld = append(p.ld, n.FirstChild.Data)
				} else {
					p.scripts = append(p.scripts, n.FirstChild.Data)
				}
			}
			return
		case atom.Style:
			return
		case atom.Meta:
			name := strings.ToLower(attr(n, "name") + attr(n, "property"))
			content := attr(n, "content")
			if strings.Contains(name, "author") || strings.Contains(name, "creator") {
				p.metas = append(p.metas, content)
			} else if strings.Contains(name, "description") || strings.Contains(name, "title") {
				p.attrs = append(p.attrs, content)
			}
			if strings.EqualFold(attr(n, "http-equiv"), "refresh") {
				if i := strings.Index(strings.ToLower(content), "url="); i >= 0 {
					p.links = append(p.links, strings.Trim(content[i+4:], `'" `))
				}
			}
		}
	}

	if n.Type == html.ElementNode && !inline[n.DataAtom] {
		own := n.Data + "." + strings.Join(strings.Fields(attr(n, "class")), ".")
		parts := strings.Split(shape, ">")
		if len(parts) > 2 {
			parts = parts[len(parts)-2:]
		}
		inner := strings.Join(append(parts, own), ">")
		p.flush(shape, people)
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			p.walk(ch, inner, people)
		}
		p.flush(inner, people)
		return
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		p.walk(ch, shape, people)
	}
	if n.Type == html.ElementNode {
		p.buf.WriteByte(' ') // <span>Laura</span><span>Bennett</span>
	}
}

func (c *Collector) fromHTML(src string, body []byte) []string {
	doc, err := html.ParseWithOptions(bytes.NewReader(body), html.ParseOptionEnableScripting(false))
	if err != nil {
		c.fromText(src, tagRE.ReplaceAllString(string(body), "\n"), 0)
		return nil
	}
	p := &page{}
	p.walk(doc, "", false)
	p.flush("", false)

	pageBonus := 0
	if peoplePath(src) {
		pageBonus = 1
	}
	c.segments(src, p.segs, pageBonus)

	for _, a := range p.attrs {
		c.emails(src, a)
		if tokens, ok := wholeName(a, false); ok {
			c.addPerson(tokens, nameScore(tokens)+1+pageBonus, src)
		} else {
			c.line(src, a, 0)
		}
	}
	for _, m := range p.metas {
		c.metadata(src, m)
	}
	for _, t := range p.comments {
		c.fromText(src+" (comment)", tagRE.ReplaceAllString(t, "\n"), 1)
		// Commented-out markup may still point at real pages.
		for _, m := range hrefRE.FindAllStringSubmatch(t, -1) {
			p.links = append(p.links, m[1])
		}
	}
	for _, s := range p.ld {
		c.fromJSON(src, []byte(s))
	}
	for _, s := range p.scripts {
		p.links = append(p.links, c.fromScript(src, s)...)
	}
	for _, l := range p.links {
		if len(l) > 7 && strings.EqualFold(l[:7], "mailto:") {
			c.emails(src, strings.ReplaceAll(l[7:], "%40", "@"))
		}
	}
	return p.links
}

var hrefRE = regexp.MustCompile(`(?i)(?:href|src)\s*=\s*["']([^"']+)`)

// segments scores the visible text. A block that is only a name is a good sign,
// and so is having the same markup as other blocks that hold known names: that
// is how names missing from our dictionary still get noticed on a team page.
func (c *Collector) segments(src string, segs []segment, pageBonus int) {
	type found struct {
		tokens []string
		score  int
		shape  string
	}
	var alone []found
	known := map[string]map[string]bool{}

	for i, s := range segs {
		c.emails(src, s.text)
		bonus := pageBonus
		if s.people {
			bonus++
		}
		tokens, ok := wholeName(s.text, c.Loose)
		if ok && c.Loose && !names.IsFirst(tokens[0]) && !capitalised(tokens[0]) {
			ok = false
		}
		if !ok {
			c.line(src, s.text, bonus)
			// <div>Laura</div><div>Bennett</div>
			if c.Loose && i+1 < len(segs) && isSingleName(s.text) && isSingleName(segs[i+1].text) && names.IsFirst(s.text) {
				pair := []string{s.text, segs[i+1].text}
				c.addPerson(pair, nameScore(pair)+bonus, src)
			}
			continue
		}
		score := nameScore(tokens) + 2 + bonus
		if i+1 < len(segs) && len(segs[i+1].text) < 80 && jobRE.MatchString(segs[i+1].text) {
			score++
		}
		alone = append(alone, found{tokens, score, s.shape})
		if names.IsFirst(tokens[0]) && nameScore(tokens) >= 3 {
			if known[s.shape] == nil {
				known[s.shape] = map[string]bool{}
			}
			known[s.shape][names.Key(tokens)] = true
		}
	}
	for _, f := range alone {
		others := len(known[f.shape])
		if known[f.shape][names.Key(f.tokens)] {
			others--
		}
		if others > 0 {
			f.score += 2
		}
		c.addPerson(f.tokens, f.score, src)
	}
}

func isSingleName(t string) bool {
	return looksLikeWord(t) && capitalised(t) && len([]rune(t)) > 1 && !names.IsCommon(t)
}

var (
	stringRE = regexp.MustCompile(`"([^"\\\n]{2,200})"|'([^'\\\n]{2,200})'|` + "`([^`\\\\]{2,400})`")
	pathRE   = regexp.MustCompile(`^(?:https?://|\.{0,2}/)[\w./?=&%~:\-]+$|^[\w\-/]+\.(?:html?|php|aspx?|jsp|json|txt|xml|pdf|js)(?:\?[\w=&%\-]*)?$`)
	fieldRE  = regexp.MustCompile(`(?i)["']?(user(?:_?name)?|login|sam_?account_?name|owner|author)["']?\s*[:=]\s*["']([^"'\s]{3,40})["']`)
)

// fromScript only trusts string literals, since code itself is full of
// capitalised words. It also returns the paths and endpoints it mentions.
func (c *Collector) fromScript(src, code string) []string {
	c.emails(src, code)
	for _, m := range fieldRE.FindAllStringSubmatch(code, -1) {
		if oneWord.MatchString(m[2]) && !names.IsCommon(m[2]) {
			c.addAccount(m[2], src)
		}
	}
	var links []string
	for _, m := range stringRE.FindAllStringSubmatch(code, -1) {
		s := m[1] + m[2] + m[3]
		if pathRE.MatchString(s) {
			links = append(links, s)
			continue
		}
		if tokens, ok := wholeName(s, false); ok && names.IsFirst(tokens[0]) {
			c.addPerson(tokens, nameScore(tokens)+1, src)
		}
	}
	return links
}

func pathsIn(body string) []string {
	var out []string
	for _, m := range stringRE.FindAllStringSubmatch(body, -1) {
		if s := strings.ReplaceAll(m[1], `\/`, "/"); pathRE.MatchString(s) {
			out = append(out, s)
		}
	}
	return out
}

// fromJSON walks API answers and JSON-LD looking at the usual identity keys.
func (c *Collector) fromJSON(src string, body []byte) {
	var v interface{}
	if json.Unmarshal(body, &v) != nil {
		c.fromScript(src, string(body))
		return
	}
	c.json(src, "", v)
}

func (c *Collector) json(src, key string, v interface{}) {
	switch v := v.(type) {
	case []interface{}:
		for _, x := range v {
			c.json(src, key, x)
		}
	case map[string]interface{}:
		get := func(want ...string) string {
			for k, x := range v {
				norm := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(k))
				for _, w := range want {
					if s, ok := x.(string); ok && norm == w {
						return s
					}
				}
			}
			return ""
		}
		first, last := get("firstname", "givenname", "nombre"), get("lastname", "surname", "familyname", "apellido", "apellidos")
		if first != "" && last != "" {
			if tokens, ok := wholeName(first+" "+last, true); ok {
				c.addPerson(tokens, High+1, src)
			}
		}
		if get("name", "displayname", "fullname") != "" {
			// WordPress users: {"name": "Laura Bennett", "slug": "lbennett"}
			if slug := get("slug"); oneWord.MatchString(slug) && names.IsFirst(strings.Fields(get("name", "displayname", "fullname") + " x")[0]) {
				c.addAccount(slug, src)
			}
		}
		for k, x := range v {
			c.json(src, k, x)
		}
	case string:
		norm := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key))
		switch norm {
		case "username", "user", "login", "samaccountname", "userid", "uid", "owner", "createdby", "modifiedby":
			c.metadata(src, v)
		case "name", "fullname", "displayname", "author", "employee", "contact", "manager":
			if tokens, ok := wholeName(v, true); ok {
				c.addPerson(tokens, nameScore(tokens)+2, src)
			}
			c.emails(src, v)
		default:
			c.fromText(src, tagRE.ReplaceAllString(v, "\n"), 0)
		}
	}
}
