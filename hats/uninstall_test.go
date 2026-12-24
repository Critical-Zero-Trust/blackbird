package hats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// uninstallEnv is applyEnv with the policy seams recorded: uninstall must never call them.
func uninstallEnv(t *testing.T) (*env, *int) {
	t.Helper()
	e := applyEnv(t)
	calls := 0
	e.a.policyRemove = func(string) (string, error) { calls++; return "", nil }
	e.a.policyInstall = func(browser.Config, []byte, string) (string, error) { calls++; return "", nil }
	return e, &calls
}

func (e *env) applied() string {
	e.t.Helper()
	before := treeState(e.t, e.base())
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		e.t.Fatalf("apply: rc=%d %q %q", rc, out, er)
	}
	return before
}

func (e *env) writeRecord(mutate func(r *hatsconfig.InstallRecord)) {
	e.t.Helper()
	r, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		e.t.Fatal(err)
	}
	mutate(r)
	b, _ := json.Marshal(r)
	if err := os.WriteFile(e.recPath(), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func TestUninstallRestoresTheStartListing(t *testing.T) {
	e, policyCalls := uninstallEnv(t)
	before := e.applied()
	if treeState(t, e.base()) == before {
		t.Fatal("apply changed nothing")
	}
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("listing differs from the start:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	for _, want := range []string{"removed:", filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName), "install record " + e.recPath() + ": removed", "machine-wide browser policy: not touched", "blackbird hats policy remove"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if *policyCalls != 0 {
		t.Error("uninstall called a policy writer")
	}
}

func TestUninstallIsIdempotent(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	if rc, out, er := e.run("uninstall", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("first: %d %q %q", rc, out, er)
	}
	before := treeState(t, e.base())
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "nothing to do") {
		t.Errorf("second: rc=%d out=%q err=%q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("second run changed the tree")
	}
}

func TestUninstallDryRunWritesAndDeletesNothing(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	before := treeState(t, e.base())
	rc, out, er := e.run("uninstall", "--dry-run", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("dry run changed the tree (record included)")
	}
	for _, want := range []string{"dry run: nothing removed or written", filepath.Join(e.root, "hat-tmp"), "not written (dry run)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestUninstallRefusesAsRoot(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	e.a.euid = func() int { return 0 }
	before := treeState(t, e.base())
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "refusing to run as root") || !strings.Contains(er, "blackbird hats policy remove") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if out != "" || treeState(t, e.base()) != before {
		t.Errorf("wrote something: %q", out)
	}
	// negative control: the same run as an ordinary user works.
	e.a.euid = func() int { return 501 }
	if rc, _, er := e.run("uninstall", "--config", e.cfgPath); rc != 0 {
		t.Errorf("non-root: %d %q", rc, er)
	}
}

func TestUninstallForeignFileSurvivesWithTheRoot(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	foreign := filepath.Join(e.root, "notes.txt")
	os.WriteFile(foreign, []byte("mine"), 0o600)
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	if b, _ := os.ReadFile(foreign); string(b) != "mine" {
		t.Error("foreign file lost")
	}
	if !exists(filepath.Join(e.root, browser.RootMarkerName)) {
		t.Error("root marker removed from a root that holds a foreign file")
	}
	for _, h := range []string{"hat-keep", "hat-tmp"} {
		if exists(filepath.Join(e.root, h)) {
			t.Errorf("negative control: the marked profile %s was not removed", h)
		}
	}
	if !exists(e.recPath()) || !strings.Contains(out, "kept, listing") {
		t.Errorf("the record must stay while something it lists is left:\n%s", out)
	}
	// A later run is a no-op with the same verdict.
	if rc2, _, _ := e.run("uninstall", "--config", e.cfgPath); rc2 != 0 {
		t.Errorf("repeat: %d", rc2)
	}
}

func TestUninstallProfileDataIsKept(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	data := filepath.Join(e.root, "hat-keep", "Default", "Cookies")
	os.MkdirAll(filepath.Dir(data), 0o700)
	os.WriteFile(data, []byte("d"), 0o600)
	rc, out, _ := e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "your profile data") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
	if !exists(data) || !exists(filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)) {
		t.Error("data or its marker removed")
	}
}

func TestUninstallForeignAndLegacyMarkersSurvive(t *testing.T) {
	for name, content := range map[string]func(e *env) string{
		"another installation": func(e *env) string {
			return `{"tool":"hats-managed","version":2,"installation":"fedcba9876543210fedcba9876543210","kind":"profile","hat":"keep","class":"durable"}` + "\n"
		},
		"version 1": func(e *env) string {
			return `{"tool":"hats-managed","version":1,"kind":"profile","hat":"keep","class":"durable"}` + "\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := uninstallEnv(t)
			e.applied()
			mp := filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)
			os.WriteFile(mp, []byte(content(e)), 0o600)
			rc, out, _ := e.run("uninstall", "--config", e.cfgPath)
			if rc != 1 || !strings.Contains(out, "REFUSED") || !strings.Contains(out, mp) {
				t.Errorf("rc=%d\n%s", rc, out)
			}
			if b, _ := os.ReadFile(mp); string(b) != content(e) {
				t.Error("marker changed or removed")
			}
		})
	}
}

func TestUninstallRecordEntriesOutsideTheRootRemoveNothing(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	outside := filepath.Join(e.base(), "Documents")
	os.MkdirAll(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "thesis.txt"), []byte("t"), 0o600)
	os.Symlink(outside, filepath.Join(e.root, "hat-link"))
	bad := []string{"/", e.home, e.base(), filepath.Dir(e.root), outside, e.root + "/..", filepath.Join(e.root, "hat-link"), "relative", filepath.Join(e.root, "hat-keep", "..", "..")}
	e.writeRecord(func(r *hatsconfig.InstallRecord) {
		r.Folders = bad
		r.Markers = []string{filepath.Join(outside, browser.ProfileMarkerName), filepath.Join(outside, "thesis.txt")}
	})
	before := treeState(t, e.base())
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("the tree changed:\n%s\n--\n%s", before, after)
	}
}

func TestUninstallRecordOfAnotherInstallationOrRootIsRefused(t *testing.T) {
	for name, mutate := range map[string]func(r *hatsconfig.InstallRecord){
		"installation": func(r *hatsconfig.InstallRecord) { r.InstallationID = "fedcba9876543210fedcba9876543210" },
		"root":         func(r *hatsconfig.InstallRecord) { r.ProfilesRoot = filepath.Dir(r.ProfilesRoot) },
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := uninstallEnv(t)
			e.applied()
			e.writeRecord(mutate)
			before := treeState(t, e.base())
			rc, _, er := e.run("uninstall", "--config", e.cfgPath)
			if rc != 1 || !strings.Contains(er, "cannot be used") || treeState(t, e.base()) != before {
				t.Errorf("rc=%d err=%q", rc, er)
			}
		})
	}
}

func TestUninstallHandEditedExtraEntries(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	user := filepath.Join(e.root, "hat-mine")
	os.MkdirAll(user, 0o700)
	os.WriteFile(filepath.Join(user, "a"), []byte("a"), 0o600)
	e.writeRecord(func(r *hatsconfig.InstallRecord) {
		r.Folders = append(r.Folders, user)
		r.Markers = append(r.Markers, filepath.Join(user, browser.ProfileMarkerName))
	})
	rc, _, _ := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 {
		t.Errorf("rc=%d", rc)
	}
	if !exists(filepath.Join(user, "a")) || !exists(user) {
		t.Error("an extra entry was removed")
	}
	if exists(filepath.Join(e.root, "hat-keep")) {
		t.Error("the genuine entries were not removed")
	}
}

func TestUninstallWithoutARecordDoesNothing(t *testing.T) {
	e, _ := uninstallEnv(t)
	before := treeState(t, e.base())
	rc, out, _ := e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "no install record") || treeState(t, e.base()) != before {
		t.Errorf("rc=%d %q", rc, out)
	}
}

func TestUninstallUsageAndHelp(t *testing.T) {
	e, _ := uninstallEnv(t)
	if rc, _, er := e.run("uninstall", "--config", e.cfgPath, "extra"); rc != 2 || !strings.Contains(er, "unexpected argument") {
		t.Errorf("rc=%d %q", rc, er)
	}
	if rc, _, er := e.run(); rc != 2 || !strings.Contains(er, "uninstall") {
		t.Errorf("usage lacks uninstall: %d %q", rc, er)
	}
}

// A record that cannot be rewritten stops the run before the next removal.
func TestUninstallStopsWhenTheRecordCannotBeUpdated(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	e.a.beforeDrop = func([]string) { os.Remove(e.recPath()) } // the record vanishes mid-run
	rc, _, _ := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 {
		t.Errorf("rc=%d", rc)
	}
	if !exists(filepath.Join(e.root, browser.RootMarkerName)) {
		t.Error("root marker removed although the record could not be kept in step")
	}
}
