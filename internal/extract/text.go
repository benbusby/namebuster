package extract

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/benbusby/namebuster/internal/names"
)

var jobRE = regexp.MustCompile(`(?i)\b(ceo|cfo|cto|cio|ciso|coo|founder|manager|director|engineer|developer|administrator|sysadmin|analyst|consultant|accountant|president|chairman|assistant|officer|head of|lead|designer|technician|supervisor|secretary|teacher|professor|written by|posted by|author|gerente|directora?|jefe|jefa|responsable|t[eé]cnic[oa])\b`)

func trimWord(w string) string {
	return strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) })
}

// looksLikeWord accepts "Laura", "O'Brien", "Smith-Jones" and "LAURA".
func looksLikeWord(w string) bool {
	if w == "" || len([]rune(w)) > 25 {
		return false
	}
	for i, r := range w {
		if !unicode.IsLetter(r) && (i == 0 || (r != '-' && r != '\'' && r != '’')) {
			return false
		}
	}
	return true
}

func capitalised(w string) bool {
	for _, r := range w {
		return unicode.IsUpper(r)
	}
	return false
}

func allCaps(w string) bool { return len([]rune(w)) > 1 && w == strings.ToUpper(w) }

// nameScore rates tokens by how much they resemble a first and last name.
func nameScore(tokens []string) int {
	score := 0
	first, last := tokens[0], tokens[len(tokens)-1]
	known := names.IsFirst(first)
	if known {
		score += 3
	}
	if len(tokens) > 1 && names.IsLast(last) {
		score++
	}
	for i, t := range tokens {
		if names.IsCommon(t) {
			if i > 0 && known && names.IsLast(t) {
				score-- // "Grace Hall" can be a person
			} else {
				score -= 4
			}
		}
	}
	if allCaps(first) && !known {
		score -= 2 // most likely an acronym
	}
	return score
}

// wholeName checks whether a complete piece of text is nothing but a name.
func wholeName(text string, anyCase bool) ([]string, bool) {
	// "Bennett, Laura" is the usual order in document metadata and directories.
	if parts := strings.Split(text, ","); len(parts) == 2 {
		a, b := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if !strings.Contains(a, " ") && !strings.Contains(b, " ") && names.IsFirst(b) && !names.IsCommon(a) {
			text = b + " " + a
		}
	}
	var tokens []string
	for _, w := range strings.Fields(text) {
		if names.IsTitle(strings.Trim(w, ".,()")) {
			continue
		}
		w = strings.Trim(w, ".,:;\"“”()")
		if w == "" {
			continue
		}
		if !looksLikeWord(w) {
			return nil, false
		}
		if !anyCase && !capitalised(w) && !(len(tokens) > 0 && names.IsParticle(w)) {
			return nil, false
		}
		tokens = append(tokens, w)
	}
	// "Meet Laura Bennett", "By Laura Bennett"
	for len(tokens) > 2 && names.IsCommon(tokens[0]) {
		tokens = tokens[1:]
	}
	if len(tokens) < 2 || wordCount(tokens) > 4 || names.IsParticle(tokens[len(tokens)-1]) {
		return nil, false
	}
	return tokens, true
}

// wordCount ignores particles: "Ana de la Cruz" has two words.
func wordCount(tokens []string) int {
	n := 0
	for _, t := range tokens {
		if !names.IsParticle(t) {
			n++
		}
	}
	return n
}

func hasParticle(tokens []string) bool {
	for _, t := range tokens[1:] {
		if names.IsParticle(t) {
			return true
		}
	}
	return false
}

// runs splits running text into sequences of capitalised words. Punctuation and
// lowercase words end a sequence, except for particles and initials.
func runs(text string) [][]string {
	var out [][]string
	var cur []string
	flush := func() {
		for len(cur) > 0 && names.IsParticle(cur[len(cur)-1]) {
			cur = cur[:len(cur)-1]
		}
		if len(cur) > 0 {
			out = append(out, cur)
		}
		cur = nil
	}
	for _, raw := range strings.Fields(text) {
		w := trimWord(raw)
		for _, suffix := range []string{"'s", "’s"} {
			w = strings.TrimSuffix(w, suffix)
		}
		if raw != "" && strings.ContainsAny(raw[:1], "(\"'[") {
			flush()
		}
		switch {
		case names.IsTitle(w) && capitalised(w):
			flush()
			continue
		case !looksLikeWord(w),
			!capitalised(w) && !(len(cur) > 0 && names.IsParticle(w)),
			names.IsCommon(w) && !(len(cur) == 1 && names.IsFirst(cur[0]) && names.IsLast(w)):
			flush()
			continue
		}
		cur = append(cur, w)
		initial := len([]rune(w)) == 1
		if last := raw[len(raw)-1]; !unicode.IsLetter(rune(last)) && last < 0x80 && !(initial && last == '.') {
			flush()
		}
	}
	flush()
	return out
}

// fromText mines plain text. bonus reflects how promising its context is.
func (c *Collector) fromText(src, text string, bonus int) {
	c.emails(src, text)
	for _, line := range strings.Split(text, "\n") {
		c.line(src, line, bonus)
	}
}

func (c *Collector) line(src, line string, bonus int) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if jobRE.MatchString(line) {
		bonus++
	}
	for _, run := range runs(line) {
		if len(run) == 1 {
			if c.Loose && names.IsFirst(run[0]) && len(run[0]) > 2 {
				c.addPerson(run, 1+bonus/2, src)
			}
			continue
		}
		// Prefer to start at a known first name: "Welcome Laura Bennett".
		hit := false
		for i := 0; i+1 < len(run); i++ {
			if names.IsFirst(run[i]) && !names.IsParticle(run[i+1]) || i+2 < len(run) && names.IsFirst(run[i]) {
				tokens := run[i:]
				if len(tokens) > 3 && !hasParticle(tokens) {
					tokens = tokens[:2]
				}
				if len(tokens) > 5 {
					tokens = tokens[:5]
				}
				c.addPerson(tokens, nameScore(tokens)+bonus, src)
				hit = true
				break
			}
		}
		if !hit && len(run) <= 3 {
			c.addPerson(run, nameScore(run)+bonus, src)
		}
	}
}

// FromInput reads text typed by the user or a local text file, where a short
// line or a comma-separated item is trusted to be a name: "laura bennett, ana ruiz".
func (c *Collector) FromInput(src, text string) {
	var rest []string
	for _, line := range strings.Split(text, "\n") {
		for _, item := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ';' }) {
			item = strings.TrimSpace(item)
			tokens, ok := wholeName(item, true)
			if ok && (nameScore(tokens) >= 0 && (names.IsFirst(tokens[0]) || capitalised(tokens[0]) && capitalised(tokens[len(tokens)-1]))) {
				c.addPerson(tokens, High, src)
			} else if item != "" {
				rest = append(rest, item)
			}
		}
	}
	c.fromText(src, strings.Join(rest, "\n"), 0)
}
