// Package names knows what a person's name looks like and how organisations
// usually turn one into a username.
package names

import (
	_ "embed"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

//go:embed data/first.txt
var firstRaw string

//go:embed data/last.txt
var lastRaw string

//go:embed data/common.txt
var commonRaw string

var (
	firstSet  = toSet(firstRaw)
	lastSet   = toSet(lastRaw)
	commonSet = toSet(commonRaw)
)

func toSet(raw string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(raw) {
		set[w] = true
	}
	return set
}

// particles glue surnames together and are usually written in lowercase.
var particles = map[string]bool{
	"de": true, "del": true, "della": true, "di": true, "da": true, "dos": true, "das": true, "do": true,
	"la": true, "las": true, "los": true, "le": true, "van": true, "von": true, "der": true, "den": true,
	"ten": true, "ter": true, "bin": true, "ibn": true, "al": true, "el": true, "st": true, "y": true,
}

// titles and credentials that surround a name but are not part of it.
var titles = map[string]bool{
	"mr": true, "mrs": true, "ms": true, "miss": true, "mx": true, "dr": true, "prof": true, "sir": true,
	"lord": true, "lady": true, "rev": true, "sr": true, "sra": true, "srta": true, "don": true, "dona": true,
	"phd": true, "msc": true, "bsc": true, "mba": true, "md": true, "jr": true, "esq": true, "ing": true,
	"ii": true, "iii": true, "iv": true, "oscp": true, "cissp": true, "cpa": true,
}

var special = strings.NewReplacer(
	"ß", "ss", "ø", "o", "Ø", "O", "æ", "ae", "Æ", "Ae", "œ", "oe", "Œ", "Oe",
	"ł", "l", "Ł", "L", "đ", "d", "Đ", "D", "ð", "d", "Ð", "D", "þ", "th", "Þ", "Th", "ı", "i",
)

// Fold lowercases a word and reduces it to plain ASCII letters: "Muñoz" -> "munoz".
func Fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(special.Replace(s)) {
		r = unicode.ToLower(r)
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// IsFirst reports whether w is a known given name. Hyphenated names count when
// their first half does ("Jean-Luc").
func IsFirst(w string) bool {
	if i := strings.IndexByte(w, '-'); i > 0 {
		w = w[:i]
	}
	return firstSet[Fold(w)]
}

// IsLast reports whether w is a known surname.
func IsLast(w string) bool { return lastSet[Fold(w)] }

// IsCommon reports whether w is everyday website vocabulary ("Contact", "Read").
func IsCommon(w string) bool { return commonSet[Fold(w)] }

// IsParticle reports whether w is a surname particle ("de", "van").
func IsParticle(w string) bool { return particles[strings.ToLower(w)] }

// IsTitle reports whether w is a title or credential ("Dr.", "PhD").
func IsTitle(w string) bool { return titles[Fold(w)] }

// Key identifies a person regardless of case, accents or punctuation.
func Key(tokens []string) string {
	parts := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if f := Fold(t); f != "" {
			parts = append(parts, f)
		}
	}
	return strings.Join(parts, " ")
}

// Pretty renders tokens as a display name: "LAURA BENNETT" -> "Laura Bennett".
func Pretty(tokens []string) string {
	out := make([]string, len(tokens))
	for i, t := range tokens {
		switch {
		case i > 0 && IsParticle(t):
			out[i] = strings.ToLower(t)
		case len([]rune(t)) > 1 && (t == strings.ToUpper(t) || t == strings.ToLower(t)):
			r := []rune(strings.ToLower(t))
			r[0] = unicode.ToUpper(r[0])
			out[i] = string(r)
		default:
			out[i] = t
		}
	}
	return strings.Join(out, " ")
}
