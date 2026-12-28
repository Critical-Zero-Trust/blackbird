package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Launch, plan and status refuse root like apply and uninstall;
// a normal user is unchanged.
func TestRootRefusedForLaunchPlanStatus(t *testing.T) {
	for _, cmd := range []string{"launch", "plan", "status"} {
		e := newEnv(t)
		e.writeConfig("")
		e.a.euid = func() int { return 0 }
		code, out, errs := e.run(cmd, "--config", e.cfgPath)
		if code != 1 {
			t.Errorf("%s as root: exit %d, want 1", cmd, code)
		}
		if !strings.Contains(errs, "refusing to run as root") || out != "" {
			t.Errorf("%s as root: stderr %q stdout %q", cmd, errs, out)
		}
		if _, err := os.Stat(e.root); err == nil {
			t.Errorf("%s as root created the profiles root", cmd)
		}
		e.a.euid = func() int { return 501 }
		code, _, errs = e.run(cmd, "--config", e.cfgPath)
		if code != 0 || strings.Contains(errs, "root") {
			t.Errorf("%s as a user: exit %d stderr %q", cmd, code, errs)
		}
	}
}

// The five refusals that name the commands that do need root name both policy
// commands, and no longer say that only `policy install` needs root. Control: the
// old sentence would fail the second check, and a run as an ordinary user does
// not print the sentence at all.
func TestRootRefusalNamesBothPolicyCommands(t *testing.T) {
	const want = "only `blackbird hats policy install` and `blackbird hats policy remove` need root"
	const old = "only `blackbird hats policy install` needs root"
	for _, cmd := range []string{"plan", "status", "launch", "apply", "remove"} {
		e := applyEnv(t)
		args := []string{cmd, "--config", e.cfgPath}
		if cmd == "remove" {
			args = append(args, "keep", "--yes")
		}
		e.a.euid = func() int { return 0 }
		code, _, errs := e.run(args...)
		if code != 1 || !strings.Contains(errs, "blackbird hats "+cmd+": refusing to run as root") {
			t.Fatalf("%s as root: exit %d stderr %q", cmd, code, errs)
		}
		if !strings.Contains(errs, want) {
			t.Errorf("%s as root: stderr lacks %q: %q", cmd, want, errs)
		}
		if strings.Contains(errs, old) {
			t.Errorf("%s as root: stderr still has the old text %q: %q", cmd, old, errs)
		}
		e.a.euid = func() int { return 501 }
		_, _, errs = e.run(args[:3]...)
		if strings.Contains(errs, want) {
			t.Errorf("%s as a user: stderr has the root sentence: %q", cmd, errs)
		}
	}
	// Negative control: the check above can fail. The old sentence does not
	// contain the new one.
	if strings.Contains(old, want) || !strings.Contains(old, "needs root") {
		t.Fatal("control: the old and new sentences are not told apart")
	}
}

// init refuses root like the other commands, before it writes anything; a normal user
// still gets the starter file.
func TestRootRefusedForInit(t *testing.T) {
	e := newEnv(t)
	e.a.euid = func() int { return 0 }
	code, out, errs := e.run("init", "--config", e.cfgPath)
	if code != 1 || out != "" || !strings.Contains(errs, "blackbird hats init: refusing to run as root") {
		t.Errorf("init as root: exit %d stdout %q stderr %q", code, out, errs)
	}
	if _, err := os.Lstat(filepath.Dir(e.cfgPath)); err == nil {
		t.Error("init as root created the configuration folder")
	}
	// Control: the same command as a normal user writes the file.
	e.a.euid = func() int { return 501 }
	code, _, errs = e.run("init", "--config", e.cfgPath)
	if code != 0 || strings.Contains(errs, "root") {
		t.Fatalf("init as a user: exit %d stderr %q", code, errs)
	}
	if fi, err := os.Lstat(e.cfgPath); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("init as a user did not write %s: %v", e.cfgPath, err)
	}
}
