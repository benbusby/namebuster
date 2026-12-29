package extract

import (
	"archive/zip"
	"bytes"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/ledongthuc/pdf"
)

const maxDocText = 4 << 20

func isOffice(ext string) bool {
	switch ext {
	case ".docx", ".xlsx", ".pptx", ".docm", ".xlsm", ".pptm", ".odt", ".ods", ".odp":
		return true
	}
	return false
}

var (
	creatorRE = regexp.MustCompile(`(?s)<(?:dc:creator|cp:lastModifiedBy|meta:initial-creator)[^>]*>(.*?)</`)
	liRE      = regexp.MustCompile(`(?s)<rdf:li[^>]*>(.*?)</rdf:li>`)
	paraRE    = regexp.MustCompile(`</(?:w:p|a:p|text:p|si|t)>`)
)

// fromOffice opens OOXML and OpenDocument files, which are zip archives.
func (c *Collector) fromOffice(src string, body []byte) {
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return
	}
	for _, f := range z.File {
		base := path.Base(f.Name)
		meta := f.Name == "docProps/core.xml" || f.Name == "meta.xml"
		text := base == "document.xml" || base == "sharedStrings.xml" || f.Name == "content.xml" ||
			base == "comments.xml" || strings.HasPrefix(f.Name, "ppt/slides/slide")
		if !meta && !text {
			continue
		}
		r, err := f.Open()
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(r, maxDocText))
		r.Close()
		if meta {
			for _, m := range creatorRE.FindAllStringSubmatch(string(data), -1) {
				c.metadata(src+" (metadata)", m[1])
			}
			continue
		}
		plain := paraRE.ReplaceAllString(string(data), "\n")
		c.fromText(src, tagRE.ReplaceAllString(plain, ""), 0)
	}
}

// fromPDF reads the author fields and the text. The PDF library panics on some
// malformed files, so a broken document must never take the scan down.
func (c *Collector) fromPDF(src string, body []byte) {
	for _, m := range creatorRE.FindAllStringSubmatch(string(body), -1) {
		for _, li := range liRE.FindAllStringSubmatch(m[1]+"</rdf:li>", -1) {
			c.metadata(src+" (metadata)", li[1])
		}
	}
	defer func() { _ = recover() }()
	r, err := pdf.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return
	}
	c.metadata(src+" (metadata)", r.Trailer().Key("Info").Key("Author").Text())
	plain, err := r.GetPlainText()
	if err != nil {
		return
	}
	text, _ := io.ReadAll(io.LimitReader(plain, maxDocText))
	c.fromText(src, string(text), 0)
}
