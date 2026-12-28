package hats

// Regression tests of end-to-end cases. Each asserts the safe outcome:
// the planted victim survives and the command fails or reports the refusal.
// Temp directories and a temp HOME only.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

// TestPlanTruthfulness: plan and status must not call a profile
// "marked" when launch would refuse it, and must say what a marker is (a convention).
func TestPlanTruthfulness_SameValidationAsLaunch(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	for _, h := range []string{"keep", "tmp"} {
		if rc, _, er := e.run("launch", h, "--config", e.cfgPath); rc != 0 {
			t.Fatalf("first launch %s: %s", h, er)
		}
	}
	// tmp: marker replaced by a symlink to a valid copy elsewhere.
	mk := filepath.Join(e.root, "hat-tmp", browser.ProfileMarkerName)
	b, err := os.ReadFile(mk)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(e.home), "copy.json")
	if err := os.WriteFile(other, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(mk); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, mk); err != nil {
		t.Fatal(err)
	}
	// keep: right hat and class, wrong tool.
	km := filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)
	if err := os.Remove(km); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(km, []byte(`{"tool":"someone-else","version":1,"kind":"profile","hat":"keep","class":"durable"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	victimKeep := plant(t, filepath.Join(e.root, "hat-keep"))
	victimTmp := plant(t, filepath.Join(e.root, "hat-tmp"))
	for _, cmd := range []string{"plan", "status"} {
		_, out, _ := e.run(cmd, "--config", e.cfgPath)
		if strings.Count(out, "INVALID (launch will refuse)") < 2 {
			t.Errorf("%s does not report both profiles as invalid:\n%s", cmd, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if (strings.Contains(line, "hat-keep") || strings.Contains(line, "hat-tmp")) && !strings.Contains(line, "INVALID") {
				t.Errorf("%s overclaims for %q", cmd, line)
			}
		}
		if strings.Contains(out, "marked (created by this tool)") {
			t.Errorf("%s says the tool created the directory (a marker proves only a marker file):\n%s", cmd, out)
		}
	}
	for _, h := range []string{"tmp", "keep"} {
		if rc, _, _ := e.run("launch", h, "--config", e.cfgPath); rc == 0 {
			t.Errorf("launch %s accepted an invalid marker", h)
		}
	}
	for _, v := range []string{victimKeep, victimTmp} {
		if !exists(v) {
			t.Errorf("HOLE: %s deleted", v)
		}
	}
}

// a nested root is reported and refused, nothing is created.
func TestNestedRootRefusedEndToEnd(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("setup: %s", er)
	}
	inner := filepath.Join(e.root, "hat-tmp", "inner")
	e.writeRaw(inner, "work", "durable")
	for _, args := range [][]string{{"plan"}, {"status"}, {"launch"}} {
		rc, out, er := e.run(append(args, "--config", e.cfgPath)...)
		if rc == 0 {
			t.Errorf("%v accepted a nested root:\n%s", args, out)
		}
		if !strings.Contains(out+er, "ownership marker") {
			t.Errorf("%v: no reason given: %q %q", args, out, er)
		}
	}
	if exists(inner) {
		t.Errorf("the nested root was created")
	}
}

// Existing nested root created by other means: the first configuration's throwaway
// launch is refused and the durable data inside survives.
func TestExistingNestedRootBlocksThrowawayLaunch(t *testing.T) {
	e := newEnv(t)
	fakeProcessTable(t)
	e.writeConfig("")
	if rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("setup: %s", er)
	}
	inner := filepath.Join(e.root, "hat-tmp", "inner")
	victim := plantAt2(t, filepath.Join(inner, "hat-work", "durable.txt"))
	plantAt2(t, filepath.Join(inner, browser.RootMarkerName))
	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc == 0 {
		t.Errorf("launch of the throwaway hat succeeded with a nested root inside it")
	}
	if !strings.Contains(er, "another profiles root") {
		t.Errorf("message = %q", er)
	}
	if !exists(victim) {
		t.Errorf("HOLE: the nested root's durable data was deleted")
	}
}

func plantAt2(t *testing.T, p string) string {
	t.Helper()
	plantAt(t, p)
	return p
}

// roots at other applications' data are refused up front,
// whether or not they exist, and nothing is created there.
func TestOtherApplicationsDataRootsRefused(t *testing.T) {
	e, _ := critEnv(t, "alice")
	chromeCookies := filepath.Join(e.home, "Library", "Application Support", "Google", "Chrome", "Default", "Cookies")
	plantAt(t, chromeCookies)
	for _, sub := range []string{
		"Library/Application Support/Google/Chrome", // exists, holds Chrome's data
		"Library/Application Support/Arc",           // absent
		"Library/Application Support/BraveSoftware/Brave-Browser",
		"Library/Mobile Documents/com~apple~CloudDocs/hats",
		"Library/Containers/x", "Library/Keychains", "Documents/hats", "Desktop", "Pictures/p",
	} {
		root := filepath.Join(e.home, sub)
		e.writeRaw(root, "default", "throwaway")
		for _, args := range [][]string{{"plan"}, {"launch"}} {
			if rc, _, _ := e.run(append(args, "--config", e.cfgPath)...); rc == 0 {
				t.Errorf("%s %s: accepted", args[0], sub)
			}
		}
		if _, err := os.Lstat(filepath.Join(root, browser.RootMarkerName)); err == nil {
			t.Errorf("%s: a marker was written", sub)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, "Library", "Application Support", "Arc")); err == nil {
		t.Errorf("an absent application directory was created")
	}
	if !exists(chromeCookies) {
		t.Errorf("HOLE: Chrome's data was deleted")
	}
}

// plan shows the prefixed directory names.
func TestPlanShowsPrefixedProfileDirectories(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	_, out, _ := e.run("plan", "--config", e.cfgPath)
	for _, want := range []string{filepath.Join(e.root, "hat-keep"), filepath.Join(e.root, "hat-tmp")} {
		if !strings.Contains(out, want) {
			t.Errorf("plan lacks %s:\n%s", want, out)
		}
	}
}

// an unreadable root is a refusal, never "empty".
func TestUnreadableRootRefusedEndToEnd(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}
	e := newEnv(t)
	e.writeConfig("")
	victim := plantAt2(t, filepath.Join(e.root, "something"))
	if err := os.Chmod(e.root, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(e.root, 0o700) }()
	rc, _, _ := e.run("launch", "keep", "--config", e.cfgPath)
	if rc == 0 {
		t.Errorf("launch used an unreadable root")
	}
	_, out, _ := e.run("plan", "--config", e.cfgPath)
	if !strings.Contains(out, "INVALID") && !strings.Contains(out, "unreadable") {
		t.Errorf("plan does not report the unreadable root:\n%s", out)
	}
	_ = os.Chmod(e.root, 0o700)
	if !exists(victim) {
		t.Errorf("HOLE: content of the unreadable root deleted")
	}
	if exists(filepath.Join(e.root, browser.RootMarkerName)) {
		t.Errorf("an unreadable root was adopted")
	}
}
