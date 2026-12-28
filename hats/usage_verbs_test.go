package hats

// The usage text of hats names only its own verbs. Negative control: a planted word that is
// not a verb of hats must fail the check.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// hatsVerbs is every verb run() dispatches (main.go, the switch in run).
var hatsVerbs = map[string]bool{
	"init": true, "plan": true, "status": true, "launch": true, "apply": true,
	"uninstall": true, "remove": true, "prove": true, "doctor": true, "policy": true, "version": true,
	"setup": true, "home": true, "add": true, "edit": true, "start-page": true, "update": true,
}

// otherProgramVerbs are words that are not verbs of hats. Usage must not list them and
// running them is a usage error.
var otherProgramVerbs = []string{"frobnicate", "sync", "export", "serve", "reap", "flush"}

var usageVerbLine = regexp.MustCompile(`(?m)^  ([a-z][a-z-]*)\b`)

// usageProblems returns what is wrong with a usage text: a listed verb that is not one of
// ours, or a word that is not a verb of hats anywhere in the command list.
func usageProblems(usage string) []string {
	var bad []string
	listed := map[string]bool{}
	for _, m := range usageVerbLine.FindAllStringSubmatch(usage, -1) {
		listed[m[1]] = true
		if !hatsVerbs[m[1]] {
			bad = append(bad, "lists "+m[1])
		}
	}
	for v := range hatsVerbs {
		if !listed[v] {
			bad = append(bad, "does not list "+v)
		}
	}
	for _, line := range strings.Split(usage, "\n") {
		for _, v := range otherProgramVerbs {
			if strings.HasPrefix(strings.TrimSpace(line), v+" ") {
				bad = append(bad, "names a word that is not a verb of hats:  "+v)
			}
		}
	}
	return bad
}

func TestUsage_NamesOnlyOwnVerbs(t *testing.T) {
	e := newEnv(t)
	w2RequireTempHome(t)
	_, _, usage := e.run() // no arguments: usage on stderr
	if bad := usageProblems(usage); len(bad) != 0 {
		t.Errorf("usage text: %v\n%s", bad, usage)
	}
	// these words are unknown verbs here: usage error, nothing run.
	for _, v := range otherProgramVerbs {
		if rc, out, _ := e.run(v); rc != 2 || out != "" {
			t.Errorf("blackbird hats %s: rc=%d out=%q, want a usage error (2) and no output", v, rc, out)
		}
	}
	// negative control: the same check fails on a usage text with a planted verb, and on
	// one with a verb of ours removed.
	planted := strings.Replace(usage, "  version ", "  enroll   [--ca-url URL]   enroll\n  version ", 1)
	if planted == usage || len(usageProblems(planted)) == 0 {
		t.Error("negative control: a planted foreign verb was not detected")
	}
	if len(usageProblems(strings.Replace(usage, "  prove ", "  prov_ ", 1))) == 0 {
		t.Error("negative control: a removed own verb was not detected")
	}
}

// w2HomeInside reports whether home is inside root (a path-element prefix, not a string
// prefix), both resolved. The guard below calls it with the test's own temporary folder.
func w2HomeInside(home, root string) bool {
	h, err1 := filepath.EvalSymlinks(home)
	r, err2 := filepath.EvalSymlinks(root)
	if err1 != nil || err2 != nil || h == "" || r == "" {
		return false
	}
	rel, err := filepath.Rel(r, h)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// w2RequireTempHome fails the test when HOME is not a folder inside this test's own
// temporary folder, so a test that forgot to set a temporary home cannot touch the real
// one even on a plain `go test`.
func w2RequireTempHome(t *testing.T) {
	t.Helper()
	if !w2HomeInside(os.Getenv("HOME"), filepath.Dir(t.TempDir())) {
		t.Fatalf("HOME is not inside this test's temporary folder: refusing to run (it could be the real home)")
	}
}

// The guard itself: a made-up real-looking home, the temporary root itself, a sibling
// that only shares a string prefix, and an empty value are all refused; a folder inside
// the root is accepted.
func TestCoexist_HomeGuardRefusesAnythingOutsideTheTestTempFolder(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "home")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if !w2HomeInside(inside, root) {
		t.Error("a folder inside the temporary root was refused")
	}
	for name, h := range map[string]string{
		"real-looking home": "/home/example-user",
		"the root itself":   root,
		"string-prefix kin": root + "-other",
		"empty":             "",
		"parent":            filepath.Dir(root),
	} {
		if w2HomeInside(h, root) {
			t.Errorf("%s: %q was accepted as inside %q", name, h, root)
		}
	}
	t.Setenv("HOME", "/home/example-user")
	if w2HomeInside(os.Getenv("HOME"), filepath.Dir(t.TempDir())) {
		t.Error("a HOME set to a made-up real home passed the check the guard uses")
	}
}
