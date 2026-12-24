package hatsedit

import (
	"os"
	"strings"
	"testing"
)

// A user's own file with a name like an interrupted edit's is not called one, and the
// notice warns that such a file can hold another program's save.
func TestLeftoverNoticeWording(t *testing.T) {
	e := newEditor(t, starter())
	if err := os.WriteFile(e.Path+".tmp-my-notes", []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := e.SetDefault("", "scratch")
	if err != nil {
		t.Fatal(err)
	}
	n := snap.Notice
	if !strings.Contains(n, "may be") || !strings.Contains(n, "another program's save") || !strings.Contains(n, "config.yaml.tmp-my-notes") {
		t.Errorf("notice %q", n)
	}
	if strings.Contains(n, "an earlier edit was interrupted") {
		t.Errorf("the notice calls a user's file an interrupted edit: %q", n)
	}
	if readBytes(t, e.Path+".tmp-my-notes") != "notes" {
		t.Error("the file was touched")
	}
	if got := Leftovers(e.Path); len(got) != 1 || !strings.HasSuffix(got[0], ".tmp-my-notes") {
		t.Errorf("Leftovers %v", got)
	}
}
