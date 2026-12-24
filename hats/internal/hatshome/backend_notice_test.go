package hatshome

import (
	"os"
	"strings"
	"testing"
)

// Every notice is cleaned and cut like an error sentence, each one on its own, so a long
// one cannot take the others with it.
func TestStateNoticesAreSanitisedOneByOne(t *testing.T) {
	home, _ := os.UserHomeDir()
	st := decorate(State{Notices: []string{
		"file at " + home + "/x/config.yaml.tmp-a\x07 and http://h-0123.localhost:1234/ " + strings.Repeat("w", 400),
		"second notice",
		"",
		"third", "fourth", "fifth", "sixth",
	}})
	if len(st.Notices) != MaxNotices || st.Notices[1] != "second notice" {
		t.Fatalf("notices %q", st.Notices)
	}
	n := st.Notices[0]
	if strings.Contains(n, home) && len(home) > 1 || strings.ContainsRune(n, 7) || strings.Contains(n, "localhost") || len([]rune(n)) > 300 {
		t.Errorf("notice %q", n)
	}
	if len(decorate(State{}).Notices) != 0 {
		t.Error("an empty state has notices")
	}
}
