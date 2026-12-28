package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The update command runs the update script next to the program and nothing else. These tests put a
// stand-in script there, which records that it ran and exits with a chosen code; the script itself
// (download, the release's trust checks, the install, prove and the way back) has its own tests in
// the release tooling, against a stand-in release page.

// updateDir makes a folder holding a program file and, if script is not empty, a stand-in update
// script, and points the command at that program.
func updateDir(t *testing.T, e *env, sub, script string) (dir, ranFile string) {
	t.Helper()
	dir = filepath.Join(filepath.Dir(e.home), sub)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blackbird"), []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	ranFile = filepath.Join(dir, "ran.txt")
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, updateScriptName), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "blackbird")
	e.a.exeFn = func() (string, error) { return exe, nil }
	e.a.euid = func() int { return 501 }
	return dir, ranFile
}

func standinUpdateScript(code int) string {
	return "#!/bin/sh\necho \"ran $# $(cd \"$(dirname \"$0\")\" && pwd -P)\" > \"$(dirname \"$0\")/ran.txt\"\necho \"script output\"\nexit " + string(rune('0'+code)) + "\n"
}

func TestUpdateRunsTheScriptNextToTheProgram(t *testing.T) {
	e := newEnv(t)
	dir, ran := updateDir(t, e, "bin", standinUpdateScript(0))
	code, out, errs := e.run("update")
	if code != 0 || !strings.Contains(out, "script output") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errs)
	}
	b, err := os.ReadFile(ran)
	if err != nil {
		t.Fatalf("the script did not run: %v", err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if got := strings.TrimSpace(string(b)); got != "ran 0 "+real {
		t.Errorf("the script ran as %q, want no arguments in %s", got, real)
	}
}

func TestUpdatePassesTheScriptsRefusalOn(t *testing.T) {
	for _, c := range []struct{ script, want int }{{1, 1}, {2, 2}, {3, 1}} {
		e := newEnv(t)
		updateDir(t, e, "bin", standinUpdateScript(c.script))
		if code, _, errs := e.run("update"); code != c.want {
			t.Errorf("script exit %d: command exit %d, want %d (stderr %q)", c.script, code, c.want, errs)
		}
	}
}

// Without the script (a hand build, or an install made by 0.1.0) the command says how to update by
// hand and changes nothing. Control: the same folder with the script runs it.
func TestUpdateWithoutTheScriptSaysHowToUpdateByHand(t *testing.T) {
	e := newEnv(t)
	dir, ran := updateDir(t, e, "bin", "")
	code, out, errs := e.run("update")
	if code != 1 || out != "" {
		t.Fatalf("exit %d stdout %q", code, out)
	}
	for _, want := range []string{"no update script next to this program", "built by hand", "version 0.1.0", "./install.sh", "Nothing was changed"} {
		if !strings.Contains(errs, want) {
			t.Errorf("stderr lacks %q: %q", want, errs)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the folder changed: %v", entries)
	}
	if err := os.WriteFile(filepath.Join(dir, updateScriptName), []byte(standinUpdateScript(0)), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := e.run("update"); code != 0 {
		t.Fatalf("control: with the script, exit %d stderr %q", code, errs)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Errorf("control: the script did not run")
	}
}

// A script that is a symbolic link or a folder is not run.
func TestUpdateRunsOnlyARegularScript(t *testing.T) {
	e := newEnv(t)
	dir, ran := updateDir(t, e, "bin", "")
	target := filepath.Join(dir, "elsewhere.sh")
	if err := os.WriteFile(target, []byte(standinUpdateScript(0)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, updateScriptName)); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := e.run("update"); code != 1 || !strings.Contains(errs, "no update script") {
		t.Errorf("a linked script: exit %d stderr %q", code, errs)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a linked script was run")
	}
}

// A Homebrew install is told to use brew upgrade, and its script, if any, is not run. Control: the
// same layout outside a Cellar folder runs the script.
func TestUpdateHomebrewInstallIsToldToUseBrew(t *testing.T) {
	e := newEnv(t)
	_, ran := updateDir(t, e, filepath.Join("Cellar", "blackbird", "0.1.0", "bin"), standinUpdateScript(0))
	code, out, errs := e.run("update")
	if code != 1 || out != "" || !strings.Contains(errs, "brew upgrade blackbird") || !strings.Contains(errs, "Nothing was changed") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errs)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the script of a Homebrew install was run")
	}
	e2 := newEnv(t)
	_, ran2 := updateDir(t, e2, filepath.Join("NotCellar", "blackbird", "0.1.0", "bin"), standinUpdateScript(0))
	if code, _, errs := e2.run("update"); code != 0 {
		t.Fatalf("control: exit %d stderr %q", code, errs)
	}
	if _, err := os.Stat(ran2); err != nil {
		t.Error("control: the script did not run")
	}
}

func TestUpdateRefusesRootAndArguments(t *testing.T) {
	e := newEnv(t)
	_, ran := updateDir(t, e, "bin", standinUpdateScript(0))
	e.a.euid = func() int { return 0 }
	if code, _, errs := e.run("update"); code != 1 || !strings.Contains(errs, "blackbird hats update: refusing to run as root") {
		t.Errorf("as root: exit %d stderr %q", code, errs)
	}
	e.a.euid = func() int { return 501 }
	if code, _, _ := e.run("update", "now"); code != 2 {
		t.Errorf("an argument: exit %d, want 2", code)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the script ran on a refused command")
	}
	if code, _, _ := e.run("update"); code != 0 {
		t.Errorf("control: as a user with no argument, exit %d", code)
	}
}

// Without the test seam the command takes this program's own file with links resolved, so a link on PATH
// to the installed program finds the script next to the program, not next to the link. Control: the
// path of the running test program, resolved by hand, is the same.
func TestUpdateFindsTheProgramsOwnFileWithLinksResolved(t *testing.T) {
	a := &app{}
	got, err := a.executablePath()
	if err != nil {
		t.Fatal(err)
	}
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("executablePath = %q, want %q", got, want)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "blackbird")
	if err := os.Symlink(want, link); err != nil {
		t.Fatal(err)
	}
	if r, _ := filepath.EvalSymlinks(link); r != want {
		t.Errorf("a link to the program resolves to %q, not %q", r, want)
	}
}
