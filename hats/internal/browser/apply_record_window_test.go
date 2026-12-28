package browser

// Regression tests on the install record: the result of EnsureManaged lists only
// what this call's own creating calls made; no parent of the root is created; the
// plan and the real run agree.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// snapTree lists every path under dir with its mode and content hash.
func snapTree(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			lines = append(lines, p+" ERR "+err.Error())
			return nil
		}
		fi, _ := os.Lstat(p)
		l := p + " " + fi.Mode().String()
		if fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			h := sha256.Sum256(b)
			l += " " + hex.EncodeToString(h[:])
		}
		lines = append(lines, l)
		return nil
	})
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// inWindow runs fn between the end of EnsureManaged's checks and its first write.
func inWindow(t *testing.T, fn func()) {
	t.Helper()
	old := applyAfterPlan
	applyAfterPlan = fn
	t.Cleanup(func() { applyAfterPlan = old })
}

func v2RootMarker() []byte {
	b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: testInstallationID, Kind: "root"})
	return b
}

func v2ProfMarker(hat, class string) []byte {
	b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: testInstallationID, Kind: "profile", Hat: hat, Class: class})
	return b
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// The root folder appears, with another program's data, after the plan: refused, and
// never reported as created by this call.
func TestRootMadeByAnotherProgramInWindowIsNotCreated(t *testing.T) {
	home := tempHome(t)
	parent := filepath.Join(home, "apps")
	os.MkdirAll(parent, 0o700)
	root := filepath.Join(parent, "profiles")
	inWindow(t, func() {
		os.Mkdir(root, 0o755)
		os.WriteFile(filepath.Join(root, "other-program-data"), []byte("x"), 0o600)
	})
	res, err := EnsureManaged(root, applyHats, testOwner)
	if err == nil {
		t.Fatal("a root holding another program's data was accepted")
	}
	if has(res.Folders, root) || len(res.Markers) != 0 {
		t.Errorf("reported as created: %+v", res)
	}
	if _, e := os.Lstat(filepath.Join(root, RootMarkerName)); e == nil {
		t.Error("a marker was written into a folder holding data")
	}
}

// An empty root made by another program in the window: the root is Kept, only this
// call's marker is listed.
func TestEmptyRootMadeInWindowIsKeptNotCreated(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	inWindow(t, func() { os.Mkdir(root, 0o700) })
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Folders, root) || !has(res.Kept, root) || !has(res.Markers, filepath.Join(root, RootMarkerName)) {
		t.Errorf("result %+v", res)
	}
}

// A concurrent launch made the root, its marker, a durable hat folder, its marker and
// data in the window: none of it is reported as created.
func TestLaunchMadeRootAndHatInWindowIsNotCreated(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	inWindow(t, func() {
		os.MkdirAll(filepath.Join(root, "hat-keep"), 0o700)
		os.WriteFile(filepath.Join(root, RootMarkerName), v2RootMarker(), 0o600)
		os.WriteFile(filepath.Join(root, "hat-keep", ProfileMarkerName), v2ProfMarker("keep", "durable"), 0o600)
		os.WriteFile(filepath.Join(root, "hat-keep", "Cookies"), []byte("user data"), 0o600)
	})
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Folders) != 0 || len(res.Markers) != 0 {
		t.Errorf("something launch made is reported as created: %+v", res)
	}
	if !has(res.Kept, root) || !has(res.Kept, filepath.Join(root, "hat-keep")) {
		t.Errorf("not kept: %+v", res)
	}
}

// A hat folder made empty by another program in the window: the folder is Kept, the
// marker is this call's.
func TestEmptyHatFolderMadeInWindowIsKeptMarkerIsOurs(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	inWindow(t, func() { os.Mkdir(filepath.Join(root, "hat-keep"), 0o700) })
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	if has(res.Folders, dir) || !has(res.Kept, dir) || !has(res.Markers, filepath.Join(dir, ProfileMarkerName)) {
		t.Errorf("result %+v", res)
	}
}

// beforeCreate runs fn when step creation reaches path, immediately before the
// creating call: the instant in which another program can make that very path.
func beforeCreate(t *testing.T, path string, fn func()) {
	t.Helper()
	old := applyBeforeCreate
	applyBeforeCreate = func(p string) {
		if p == path {
			fn()
		}
	}
	t.Cleanup(func() { applyBeforeCreate = old })
}

// The root folder is made by another program between the check and this call's Mkdir:
// this call's Mkdir returns "exists", so the root is Kept, never created.
func TestRootMadeJustBeforeOurMkdirIsKept(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	beforeCreate(t, root, func() { os.Mkdir(root, 0o700) })
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Folders, root) || !has(res.Kept, root) || !has(res.Markers, filepath.Join(root, RootMarkerName)) {
		t.Errorf("result %+v", res)
	}
}

// This installation's root marker is written by another program (a launch started at the
// same moment) just before this call's exclusive create: the root this run made then lacks
// this run's own marker, so it is not recorded. (An earlier version recorded the root; that
// was a defect.) The folder is still the one this run made and the marker is this
// installation's, so the run goes on with the root kept, as if the other program had made it.
// A marker of another installation there is refused (TestRootRace_ApplyMadeRootForeignMarkerRefused).
func TestRootMarkerWrittenJustBeforeOursIsNotOurs(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	mk := filepath.Join(root, RootMarkerName)
	beforeCreate(t, mk, func() { os.WriteFile(mk, v2RootMarker(), 0o600) })
	j := &recordedPaths{}
	res, err := EnsureManagedJournaled(root, nil, testOwner, j)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if has(res.Markers, mk) || has(res.Folders, root) || !has(res.Kept, root) || len(j.folders)+len(j.markers) != 0 {
		t.Errorf("result %+v recorded %v %v", res, j.folders, j.markers)
	}
}

// A hat folder made by another program just before this call's Mkdir is Kept; the
// marker this call writes into it is listed.
func TestHatFolderMadeJustBeforeOurMkdirIsKept(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	beforeCreate(t, dir, func() { os.Mkdir(dir, 0o700) })
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Folders, dir) || !has(res.Kept, dir) || !has(res.Markers, filepath.Join(dir, ProfileMarkerName)) {
		t.Errorf("result %+v", res)
	}
}

// A hat folder made by another program with data in it just before our Mkdir: refused,
// no marker written into it, nothing reported as created for it.
func TestHatFolderWithDataJustBeforeOurMkdirIsRefused(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	beforeCreate(t, dir, func() {
		os.Mkdir(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "Cookies"), []byte("d"), 0o600)
	})
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err == nil {
		t.Fatal("accepted")
	}
	if has(res.Folders, dir) || len(res.Markers) != 0 {
		t.Errorf("result %+v", res)
	}
	if _, e := os.Lstat(filepath.Join(dir, ProfileMarkerName)); e == nil {
		t.Error("marker written into a folder holding data")
	}
}

// The hat marker is written by another program just before this call's exclusive create.
func TestHatMarkerWrittenJustBeforeOursIsNotOurs(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	os.Mkdir(dir, 0o700)
	mk := filepath.Join(dir, ProfileMarkerName)
	beforeCreate(t, mk, func() { os.WriteFile(mk, v2ProfMarker("keep", "durable"), 0o600) })
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Markers) != 0 || len(res.Folders) != 0 {
		t.Errorf("result %+v", res)
	}
}

type recJournal struct {
	calls  [][]string
	failOn string // a path whose Record fails
	hook   func(folders, markers []string)
}

func (j *recJournal) Record(f, m []string) error {
	var names []string
	for _, p := range append(append([]string{}, f...), m...) {
		names = append(names, filepath.Base(p))
	}
	j.calls = append(j.calls, names)
	if j.hook != nil {
		j.hook(f, m)
	}
	for _, p := range append(append([]string{}, f...), m...) {
		if p == j.failOn {
			return errors.New("test: record not writable")
		}
	}
	return nil
}

// One Record per folder with its marker: the root, then each hat; nothing between a
// folder and its marker.
func TestJournalSeesRootAndEachHatOnce(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	j := &recJournal{}
	res, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"profiles", RootMarkerName}, {"hat-keep", ProfileMarkerName}}
	if !reflect.DeepEqual(j.calls, want) {
		t.Errorf("calls %v\nwant  %v", j.calls, want)
	}
	if len(res.Folders) != 2 || len(res.Markers) != 2 {
		t.Errorf("result %+v", res)
	}
}

// A failing record write stops the run and names what was made and not recorded.
func TestRecordFailureStopsAndNamesWhatIsNotRecorded(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	j := &recJournal{failOn: root}
	res, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
	if err == nil || !strings.Contains(err.Error(), "NOT recorded") || !strings.Contains(err.Error(), root) {
		t.Fatalf("err=%v", err)
	}
	if !has(res.Folders, root) || !has(res.Markers, filepath.Join(root, RootMarkerName)) {
		t.Errorf("result %+v", res)
	}
	if _, e := os.Lstat(filepath.Join(root, "hat-keep")); e == nil {
		t.Error("the run went on after the record write failed")
	}
	// A hat step: its folder and marker are named, the next hat is not made.
	root2 := filepath.Join(home, "profiles2")
	hat := filepath.Join(root2, "hat-keep")
	res, err = EnsureManagedJournaled(root2, applyHats, testOwner, &recJournal{failOn: hat})
	if err == nil || !strings.Contains(err.Error(), hat) || !strings.Contains(err.Error(), "NOT recorded") {
		t.Fatalf("err=%v", err)
	}
	if _, e := os.Lstat(filepath.Join(root2, "hat-tmp")); e == nil || !has(res.Folders, hat) {
		t.Errorf("result %+v", res)
	}
}

// A folder this run made is recorded only after every check
// that follows its creation passed, so a foreign marker that turns up before ours
// (a refusal) leaves the folder out of the record.
func TestFolderNotRecordedWhenMarkerFails(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	mk := filepath.Join(dir, ProfileMarkerName)
	// A foreign installation's marker appears just before ours: refused, and the folder
	// this run made is NOT recorded.
	beforeCreate(t, mk, func() {
		b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: "someone-else", Kind: "profile", Hat: "keep", Class: "durable"})
		os.WriteFile(mk, b, 0o600)
	})
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if err == nil {
		t.Fatal("a foreign marker was accepted")
	}
	if len(j.calls) != 0 || !strings.Contains(err.Error(), "NOT recorded") {
		t.Errorf("calls %v err %v", j.calls, err)
	}
}

// The hat folder this run made is replaced by another program's folder with data
// before the marker is written: the marker is not written into it, nothing recorded.
func TestHatFolderSwappedBeforeMarkerGetsNoMarkerAndIsNotRecorded(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	mk := filepath.Join(dir, ProfileMarkerName)
	beforeCreate(t, mk, func() {
		os.Rename(dir, dir+".moved")
		os.Mkdir(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "thesis.txt"), []byte("x"), 0o600)
	})
	j := &recJournal{}
	res, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if err == nil || !errors.Is(err, errMoved) {
		t.Fatalf("err=%v", err)
	}
	if _, e := os.Lstat(mk); e == nil {
		t.Error("marker written into the swapped-in folder")
	}
	if len(j.calls) != 0 || has(res.Folders, dir) || len(res.Markers) != 0 {
		t.Errorf("recorded %v result %+v", j.calls, res)
	}
	if !strings.Contains(err.Error(), "NOT recorded") {
		t.Errorf("the error does not name what is not recorded: %v", err)
	}
}

// The folder is replaced by a link to a sibling data folder: no marker there.
func TestHatFolderReplacedByLinkGetsNoMarker(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	sib := filepath.Join(root, "sibling")
	os.Mkdir(sib, 0o700)
	os.WriteFile(filepath.Join(sib, "data"), []byte("x"), 0o600)
	beforeCreate(t, filepath.Join(dir, ProfileMarkerName), func() {
		os.Rename(dir, dir+".moved")
		os.Symlink(sib, dir)
	})
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if err == nil || len(j.calls) != 0 {
		t.Fatalf("err=%v calls=%v", err, j.calls)
	}
	if _, e := os.Lstat(filepath.Join(sib, ProfileMarkerName)); e == nil {
		t.Error("marker written into the sibling folder")
	}
}

// The root is replaced after its handle was opened.
func TestRootSwappedBeforeMarkerGetsNoMarkerAndIsNotRecorded(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	beforeCreate(t, filepath.Join(root, RootMarkerName), func() {
		os.Rename(root, root+".moved")
		os.Mkdir(root, 0o700)
		os.WriteFile(filepath.Join(root, "thesis.txt"), []byte("x"), 0o600)
	})
	j := &recJournal{}
	res, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
	if !errors.Is(err, errMoved) || len(j.calls) != 0 || len(res.Folders) != 0 {
		t.Fatalf("err=%v calls=%v res=%+v", err, j.calls, res)
	}
	if _, e := os.Lstat(filepath.Join(root, RootMarkerName)); e == nil {
		t.Error("marker written into the swapped-in root")
	}
}

// The root's parent vanishing mid-run is a refusal and is not created again.
func TestParentVanishingMidRunIsRefusedNotRecreated(t *testing.T) {
	home := tempHome(t)
	parent := filepath.Join(home, "data")
	os.Mkdir(parent, 0o700)
	root := filepath.Join(parent, "profiles")
	j := &recJournal{hook: func(f, m []string) {
		if len(f) > 0 && f[0] == root {
			os.RemoveAll(parent)
		}
	}}
	_, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
	if err == nil {
		t.Fatal("no error")
	}
	if _, e := os.Lstat(parent); e == nil {
		t.Error("the parent was created again")
	}
}

func beforeRootHandle(t *testing.T, fn func()) {
	t.Helper()
	old := applyBeforeRootHandle
	applyBeforeRootHandle = func(string) { fn() }
	t.Cleanup(func() { applyBeforeRootHandle = old })
}

// The checks writeRootMarker makes through its own handle each refuse what changed
// after the checks by path (an existing empty root keeps the window open).
func TestRootHandleRechecks(t *testing.T) {
	cases := map[string]struct {
		swap func(home, root string)
		want string
	}{
		"data dropped": {func(home, root string) { os.WriteFile(filepath.Join(root, "x"), []byte("x"), 0o600) }, "no longer empty"},
		"nested": {func(home, root string) {
			os.WriteFile(filepath.Join(filepath.Dir(root), RootMarkerName), v2RootMarker(), 0o600)
		}, "nested"},
		"protected": {func(home, root string) {
			d := filepath.Join(home, "Documents")
			os.Mkdir(d, 0o700)
			os.Remove(root)
			os.Symlink(d, root)
		}, "protected"},
		"home": {func(home, root string) {
			os.Remove(root)
			os.Symlink(home, root)
		}, "home directory"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			home := tempHome(t)
			root := filepath.Join(home, "work", "profiles")
			os.MkdirAll(root, 0o700)
			beforeRootHandle(t, func() { c.swap(home, root) })
			j := &recJournal{}
			_, err := EnsureManagedJournaled(root, nil, testOwner, j)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err=%v want %q", err, c.want)
			}
			if len(j.calls) != 0 {
				t.Errorf("recorded %v", j.calls)
			}
		})
	}
}

// A hat marker appearing for another installation just before ours is refused, not
// accepted silently (the re-check after an "exists" answer).
func TestForeignHatMarkerJustBeforeOursIsRefused(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "hat-keep")
	os.Mkdir(dir, 0o700)
	mk := filepath.Join(dir, ProfileMarkerName)
	beforeCreate(t, mk, func() {
		b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: "someone-else", Kind: "profile", Hat: "keep", Class: "durable"})
		os.WriteFile(mk, b, 0o600)
	})
	if _, err := EnsureManaged(root, applyHats[:1], testOwner); err == nil {
		t.Fatal("a foreign marker was accepted")
	}
}

// No parent of the root is created, even a single missing level.
func TestNoParentCreatedAndNamed(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "missing", "profiles")
	before := snapTree(t, home)
	_, err := EnsureManaged(root, applyHats, testOwner)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, "missing")) {
		t.Fatalf("err=%v", err)
	}
	if snapTree(t, home) != before {
		t.Error("tree changed")
	}
	// A parent that is a file is refused too.
	os.WriteFile(filepath.Join(home, "afile"), []byte("x"), 0o600)
	if _, err := PlanManaged(filepath.Join(home, "afile", "profiles"), applyHats, testOwner); err == nil {
		t.Error("a file as parent accepted")
	}
}

// PlanManaged ignores AdoptLegacy as EnsureManaged does: the pair agrees.
func TestPlanIgnoresAdoptLegacy(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	os.MkdirAll(root, 0o700)
	os.WriteFile(filepath.Join(root, RootMarkerName), []byte(`{"tool":"hats-managed","version":1,"kind":"root"}`+"\n"), 0o600)
	own := Owner{ID: testInstallationID, AdoptLegacy: true}
	_, perr := PlanManaged(root, applyHats, own)
	_, eerr := EnsureManaged(root, applyHats, own)
	if perr == nil || eerr == nil {
		t.Errorf("plan err=%v ensure err=%v: a version 1 root must be refused by both", perr, eerr)
	}
}

// Dry run and real run agree on a tree that already holds an empty hat folder.
func TestPlanAgreesOnExistingEmptyHatFolder(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(root, "hat-keep"), 0o700)
	plan, err := PlanManaged(root, applyHats, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if has(plan.Folders, filepath.Join(root, "hat-keep")) || !has(plan.Kept, filepath.Join(root, "hat-keep")) {
		t.Errorf("plan reports an existing folder as created: %+v", plan)
	}
	got, err := EnsureManaged(root, applyHats, testOwner)
	if err != nil || !reflect.DeepEqual(plan, got) {
		t.Errorf("plan %+v\nrun  %+v\nerr %v", plan, got, err)
	}
}

// The old behaviour that did not change: refusals leave the tree as it was.
func TestStaticRefusalsLeaveTreeUnchanged(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	os.WriteFile(root, []byte("x"), 0o600)
	before := snapTree(t, home)
	if _, err := EnsureManaged(root, applyHats, testOwner); err == nil {
		t.Fatal("a file as root accepted")
	}
	if snapTree(t, home) != before {
		t.Error("tree changed")
	}
}
