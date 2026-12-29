package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func docx(t *testing.T, creator, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"docProps/core.xml": `<cp:coreProperties><dc:creator>` + creator + `</dc:creator></cp:coreProperties>`,
		"word/document.xml": `<w:document><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:document>`,
	} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, body)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// lab imitates a small company site where the index page names nobody.
func lab(t *testing.T) *httptest.Server {
	t.Helper()
	var hits int32
	html := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, "<html><head><title>Northwind Savings</title></head><body>%s</body></html>", body)
		}
	}
	mux := http.NewServeMux()
	index := html(`<nav><ul><li><a href="about.html">About Us</a></li><li><a href="/logout.php">Log Out</a></li></ul></nav>
		<h2>Online Banking</h2><h2>Apply Now</h2><p>Read More about our Mobile App. Lorem Ipsum Dolor.</p>
		<img src="/images/team/peter-novak.jpg"><script src="/js/app.js"></script>
		<a href="/files/report.docx">Annual Report</a><a href="http://other.example/">Partner</a>`)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			// Soft 404: answers 200 and repeats the path.
			html("<h1>Oops</h1><p>We could not find "+r.URL.Path+"</p>")(w, r)
			return
		}
		index(w, r)
	})
	mux.HandleFunc("/about.html", html(`<div class="our-team">
		<div class="card"><h4 class="n">Laura Bennett</h4><p>Loan Manager</p></div>
		<div class="card"><h4 class="n">DANIEL WEAVER</h4><p>Security</p></div>
		<div class="card"><h4 class="n">Zyrrah Quillfeather</h4><p>Support</p></div>
		<div class="card"><h4 class="n"><span>Ana</span><span>Muñoz</span></h4></div></div>
		<!-- TODO: ask Victor Hale to remove /old-site/ -->
		<p>Write to <a href="mailto:l.bennett@northwind.local">us</a></p>`))
	mux.HandleFunc("/js/app.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		fmt.Fprint(w, `fetch("/api/staff.json").then(r => r.json())`)
	})
	mux.HandleFunc("/api/staff.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"firstName":"Marek","lastName":"Dvorak","username":"mdvorak"}]`)
	})
	mux.HandleFunc("/files/report.docx", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
		_, _ = w.Write(docx(t, `NORTHWIND\hkeller`, "Prepared by Helen Keller for the board."))
	})
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "User-agent: *\nDisallow: /private/\n")
	})
	mux.HandleFunc("/private/", html(`<p>Contact Oliver Grant for access.</p>`))
	// Nothing links here: only the second pass can find it.
	mux.HandleFunc("/staff.html", html(`<ul><li>Sophie Carter - Engineer</li></ul>`))
	mux.HandleFunc("/news.html", func(w http.ResponseWriter, r *http.Request) {
		who := []string{"Emily Stone", "Oscar Reed"}[int(atomic.AddInt32(&hits, 1)+1)%2]
		html("<blockquote><p>Great bank!</p><cite>"+who+"</cite></blockquote>")(w, r)
	})
	mux.HandleFunc("/logout.php", func(w http.ResponseWriter, r *http.Request) { t.Error("logout link was followed") })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type output struct {
	People []struct {
		Name  string
		Score int
	}
	Accounts  []struct{ User string }
	Usernames []string
}

func scanJSON(t *testing.T, args ...string) output {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := run(append(args, "-json"), &stdout, &stderr); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	t.Log("\n" + stderr.String())
	var out output
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (o output) names() string {
	var list []string
	for _, p := range o.People {
		list = append(list, p.Name)
	}
	return strings.Join(list, "|")
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestScanFindsEverybody(t *testing.T) {
	out := scanJSON(t, lab(t).URL)
	got := "|" + out.names() + "|"
	for _, want := range []string{
		"Laura Bennett", "Daniel Weaver", // team page, normal and upper case
		"Zyrrah Quillfeather",       // unknown name next to known ones
		"Ana Muñoz",                 // split in two elements
		"Victor Hale",               // HTML comment
		"Peter Novak",               // image file name
		"Marek Dvorak",              // endpoint mentioned in a script
		"Helen Keller",              // text of a document
		"Oliver Grant",              // path in robots.txt
		"Sophie Carter",             // unlinked page
		"Emily Stone", "Oscar Reed", // rotating content
	} {
		if !strings.Contains(got, "|"+want+"|") {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if len(out.People) != 12 {
		t.Errorf("expected exactly 12 people, got %s", got)
	}
	for _, u := range []string{"mdvorak", "hkeller", "l.bennett", "daniel.weaver", "dweaver", "danielw", "ana.munoz", "amunoz"} {
		if !has(out.Usernames, u) {
			t.Errorf("missing username %s", u)
		}
	}
	// l.bennett@ and mdvorak reveal two conventions, which must lead the list.
	head := out.Usernames[:40]
	if !has(head, "d.weaver") || !has(head, "dweaver") {
		t.Errorf("inferred formats are not first: %v", head)
	}
}

func TestFirstPassOnly(t *testing.T) {
	out := scanJSON(t, "-passes", "1", lab(t).URL)
	if strings.Contains(out.names(), "Sophie Carter") {
		t.Error("pass 1 should not guess paths")
	}
	if !strings.Contains(out.names(), "Laura Bennett") {
		t.Error("pass 1 should follow links")
	}
}

func TestOptionsAfterTargetAndFileOutput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "users.txt")
	var stdout, stderr bytes.Buffer
	if err := run([]string{"laura bennett", "-format", "f.last,flast", "-o", file}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "l.bennett\nlbennett\n" || stdout.Len() != 0 {
		t.Errorf("file %q, stdout %q", got, stdout.String())
	}
}

func TestOffSiteRedirectIsReported(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("http://corp.htb/", http.StatusFound))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	if err := run([]string{srv.URL}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "redirects to corp.htb") {
		t.Errorf("no hint about the redirect:\n%s", stderr.String())
	}
}

func TestUnreachableSiteFails(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	if err := run([]string{srv.URL, "-q"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Error("expected an error")
	}
}

func TestCandidates(t *testing.T) {
	for target, want := range map[string]int{
		"http://corp.htb": 1, "corp.htb": 2, "10.10.10.10:8080/app/": 2, "Laura Bennett": 0, "laura": 0,
	} {
		if got := candidates(target); len(got) != want {
			t.Errorf("%s: got %v", target, got)
		}
	}
}

func TestNamesInSentence(t *testing.T) {
	out := scanJSON(t, "Ben Busby is doing the Carlton Banks dance")
	for _, u := range []string{"benbusby", "busbyb", "b_busby", "busbyben", "benb", "cbanks"} {
		if !has(out.Usernames, u) {
			t.Errorf("missing username %s", u)
		}
	}
}
