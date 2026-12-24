package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// `edit --color` is tested through the command: a color is set, emptied, and a bad
// one is refused with the configuration's own sentence and leaves the file unchanged.
func TestEditColorSetEmptyAndRefused(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("add", "work", "--class", "durable", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("add rc=%d %s", rc, er)
	}
	color := func() string {
		f, err := hatsconfig.Load(e.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range f.Hats {
			if h.Name == "work" {
				return h.ThemeColor
			}
		}
		t.Fatal("hat work is gone")
		return ""
	}

	rc, out, er := e.run("edit", "work", "--color", "#102030", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "changed hat \"work\": color") {
		t.Fatalf("edit --color rc=%d\n%s\n%s", rc, out, er)
	}
	if got := color(); got != "#102030" {
		t.Errorf("theme_color after --color #102030 = %q", got)
	}

	rc, out, er = e.run("edit", "work", "--color", "", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "changed hat \"work\": color") {
		t.Fatalf("edit --color \"\" rc=%d\n%s\n%s", rc, out, er)
	}
	if got := color(); got != "" {
		t.Errorf("theme_color after --color \"\" = %q, want empty", got)
	}

	// Set again, then a bad value: refused, file bytes unchanged.
	if rc, _, er := e.run("edit", "work", "--color", "10,20,30", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("edit --color 10,20,30 rc=%d %s", rc, er)
	}
	before, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	rc, out, er = e.run("edit", "work", "--color", "nonsense", "--config", e.cfgPath)
	if rc == 0 {
		t.Fatalf("a bad color was accepted\n%s", out)
	}
	t.Logf("refusal text: %q", er)
	if !strings.Contains(er, `theme_color must be "R,G,B" (0-255) or "#RRGGBB"`) {
		t.Errorf("the refusal does not give the documented sentence: %q", er)
	}
	after, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("the configuration file changed after a refused color")
	}
	if got := color(); got != "10,20,30" {
		t.Errorf("theme_color after a refused edit = %q", got)
	}
}
