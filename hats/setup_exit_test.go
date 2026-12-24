package hats

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// unrecordedHats is a Mac where hats were opened before apply: the folders verify as this
// installation's, but the install record does not list them. It returns the profiles root.
func unrecordedHats(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	e.freshMac()
	e.run("init", "--config", e.cfgPath)
	e.patchBrowser()
	support := filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats")
	if err := os.MkdirAll(support, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"launch", "everyday"}, {"launch", "scratch"}, {"apply"}} {
		if rc, out, errOut := e.run(append(args, "--config", e.cfgPath)...); rc != 0 {
			t.Fatalf("%v: rc=%d\n%s%s", args, rc, out, errOut)
		}
	}
	return e, filepath.Join(support, "profiles")
}

// TestSetupExitZeroHidesNoOtherFault: setup forgives unrecorded folders only when that is
// the only fault. With any second fault it must not exit 0.
func TestSetupExitZeroHidesNoOtherFault(t *testing.T) {
	e, _ := unrecordedHats(t)
	if rc, out, errOut := e.run("setup", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("setup with unrecorded folders only: rc=%d, want 0\n%s%s", rc, out, errOut)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	markers := func(root string) []string {
		ms, _ := filepath.Glob(filepath.Join(root, "hat-scratch", ".*json"))
		if len(ms) == 0 {
			t.Fatal("no marker in the hat folder; the fault would not be planted")
		}
		return ms
	}
	faults := map[string]func(e *env, root string){
		"hat folder gone": func(e *env, root string) { must(os.RemoveAll(filepath.Join(root, "hat-scratch"))) },
		"hat marker gone": func(e *env, root string) {
			for _, m := range markers(root) {
				must(os.Remove(m))
			}
		},
		"hat marker of another installation": func(e *env, root string) {
			id := regexp.MustCompile("[0-9a-f]{32}")
			for _, m := range markers(root) {
				must(os.WriteFile(m, []byte(id.ReplaceAllString(mustRead(t, m), strings.Repeat("b", 32))), 0o600))
			}
		},
		"browser gone": func(e *env, root string) { must(os.Remove(e.fake)) },
		"folder differs in letter case": func(e *env, root string) {
			must(os.Rename(filepath.Join(root, "hat-scratch"), filepath.Join(root, "HAT-scratch")))
		},
		"hat folder is a link": func(e *env, root string) {
			p := filepath.Join(root, "hat-scratch")
			must(os.Rename(p, p+"x"))
			must(os.Symlink(p+"x", p))
		},
	}
	for name, plant := range faults {
		t.Run(name, func(t *testing.T) {
			e, root := unrecordedHats(t)
			plant(e, root)
			if rc, out, errOut := e.run("setup", "--config", e.cfgPath); rc == 0 {
				t.Errorf("setup exits 0 although: %s\n%s%s", name, out, errOut)
			}
		})
	}
}
