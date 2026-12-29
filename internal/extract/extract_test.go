package extract

import (
	"strings"
	"testing"
)

func found(ct, body string) string {
	c := NewCollector()
	c.AddContent("/page", ct, []byte(body))
	var list []string
	for _, p := range c.People(Medium) {
		list = append(list, p.Name)
	}
	return strings.Join(list, "|")
}

func TestWebsiteVocabularyIsNotAPerson(t *testing.T) {
	for _, s := range []string{
		"<h2>Contact Us</h2>", "<a>Read More</a>", "<h1>Privacy Policy</h1>", "<li>Online Banking</li>",
		"<p>Lorem Ipsum Dolor</p>", "<h3>Customer Support Team</h3>", "<title>Northwind Savings</title>",
		"<p>HTML CSS</p>", "<p>Copyright New York</p>",
	} {
		if got := found("text/html", s); got != "" {
			t.Errorf("%s: got %s", s, got)
		}
	}
}

func TestNamesInsideText(t *testing.T) {
	for text, want := range map[string]string{
		"<p>Meet Laura Bennett, our CEO.</p>":              "Laura Bennett",
		"<p>By Dr. Omar Vidal, PhD</p>":                    "Omar Vidal",
		"<h4>María de la Cruz</h4>":                        "María de la Cruz",
		"<img alt='Laura Bennett'>":                        "Laura Bennett",
		"<meta name='author' content='Laura Bennett'>":     "Laura Bennett",
		"<a href='mailto:omar.vidal@corp.htb'>mail</a>":    "Omar Vidal",
		"<p>omar.vidal [at] corp [dot] htb</p>":            "Omar Vidal",
		"<script>var a = {name: 'Laura Bennett'}</script>": "Laura Bennett",
		"<script type='application/ld+json'>{\"@type\":\"Person\",\"name\":\"Laura Bennett\"}</script>": "Laura Bennett",
	} {
		if got := found("text/html", text); got != want {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
}

func TestBrokenDocumentsAreIgnored(t *testing.T) {
	c := NewCollector()
	c.AddContent("/a.pdf", "application/pdf", []byte("%PDF-1.4 broken"))
	c.AddContent("/a.docx", "", []byte("PK broken"))
	c.AddContent("/a.json", "application/json", []byte("{broken"))
	c.AddContent("/a", "text/html", []byte("<div <<"))
	if c.Count() != 0 {
		t.Errorf("got %d findings", c.Count())
	}
}
