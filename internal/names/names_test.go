package names

import (
	"strings"
	"testing"
)

func TestUsernames(t *testing.T) {
	for name, want := range map[string]string{
		"Laura Bennett":    "l.bennett laura.bennett laura.b lbennett laurab bennett.l laurabennett bennettl lb",
		"Ana García López": "agarcia alopez ana.garcia ana.lopez agarcialopez aglopez",
		"Juan de la Cruz":  "jdelacruz jcruz juan.cruz",
		"Emma Smith-Jones": "esmithjones esmith-jones esmith ejones",
		"Siobhán O'Brien":  "sobrien siobhan.obrien",
		"Jean-Luc Møller":  "jmoller jeanluc.moller jean.moller jlmoller",
		"John F. Kennedy":  "jkennedy jfkennedy john.f.kennedy",
		"Laura":            "laura",
	} {
		got := Usernames([][]string{strings.Fields(name)}, Formats, false)
		for _, w := range strings.Fields(want) {
			found := false
			for _, g := range got {
				found = found || g == w
			}
			if !found {
				t.Errorf("%s: missing %s in %v", name, w, got)
			}
		}
	}
}

func TestOddNamesDoNotPanic(t *testing.T) {
	for _, name := range []string{"", "-", "李 小龙", "A B", "- -", "Bo-", "X-", "'' ''", "de la", "O' D'"} {
		Usernames([][]string{strings.Fields(name)}, Formats, true)
	}
}

func TestMostLikelyFormatsComeFirst(t *testing.T) {
	people := [][]string{{"Laura", "Bennett"}, {"Omar", "Vidal"}}
	got := Usernames(people, Formats, false)
	if got[0] != "lbennett" || got[1] != "ovidal" {
		t.Errorf("got %v", got[:4])
	}
}

func TestInferFormats(t *testing.T) {
	people := [][]string{{"Laura", "Bennett"}, {"Omar", "Vidal"}}
	got := InferFormats(people, []string{"info", "omar.v"}, Formats)
	if len(got) != 1 || got[0].Name != "first.l" {
		t.Errorf("got %v", got)
	}
}
