package names

import (
	"fmt"
	"sort"
	"strings"
)

// parts holds the pieces of one name that formats are built from.
type parts struct {
	firsts []string // "jeanluc", "jean-luc" and "jean" for Jean-Luc
	middle string   // initial of the middle name, if any
	lasts  []string // surname variants, most likely first
}

// split turns name tokens into parts. Because "Ana García López" (two surnames)
// and "John Francis Smith" (middle name) look the same, both readings are kept.
func split(tokens []string) (parts, bool) {
	var words []string
	for i := 0; i < len(tokens); i++ {
		w := tokens[i]
		if len(words) > 0 && IsParticle(w) && i < len(tokens)-1 {
			// Keep "de la Cruz" as one unit, marked by a space.
			unit := Fold(w)
			for i++; i < len(tokens); i++ {
				unit += " " + strings.ToLower(tokens[i])
				if !IsParticle(tokens[i]) {
					break
				}
			}
			words = append(words, unit)
			continue
		}
		if Fold(w) != "" {
			words = append(words, strings.ToLower(w))
		}
	}
	if len(words) == 0 {
		return parts{}, false
	}

	if Fold(words[0]) == "" {
		return parts{}, false
	}
	p := parts{firsts: []string{Fold(words[0])}}
	if i := strings.IndexByte(words[0], '-'); i > 0 {
		a, b := Fold(words[0][:i]), Fold(words[0][i+1:])
		if a != "" && b != "" {
			p.firsts = append(p.firsts, a+"-"+b, a)
			p.middle = b[:1]
		}
	}
	rest := words[1:]
	if len(rest) == 0 {
		return p, true
	}

	seen := map[string]bool{}
	add := func(s string) {
		if len(s) > 1 && !seen[s] {
			seen[s] = true
			p.lasts = append(p.lasts, s)
		}
	}
	addWord := func(w string) {
		add(Fold(w)) // delacruz, smithjones, obrien
		if i := strings.LastIndexByte(w, ' '); i >= 0 {
			add(Fold(w[i+1:])) // cruz
		}
		if i := strings.IndexByte(w, '-'); i > 0 {
			add(Fold(w[:i]) + "-" + Fold(w[i+1:]))
			add(Fold(w[:i]))
			add(Fold(w[i+1:]))
		}
	}
	addWord(rest[len(rest)-1])
	if len(rest) > 1 {
		p.middle = Fold(rest[0])[:1]
		for _, w := range rest[:len(rest)-1] {
			addWord(w)
		}
		add(Fold(strings.Join(rest, "")))
	}
	return p, true
}

func head(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}

// Format is a username convention, named after what "John Smith" becomes.
type Format struct {
	Name  string
	build func(first, middle, last string) string
}

// Formats lists every supported convention, most common in the wild first.
var Formats = []Format{
	{"flast", func(f, m, l string) string { return f[:1] + l }},
	{"first.last", func(f, m, l string) string { return f + "." + l }},
	{"f.last", func(f, m, l string) string { return f[:1] + "." + l }},
	{"first", func(f, m, l string) string { return f }},
	{"firstl", func(f, m, l string) string { return f + l[:1] }},
	{"first.l", func(f, m, l string) string { return f + "." + l[:1] }},
	{"firstlast", func(f, m, l string) string { return f + l }},
	{"last", func(f, m, l string) string { return l }},
	{"lastf", func(f, m, l string) string { return l + f[:1] }},
	{"last.f", func(f, m, l string) string { return l + "." + f[:1] }},
	{"last.first", func(f, m, l string) string { return l + "." + f }},
	{"lastfirst", func(f, m, l string) string { return l + f }},
	{"first_last", func(f, m, l string) string { return f + "_" + l }},
	{"first-last", func(f, m, l string) string { return f + "-" + l }},
	{"f_last", func(f, m, l string) string { return f[:1] + "_" + l }},
	{"f-last", func(f, m, l string) string { return f[:1] + "-" + l }},
	{"first_l", func(f, m, l string) string { return f + "_" + l[:1] }},
	{"first-l", func(f, m, l string) string { return f + "-" + l[:1] }},
	{"last_first", func(f, m, l string) string { return l + "_" + f }},
	{"last-first", func(f, m, l string) string { return l + "-" + f }},
	{"last_f", func(f, m, l string) string { return l + "_" + f[:1] }},
	{"last-f", func(f, m, l string) string { return l + "-" + f[:1] }},
	{"lfirst", func(f, m, l string) string { return l[:1] + f }},
	{"l.first", func(f, m, l string) string { return l[:1] + "." + f }},
	{"fmlast", func(f, m, l string) string {
		if m == "" {
			return ""
		}
		return f[:1] + m + l
	}},
	{"first.m.last", func(f, m, l string) string {
		if m == "" {
			return ""
		}
		return f + "." + m + "." + l
	}},
	{"filast", func(f, m, l string) string { return head(f, 2) + l }},
	{"firla", func(f, m, l string) string { return head(f, 3) + head(l, 2) }},
	{"firlas", func(f, m, l string) string { return head(f, 3) + head(l, 3) }},
	{"lasfir", func(f, m, l string) string { return head(l, 3) + head(f, 3) }},
	{"lastfi", func(f, m, l string) string { return l + head(f, 2) }},
	{"fl", func(f, m, l string) string { return f[:1] + l[:1] }},
	{"fml", func(f, m, l string) string {
		if m == "" {
			return ""
		}
		return f[:1] + m + l[:1]
	}},
}

// SelectFormats resolves a comma-separated list such as "f.last,flast".
func SelectFormats(list string) ([]Format, error) {
	if strings.TrimSpace(list) == "" {
		return Formats, nil
	}
	var out []Format
	for _, want := range strings.Split(list, ",") {
		want = strings.ToLower(strings.TrimSpace(want))
		found := false
		for _, f := range Formats {
			if f.Name == want {
				out, found = append(out, f), true
				break
			}
		}
		if !found {
			var known []string
			for _, f := range Formats {
				known = append(known, f.Name)
			}
			return nil, fmt.Errorf("unknown format %q (known: %s)", want, strings.Join(known, ", "))
		}
	}
	return out, nil
}

// Apply builds every username that one format yields for a name.
func (f Format) Apply(tokens []string) []string {
	p, ok := split(tokens)
	if !ok {
		return nil
	}
	if len(p.lasts) == 0 {
		if f.Name == "first" {
			return p.firsts
		}
		return nil
	}
	var out []string
	for _, l := range p.lasts {
		for _, first := range p.firsts {
			if u := f.build(first, p.middle, l); u != "" {
				out = append(out, u)
			}
		}
	}
	return out
}

// InferFormats returns the formats that turn some known person into one of the
// given account names, most frequent first. Seeing "l.bennett@corp.local" next to
// "Laura Bennett" tells us the whole organisation probably uses f.last.
func InferFormats(people [][]string, accounts []string, formats []Format) []Format {
	have := map[string]bool{}
	for _, a := range accounts {
		if len(a) > 3 { // "es" or "it" match somebody's initials by chance
			have[strings.ToLower(a)] = true
		}
	}
	votes := map[string]int{}
	for _, f := range formats {
		for _, person := range people {
			for _, u := range f.Apply(person) {
				if have[u] {
					votes[f.Name]++
					break
				}
			}
		}
	}
	var out []Format
	for _, f := range formats {
		if votes[f.Name] > 0 {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return votes[out[i].Name] > votes[out[j].Name] })
	return out
}

// Usernames builds the final list, format by format, so that the most probable
// guesses for everybody come before the exotic ones for anybody.
func Usernames(people [][]string, formats []Format, anyCase bool) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, f := range formats {
		for _, person := range people {
			for _, u := range f.Apply(person) {
				add(u)
			}
		}
	}
	if anyCase {
		for _, u := range append([]string(nil), out...) {
			add(titleParts(u))
		}
		for _, u := range append([]string(nil), out...) {
			add(strings.ToUpper(u))
		}
	}
	return out
}

func titleParts(u string) string {
	b := []byte(u)
	up := true
	for i, c := range b {
		if up && c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
		up = c == '.' || c == '_' || c == '-'
	}
	return string(b)
}
