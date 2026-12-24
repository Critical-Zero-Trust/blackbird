package hats

// Regression tests on the install record: the install record lists only what
// this run's own creating calls made, is written after each creation, is checked
// when read, and a refusal writes nothing.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func recordOf(t *testing.T, e *env) *hatsconfig.InstallRecord {
	t.Helper()
	r, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatalf("no readable record: %v", err)
	}
	return r
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// A record listing paths apply never created is refused and nothing is written.
func TestRound1_PoisonedRecordRefusedNothingWritten(t *testing.T) {
	e := applyEnv(t)
	foreign := filepath.Join(e.home, "Documents")
	os.MkdirAll(foreign, 0o700)
	os.WriteFile(filepath.Join(foreign, "thesis.txt"), []byte("precious"), 0o600)
	poison := hatsconfig.InstallRecord{Version: 1, InstallationID: testInstallationID, ProfilesRoot: e.root,
		Folders: []string{"/", e.home, foreign, "relative/path"}, Markers: []string{filepath.Join(foreign, "thesis.txt")}}
	if err := hatsconfig.WriteInstallRecord(e.recPath(), &poison); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	for _, args := range [][]string{{"apply", "--config", e.cfgPath}, {"apply", "--dry-run", "--config", e.cfgPath}} {
		rc, out, er := e.run(args...)
		if rc != 1 || !strings.Contains(er, "install record") {
			t.Errorf("%v: rc=%d out=%q err=%q", args, rc, out, er)
		}
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("the tree changed")
	}
}

// A record with a size over the limit is refused, nothing written.
func TestRound1_OversizedRecordRefused(t *testing.T) {
	e := applyEnv(t)
	body := `{"version":1,"installation_id":"` + testInstallationID + `","profiles_root":"` + e.root + `","folders":[],"markers":[]}`
	os.WriteFile(e.recPath(), []byte(body+strings.Repeat(" ", hatsconfig.MaxInstallRecordBytes)), 0o600)
	before := treeState(t, e.base())
	rc, _, er := e.run("apply", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "larger") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("tree changed")
	}
}

// The first record cannot be written: nothing at all is created; once the cause is
// fixed the next run records everything it creates.
func TestRound1_RecordNotWritableCreatesNothingThenNextRunRecordsAll(t *testing.T) {
	e := applyEnv(t)
	cfgDir := filepath.Dir(e.cfgPath)
	before := treeState(t, e.base())
	if err := os.Chmod(cfgDir, 0o500); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("apply", "--config", e.cfgPath)
	os.Chmod(cfgDir, 0o700)
	if rc != 1 || !strings.Contains(er, "nothing was created") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("something was created although the record could not be written")
	}
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("second run rc=%d %q %q", rc, out, er)
	}
	rec := recordOf(t, e)
	if len(rec.Markers) != 3 || !has(rec.Folders, e.root) || len(rec.Folders) != 3 {
		t.Errorf("record = %+v", rec)
	}
}

// killedRun runs apply and, when the hook panics, treats it as the run being killed at
// that point: nothing after it ran, no deferred cleanup of the run's own is relied on.
func killedRun(e *env) (died bool) {
	defer func() {
		if recover() != nil {
			died = true
		}
	}()
	e.run("apply", "--config", e.cfgPath)
	return false
}

func anyIs(l []string, s string) bool { return has(l, s) }

// The creation succeeds but the record cannot be updated afterwards: the run stops,
// exits non-zero and names what was made and is not recorded. The next run does not
// adopt it: only what that run makes is recorded.
func TestRound2_RecordWriteFailureStopsNamesAndIsNeverAdopted(t *testing.T) {
	e := applyEnv(t)
	cfgDir := filepath.Dir(e.cfgPath)
	rootMarker := filepath.Join(e.root, browser.RootMarkerName)
	e.a.beforeRecord = func(f, m []string) {
		if anyIs(f, e.root) {
			os.Chmod(cfgDir, 0o500)
		}
	}
	rc, _, er := e.run("apply", "--config", e.cfgPath)
	os.Chmod(cfgDir, 0o700)
	e.a.beforeRecord = nil
	if rc != 1 || !exists(rootMarker) || !strings.Contains(er, "NOT recorded") || !strings.Contains(er, e.root) || !strings.Contains(er, rootMarker) {
		t.Fatalf("rc=%d err=%q marker exists=%v", rc, er, exists(rootMarker))
	}
	if exists(filepath.Join(e.root, "hat-keep")) {
		t.Error("the run went on after the record write failed")
	}
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("second run rc=%d %q %q", rc, out, er)
	}
	rec := recordOf(t, e)
	if has(rec.Folders, e.root) || has(rec.Markers, rootMarker) || len(rec.Folders) != 2 || len(rec.Markers) != 2 {
		t.Errorf("the unrecorded root was adopted by a later run: %+v", rec)
	}
}

// A run that fails partway still has what it made in the record.
func TestRound1_PartialFailureIsRecorded(t *testing.T) {
	e := applyEnv(t)
	tmpDir := filepath.Join(e.root, "hat-tmp")
	e.a.beforeRecord = func(f, m []string) {
		if anyIs(f, filepath.Join(e.root, "hat-keep")) { // after hat-keep is done, a file takes the next folder's place
			os.WriteFile(tmpDir, []byte("x"), 0o600)
		}
	}
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 1 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	rec := recordOf(t, e)
	for _, p := range []string{e.root, filepath.Join(e.root, "hat-keep")} {
		if !has(rec.Folders, p) {
			t.Errorf("record lacks %s: %+v", p, rec)
		}
	}
	for _, p := range []string{filepath.Join(e.root, browser.RootMarkerName), filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)} {
		if !has(rec.Markers, p) {
			t.Errorf("record lacks %s: %+v", p, rec)
		}
	}
	if has(rec.Folders, tmpDir) {
		t.Errorf("a file apply did not create is listed: %+v", rec)
	}
	if !strings.Contains(out, "made before the failure") || !strings.Contains(out, filepath.Join(e.root, "hat-keep")) {
		t.Errorf("output does not report what was made:\n%s", out)
	}
	if !exists(tmpDir) {
		t.Error("the file that took the folder's place was removed")
	}
}

// A run killed after it made a path and before it recorded it. Whatever an
// ordinary launch makes and fills afterwards is never recorded by a later apply.
func TestRound2_KilledRunLeavesNothingForALaterRunToAdopt(t *testing.T) {
	cases := map[string]struct {
		killAt   func(e *env) string // a path in the folders/markers of the Record call that dies
		notAfter func(e *env) []string
	}{
		"hat folder": {func(e *env) string { return filepath.Join(e.root, "hat-keep") },
			func(e *env) []string { return []string{filepath.Join(e.root, "hat-keep")} }},
		"root": {func(e *env) string { return e.root },
			func(e *env) []string {
				return []string{e.root, filepath.Join(e.root, browser.RootMarkerName)}
			}},
		"root marker": {func(e *env) string { return filepath.Join(e.root, browser.RootMarkerName) },
			func(e *env) []string { return []string{filepath.Join(e.root, browser.RootMarkerName)} }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := applyEnv(t)
			kill := c.killAt(e)
			e.a.beforeRecord = func(f, m []string) {
				if anyIs(f, kill) || anyIs(m, kill) {
					panic("killed")
				}
			}
			if !killedRun(e) {
				t.Fatal("the run was not killed")
			}
			e.a.beforeRecord = nil
			// What an ordinary launch would add: the folder is made and filled.
			data := filepath.Join(e.root, "thesis.txt")
			if name == "hat folder" {
				data = filepath.Join(e.root, "hat-keep", "Cookies")
			}
			if err := os.WriteFile(data, []byte("d"), 0o600); err != nil {
				t.Fatal(err)
			}
			if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
				t.Fatalf("rc=%d %q %q", rc, out, er)
			}
			rec := recordOf(t, e)
			for _, p := range c.notAfter(e) {
				if has(rec.Folders, p) || has(rec.Markers, p) {
					t.Errorf("%s is recorded as made by apply: %+v", p, rec)
				}
			}
		})
	}
}

// A record carrying a pending field is refused whatever it holds, nothing written.
func TestRound2_RecordWithPendingFieldIsRefused(t *testing.T) {
	e := applyEnv(t)
	os.MkdirAll(filepath.Join(e.root, "hat-keep"), 0o700)
	for _, v := range []string{`["` + filepath.Join(e.root, "hat-keep") + `"]`, `null`, `[]`} {
		raw := `{"version":1,"installation_id":"` + testInstallationID + `","profiles_root":"` + e.root + `","folders":[],"markers":[],"pending":` + v + `}`
		os.WriteFile(e.recPath(), []byte(raw), 0o600)
		before := treeState(t, e.base())
		rc, _, er := e.run("apply", "--config", e.cfgPath)
		if rc != 1 || !strings.Contains(er, "does not accept") || treeState(t, e.base()) != before {
			t.Errorf("pending=%s rc=%d err=%q or the tree changed", v, rc, er)
		}
	}
}

// A second run writes the record between this run's read and write: its entries
// are kept (union), none lost.
func TestRound2_EntriesOfAConcurrentRunAreKept(t *testing.T) {
	e := applyEnv(t)
	other := []string{filepath.Join(e.root, "hat-other")}
	otherMk := []string{filepath.Join(e.root, "hat-other", browser.ProfileMarkerName)}
	n := 0
	e.a.beforeRecord = func(f, m []string) {
		n++
		if n == 2 { // another run records its own entries now
			r := recordOf(t, e)
			r.Add(other, otherMk)
			hatsconfig.WriteInstallRecord(e.recPath(), r)
		}
	}
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("rc=%d %q %q", rc, out, er)
	}
	rec := recordOf(t, e)
	if !has(rec.Folders, other[0]) || !has(rec.Markers, otherMk[0]) || !has(rec.Folders, e.root) {
		t.Errorf("entries lost: %+v", rec)
	}
}

// The behaviour page says what the record cannot do and which windows remain.
func TestRound2_ReadmeStatesTheAcceptedLossAndWindows(t *testing.T) {
	b, err := readDoc("docs/reference/behaviour.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"attributed on a later run", "empty folder or marker", "between the folder's creation and its opening", "two runs started at the same instant"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/reference/behaviour.md lacks %q", want)
		}
	}
}

// A missing parent of the profiles root is refused by name, nothing written, and the behaviour page says so.
func TestRound1_MissingParentRefusedAndNamed(t *testing.T) {
	e := applyEnv(t)
	os.Remove(filepath.Dir(e.root))
	before := treeState(t, e.base())
	for _, args := range [][]string{{"apply", "--config", e.cfgPath}, {"apply", "--dry-run", "--config", e.cfgPath}} {
		rc, _, er := e.run(args...)
		if rc != 1 || !strings.Contains(er, filepath.Dir(e.root)) || !strings.Contains(er, "nothing was written") {
			t.Errorf("%v: rc=%d err=%q", args, rc, er)
		}
	}
	if treeState(t, e.base()) != before || exists(e.recPath()) {
		t.Error("something was written")
	}
	b, err := readDoc("docs/reference/behaviour.md")
	if err != nil || !strings.Contains(string(b), "creates no parent") {
		t.Errorf("the behaviour page does not say that no parent is created: %v", err)
	}
}

// The root check is the first thing: even a missing configuration and a corrupt record
// do not hide it.
func TestRound1_RootCheckComesBeforeAnyRead(t *testing.T) {
	e := applyEnv(t)
	os.WriteFile(e.recPath(), []byte("{"), 0o600)
	e.a.euid = func() int { return 0 }
	rc, _, er := e.run("apply", "--config", filepath.Join(e.home, "no-such-config.yaml"))
	if rc != 1 || !strings.Contains(er, "refusing to run as root") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	rc, _, er = e.run("apply", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "refusing to run as root") {
		t.Errorf("with a corrupt record: rc=%d err=%q", rc, er)
	}
}

// The install record exists after apply even when nothing had to be created.
func TestRound1_RecordWrittenWhenTreeAlreadyComplete(t *testing.T) {
	e := applyEnv(t)
	hats := []browser.ManagedHat{{Name: "keep", Class: "durable"}, {Name: "tmp", Class: "throwaway"}}
	if _, err := browser.EnsureManaged(e.root, hats, browser.Owner{ID: testInstallationID}); err != nil {
		t.Fatal(err)
	}
	rc, out, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 || !exists(e.recPath()) || !strings.Contains(out, "nothing to do") {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	rec := recordOf(t, e)
	if len(rec.Folders) != 0 || len(rec.Markers) != 0 {
		t.Errorf("record lists what existed before: %+v", rec)
	}
}

// apply never adopts a version 1 marker, whatever the owner flag of other commands.
func TestRound1_ApplyNeverAdoptsVersion1Marker(t *testing.T) {
	e := applyEnv(t)
	os.MkdirAll(e.root, 0o700)
	v1 := `{"tool":"hats-managed","version":1,"kind":"root"}` + "\n"
	os.WriteFile(filepath.Join(e.root, browser.RootMarkerName), []byte(v1), 0o600)
	before := treeState(t, e.base())
	for _, args := range [][]string{{"apply", "--config", e.cfgPath}, {"apply", "--dry-run", "--config", e.cfgPath}} {
		if rc, _, _ := e.run(args...); rc != 1 {
			t.Errorf("%v: rc=%d", args, rc)
		}
	}
	if treeState(t, e.base()) != before {
		t.Error("tree changed")
	}
}
