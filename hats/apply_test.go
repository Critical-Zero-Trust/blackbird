package hats

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// applyEnv is an env whose effective user is not root.
func applyEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.a.euid = func() int { return 501 }
	e.writeConfig("")
	// apply creates no parent of the profiles root.
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	return e
}

// treeState lists every path under dir with its type, mode and content hash, so two
// states are equal only when nothing was created, changed or removed.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		line := p + " " + fi.Mode().String()
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h := sha256.Sum256(b)
			line += " " + hex.EncodeToString(h[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (e *env) base() string { return filepath.Dir(e.home) }

func (e *env) recPath() string { return hatsconfig.InstallRecordPath(e.cfgPath) }

func TestApplyCreatesRootFoldersMarkersAndRecord(t *testing.T) {
	e := applyEnv(t)
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("apply: rc=%d out=%q err=%q", rc, out, er)
	}
	for _, p := range []string{
		filepath.Join(e.root, browser.RootMarkerName),
		filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName),
		filepath.Join(e.root, "hat-tmp", browser.ProfileMarkerName),
	} {
		if !exists(p) {
			t.Errorf("missing %s", p)
		}
		if !strings.Contains(out, p) {
			t.Errorf("output does not name %s:\n%s", p, out)
		}
	}
	for _, want := range []string{"created:", "left as it was:", "install record " + e.recPath() + ": written"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Folders) == 0 || len(rec.Markers) != 3 || rec.InstallationID != testInstallationID || rec.ProfilesRoot != e.root {
		t.Errorf("record = %+v", rec)
	}
	// The root itself and every missing ancestor that apply made are listed.
	hasRoot := false
	for _, f := range rec.Folders {
		if f == e.root {
			hasRoot = true
		}
	}
	if !hasRoot {
		t.Errorf("record does not list the profiles root: %+v", rec.Folders)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	e := applyEnv(t)
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("first: rc=%d %q %q", rc, out, er)
	}
	before := treeState(t, e.base())
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("second: rc=%d %q %q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("second apply changed the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	for _, want := range []string{"nothing to do", ": unchanged"} {
		if !strings.Contains(out, want) {
			t.Errorf("second run output lacks %q:\n%s", want, out)
		}
	}
	if created := strings.SplitN(out, "left as it was:", 2)[0]; strings.Contains(created, "folder  ") || strings.Contains(created, "marker  ") || !strings.Contains(created, "(nothing)") {
		t.Errorf("second run claims to have created something:\n%s", out)
	}
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	e := applyEnv(t)
	before := treeState(t, e.base())
	rc, out, er := e.run("apply", "--dry-run", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("dry run changed the tree:\n%s\n--\n%s", before, after)
	}
	if exists(e.recPath()) || exists(e.root) {
		t.Error("dry run wrote the record or the root")
	}
	for _, want := range []string{"dry run: nothing written", "would create", filepath.Join(e.root, "hat-keep"), "not written (dry run)"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}
	// The dry run lists exactly what the real run then creates.
	rc, real, _ := e.run("apply", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatal(real)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  folder  ") || strings.HasPrefix(l, "  marker  ") {
			if !strings.Contains(real, l) {
				t.Errorf("dry run line %q not in the real run:\n%s", l, real)
			}
		}
	}
}

func TestApplyRefusesAsRootAndWritesNothing(t *testing.T) {
	e := applyEnv(t)
	e.a.euid = func() int { return 0 }
	before := treeState(t, e.base())
	for _, args := range [][]string{{"apply", "--config", e.cfgPath}, {"apply", "--dry-run", "--config", e.cfgPath}} {
		rc, out, er := e.run(args...)
		if rc != 1 || !strings.Contains(er, "refusing to run as root") {
			t.Errorf("%v as root: rc=%d out=%q err=%q", args, rc, out, er)
		}
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("apply as root wrote something:\n%s\n--\n%s", before, after)
	}
	// negative control: the same configuration applies for a non-root user.
	e.a.euid = func() int { return 501 }
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Errorf("control: rc=%d %q %q", rc, out, er)
	}
}

func TestApplyRefusesUnmarkedNonEmptyRootAndWritesNothing(t *testing.T) {
	e := applyEnv(t)
	if err := os.MkdirAll(e.root, 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(e.root, "someone-elses-data")
	if err := os.WriteFile(victim, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "no ownership marker") {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("a refused apply wrote something:\n%s\n--\n%s", before, after)
	}
	// negative control: the same root, emptied, is adopted.
	if err := os.Remove(victim); err != nil {
		t.Fatal(err)
	}
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Errorf("control: rc=%d %q %q", rc, out, er)
	}
}

func TestApplyRefusesEveryRootCheckManagedRootRefuses(t *testing.T) {
	// A root that is another installation's, a version 1 root, and a dangling link
	// are all refused by CheckManagedRoot; apply refuses each and writes nothing.
	for name, setup := range map[string]func(e *env){
		"another installation": func(e *env) { plantMarkedRoot(t, e, otherInstallationID) },
		"version 1 marker":     func(e *env) { plantMarkedRoot(t, e, "") },
		"file as root": func(e *env) {
			os.MkdirAll(filepath.Dir(e.root), 0o700)
			os.WriteFile(e.root, []byte("x"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := applyEnv(t)
			setup(e)
			if _, err := browser.CheckManagedRoot(e.root, e.a.ownerForTest()); err == nil {
				t.Fatal("setup: CheckManagedRoot does not refuse this root")
			}
			before := treeState(t, e.base())
			rc, out, er := e.run("apply", "--config", e.cfgPath)
			if rc != 1 {
				t.Errorf("rc=%d out=%q err=%q", rc, out, er)
			}
			if after := treeState(t, e.base()); after != before {
				t.Errorf("wrote something:\n%s\n--\n%s", before, after)
			}
		})
	}
}

// ownerForTest is the owner of the test configuration.
func (a *app) ownerForTest() browser.Owner { return browser.Owner{ID: testInstallationID} }

func TestApplyNeverAdoptsAFolderWithDataAndNoMarker(t *testing.T) {
	e := applyEnv(t)
	// A marked root (made by this installation) whose "keep" folder holds data and no marker.
	if _, err := browser.EnsureManaged(e.root, nil, browser.Owner{ID: testInstallationID}); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(e.root, "hat-keep", "Cookies")
	if err := os.MkdirAll(filepath.Dir(data), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "hat-keep") && !strings.Contains(er, `"keep"`) {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("wrote something (the other hat's folder must not be made either):\n%s\n--\n%s", before, after)
	}
	if exists(filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)) || exists(e.recPath()) {
		t.Error("adopted the folder or wrote a record")
	}
}

func TestApplyRecordListsOnlyWhatApplyCreated(t *testing.T) {
	e := applyEnv(t)
	own := browser.Owner{ID: testInstallationID}
	// Before apply: a marked root with the "keep" hat's folder already made by this
	// installation, and an empty "tmp" folder.
	if _, err := browser.EnsureManaged(e.root, []browser.ManagedHat{{Name: "keep", Class: "durable"}}, own); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(e.root, "hat-tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	keepFolder := filepath.Join(e.root, "hat-keep")
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rec.Folders {
		if f == e.root || f == keepFolder || f == filepath.Join(e.root, "hat-tmp") {
			t.Errorf("record lists %s, which existed before apply", f)
		}
	}
	for _, m := range rec.Markers {
		if m == filepath.Join(e.root, browser.RootMarkerName) || m == filepath.Join(keepFolder, browser.ProfileMarkerName) {
			t.Errorf("record lists %s, which existed before apply", m)
		}
	}
	// The empty folder was adopted: only its marker is the record's.
	if len(rec.Folders) != 0 || len(rec.Markers) != 1 || rec.Markers[0] != filepath.Join(e.root, "hat-tmp", browser.ProfileMarkerName) {
		t.Errorf("record = %+v", rec)
	}
	if !strings.Contains(out, "left as it was:") || !strings.Contains(out, keepFolder) {
		t.Errorf("output does not say what was left:\n%s", out)
	}
}

func TestApplyWritesOnlyTheRootAndTheRecord(t *testing.T) {
	e := applyEnv(t)
	before := map[string]bool{}
	filepath.WalkDir(e.base(), func(p string, d fs.DirEntry, err error) error { before[p] = true; return nil })
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	filepath.WalkDir(e.base(), func(p string, d fs.DirEntry, err error) error {
		if before[p] {
			return nil
		}
		inRoot := p == e.root || strings.HasPrefix(p, e.root+string(filepath.Separator))
		if !inRoot && p != e.recPath() {
			t.Errorf("apply created %s outside the profiles root and the install record", p)
		}
		return nil
	})
}

func TestApplyNeverDeletesOrMoves(t *testing.T) {
	e := applyEnv(t)
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatal(er)
	}
	// Things a user (or a browser) put there afterwards, including data in a
	// throwaway profile, which launch would purge but apply must not touch.
	keep := []string{
		filepath.Join(e.root, "hat-keep", "Cookies"),
		filepath.Join(e.root, "hat-tmp", "History"),
		filepath.Join(e.root, "stray-file"),
	}
	for _, p := range keep {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := treeState(t, e.base())
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("second apply changed the tree:\n%s\n--\n%s", before, after)
	}
}

func TestApplyPlanAndStatusAgree(t *testing.T) {
	e := applyEnv(t)
	_, planBefore, _ := e.run("plan", "--config", e.cfgPath)
	_, statusBefore, _ := e.run("status", "--config", e.cfgPath)
	if !strings.Contains(planBefore, "absent (created at first launch)") || !strings.Contains(statusBefore, "no profile directory yet") {
		t.Fatalf("before apply:\n%s\n%s", planBefore, statusBefore)
	}
	// A dry run states what plan would then show.
	rc, dry, _ := e.run("apply", "--dry-run", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(dry, filepath.Join(e.root, "hat-keep")) {
		t.Fatalf("dry run: %d %s", rc, dry)
	}
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	_, planAfter, _ := e.run("plan", "--config", e.cfgPath)
	_, statusAfter, _ := e.run("status", "--config", e.cfgPath)
	for name, out := range map[string]string{"plan": planAfter, "status": statusAfter} {
		if !strings.Contains(out, "carries this tool's ownership marker") {
			t.Errorf("%s after apply does not show the marked root:\n%s", name, out)
		}
		for _, h := range []string{"keep", "tmp"} {
			ok := false
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, filepath.Join(e.root, "hat-"+h)) || (name == "status" && strings.HasPrefix(strings.TrimSpace(l), h+" ")) {
					ok = ok || strings.Contains(l, "present, carries this tool's ownership marker")
				}
			}
			if !ok {
				t.Errorf("%s after apply does not show hat %s as present and marked:\n%s", name, h, out)
			}
		}
	}
	if _, err := browser.CheckManagedRoot(e.root, browser.Owner{ID: testInstallationID}); err != nil {
		t.Errorf("launch's own root check refuses what apply made: %v", err)
	}
	for _, h := range []struct{ n, c string }{{"keep", "durable"}, {"tmp", "throwaway"}} {
		if st, err := browser.ProfileOwnership(e.root, h.n, h.c, browser.Owner{ID: testInstallationID}); err != nil || st != "owned" {
			t.Errorf("hat %s: %q %v", h.n, st, err)
		}
	}
}

func TestApplyRefusesAnInstallRecordOfAnotherInstallation(t *testing.T) {
	e := applyEnv(t)
	bad := hatsconfig.InstallRecord{Version: 1, InstallationID: otherInstallationID, ProfilesRoot: e.root, Folders: []string{}, Markers: []string{}}
	if err := hatsconfig.WriteInstallRecord(e.recPath(), &bad); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "install record") {
		t.Errorf("rc=%d %q %q", rc, out, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("wrote something:\n%s\n--\n%s", before, after)
	}
}

func TestApplyUsageErrors(t *testing.T) {
	e := applyEnv(t)
	if rc, _, er := e.run("apply", "extra", "--config", e.cfgPath); rc != 2 || !strings.Contains(er, "unexpected argument") {
		t.Errorf("rc=%d %q", rc, er)
	}
	if rc, _, er := e.run("apply", "--nope"); rc != 2 {
		t.Errorf("rc=%d %q", rc, er)
	}
	if exists(e.root) || exists(e.recPath()) {
		t.Error("a usage error wrote something")
	}
}
