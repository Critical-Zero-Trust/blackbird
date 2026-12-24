package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

func (e *env) mustLaunch(hat string) {
	e.t.Helper()
	if rc, _, er := e.run("launch", hat, "--config", e.cfgPath); rc != 0 {
		e.t.Fatalf("launch %s: %s", hat, er)
	}
}

// Nested root inside a throwaway profile: plan, status and launch agree.
func TestRound3_PlanStatusLaunchAgree_NestedRoot(t *testing.T) {
	e := newEnv(t)
	fakeProcessTable(t)
	e.writeConfig("")
	e.mustLaunch("keep")
	e.mustLaunch("tmp")
	nest := filepath.Join(e.root, "hat-tmp", "n")
	if err := os.MkdirAll(nest, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(e.root, browser.RootMarkerName))
	if err := os.WriteFile(filepath.Join(nest, browser.RootMarkerName), b, 0o600); err != nil {
		t.Fatal(err)
	}
	_, plan, _ := e.run("plan", "--config", e.cfgPath)
	_, status, _ := e.run("status", "--config", e.cfgPath)
	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc == 0 {
		t.Fatal("launch succeeded")
	}
	for name, out := range map[string]string{"plan": plan, "status": status} {
		if !strings.Contains(out, "INVALID (launch will refuse)") || !strings.Contains(out, "another profiles root or profile") {
			t.Errorf("%s does not give launch's refusal:\n%s", name, out)
		}
		if strings.Contains(out, "tmp") && strings.Contains(out, "hat-tmp  [present, carries this tool's ownership marker]") {
			t.Errorf("%s calls the profile owned:\n%s", name, out)
		}
	}
	if !strings.Contains(er, "another profiles root or profile") {
		t.Errorf("launch reason: %s", er)
	}
	if _, err := os.Stat(filepath.Join(e.root, "hat-tmp", ".hats-profile.json")); err != nil {
		t.Errorf("profile was touched: %v", err)
	}
}

// Dangling symbolic link as the hat folder: plan, status and launch agree.
func TestRound3_PlanStatusLaunchAgree_DanglingLink(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.mustLaunch("tmp")
	if err := os.RemoveAll(filepath.Join(e.root, "hat-tmp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.root, "nowhere"), filepath.Join(e.root, "hat-tmp")); err != nil {
		t.Fatal(err)
	}
	_, plan, _ := e.run("plan", "--config", e.cfgPath)
	_, status, _ := e.run("status", "--config", e.cfgPath)
	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc == 0 || !strings.Contains(er, "symbolic link") {
		t.Fatalf("launch rc=%d %q", rc, er)
	}
	for name, out := range map[string]string{"plan": plan, "status": status} {
		if !strings.Contains(out, "INVALID (launch will refuse)") || !strings.Contains(out, "symbolic link") {
			t.Errorf("%s does not give launch's refusal:\n%s", name, out)
		}
		if strings.Contains(out, "absent (created at first launch)") && strings.Contains(out, "tmp ") && strings.Contains(out, "hat-tmp  [absent") {
			t.Errorf("%s calls the link absent:\n%s", name, out)
		}
	}
}

// a firmlink spelling of an absent ~/Desktop is refused at plan
// and at launch, and nothing is created.
func TestRound3_FirmlinkAbsentProtectedRefusedAtPlanAndLaunch(t *testing.T) {
	e := newEnv(t)
	if _, err := os.Stat("/System/Volumes/Data" + e.home); err != nil {
		t.Skip("no /System/Volumes/Data spelling on this system")
	}
	desktop := filepath.Join(e.home, "Desktop")
	e.writeRaw("/System/Volumes/Data"+desktop, "x", "throwaway")
	prc, pout, perr := e.run("plan", "--config", e.cfgPath)
	lrc, _, lerr := e.run("launch", "--config", e.cfgPath)
	if prc == 0 || lrc == 0 {
		t.Errorf("plan rc=%d launch rc=%d; both must refuse\n%s%s", prc, lrc, pout, perr)
	}
	if !strings.Contains(pout+perr, "protected location") || !strings.Contains(lerr, "protected location") {
		t.Errorf("reasons: plan %q launch %q", pout+perr, lerr)
	}
	if _, err := os.Lstat(desktop); err == nil {
		t.Errorf("%s was created", desktop)
	}
}
