package browser

// Deleting by identity: every delete of a hat folder (and of the marker file inside it) acts on
// the identity it checked. All fixtures are temporary folders under a temporary HOME;
// no browser is started.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeF(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------- sweep

func TestSweep_FinishesOnlyVerifiedTombstones(t *testing.T) {
	f := newTombFixture(t)
	hexN := func(c string) string { return tombstonePrefix + strings.Repeat(c, 32) }
	good := filepath.Join(f.root, hexN("a"))
	mine := mustRead(t, filepath.Join(f.g, ProfileMarkerName))
	plantTombData(good)
	writeF(t, filepath.Join(good, ProfileMarkerName), string(mine))

	// kept: each of these must survive the sweep
	keep := map[string]string{}
	add := func(name, victim string) { keep[filepath.Join(f.root, name)] = victim }

	// 1 durable class
	durable := filepath.Join(f.root, hexN("b"))
	markProfile(t, f.root, "dur", "durable")
	if err := os.Rename(filepath.Join(f.root, "hat-dur"), durable); err != nil {
		t.Fatal(err)
	}
	plantTombData(durable)
	add(hexN("b"), filepath.Join(durable, "Default", "Cookies"))
	// 2 no marker, holds data
	nomark := filepath.Join(f.root, hexN("c"))
	plantTombData(nomark)
	add(hexN("c"), filepath.Join(nomark, "Default", "Cookies"))
	// 3 another installation's marker
	other := filepath.Join(f.root, hexN("d"))
	plantTombData(other)
	rh := mustRoot(t, f.root)
	if err := writeMarker(rh, hexN("d")+"/"+ProfileMarkerName, marker{Kind: "profile", Hat: "x", Class: "throwaway"}, Owner{ID: "fedcba9876543210fedcba9876543210"}); err != nil {
		t.Fatal(err)
	}
	rh.Close()
	add(hexN("d"), filepath.Join(other, "Default", "Cookies"))
	// 4 own marker but a nested marker inside
	nested := filepath.Join(f.root, hexN("e"))
	plantTombData(nested)
	writeF(t, filepath.Join(nested, ProfileMarkerName), string(mine))
	writeF(t, filepath.Join(nested, "Default", RootMarkerName), "{}")
	add(hexN("e"), filepath.Join(nested, "Default", "Cookies"))
	// 5 a link at a tombstone name, to a foreign folder with data
	link := filepath.Join(f.root, hexN("f"))
	if err := os.Symlink(f.other, link); err != nil {
		t.Fatal(err)
	}
	add(hexN("f"), filepath.Join(f.other, "Default", "Cookies"))
	// 6 a name that is not exactly a tombstone name, with own marker and data
	odd := filepath.Join(f.root, tombstonePrefix+"nothex")
	plantTombData(odd)
	writeF(t, filepath.Join(odd, ProfileMarkerName), string(mine))
	add(tombstonePrefix+"nothex", filepath.Join(odd, "Default", "Cookies"))
	// 7 a plain file at a tombstone name
	file := filepath.Join(f.root, hexN("1"))
	writeF(t, file, "user data")
	add(hexN("1"), file)

	// a tombstone that is empty and unmarked: removed (directory-only removal)
	empty := filepath.Join(f.root, hexN("2"))
	os.Mkdir(empty, 0o700)

	rr := mustRoot(t, f.root)
	defer rr.Close()
	removed, skipped, errs := sweepTombstones(&managedRoot{Root: rr, own: testOwner})
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	mustNotExist(t, good, "the tombstone with this installation's throwaway marker")
	mustNotExist(t, empty, "the empty tombstone")
	if len(removed) != 2 {
		t.Errorf("removed %v", removed)
	}
	for tomb, victim := range keep {
		if _, err := os.Lstat(victim); err != nil {
			t.Errorf("%s: %v", tomb, err)
		}
	}
	if len(skipped) != 6 { // the six tombstone-shaped names that were not eligible (not the odd name)
		t.Errorf("skipped %v", skipped)
	}
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "a real group folder")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "foreign folder")
}

// A killed run: the tombstone holds the marker (removed last) and part of the data.
// A purge of another group finishes it; the sweep goes through the handle, so a link
// inside it is removed, never followed.
func TestSweep_LeftoverWithLinkInsideNeverFollowed(t *testing.T) {
	f := newTombFixture(t)
	left := filepath.Join(f.root, tombstonePrefix+strings.Repeat("9", 32))
	plantTombData(left)
	writeF(t, filepath.Join(left, ProfileMarkerName), string(mustRead(t, filepath.Join(f.g, ProfileMarkerName))))
	if err := os.Symlink(f.other, filepath.Join(left, "Default", "ln")); err != nil {
		t.Fatal(err)
	}
	if removed, err := f.purge(); err != nil || !removed {
		t.Fatalf("purge: %v %v", removed, err)
	}
	mustNotExist(t, left, "the leftover tombstone")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "folder behind the link")
}

// A purge that is refused does not sweep.
func TestSweep_NotRunAfterRefusedPurge(t *testing.T) {
	f := newTombFixture(t)
	left := filepath.Join(f.root, tombstonePrefix+strings.Repeat("8", 32))
	plantTombData(left)
	writeF(t, filepath.Join(left, ProfileMarkerName), string(mustRead(t, filepath.Join(f.g, ProfileMarkerName))))
	setSeams(t, func() { os.WriteFile(filepath.Join(f.g, "Default", RootMarkerName), []byte("{}"), 0o600) }, nil)
	if _, err := f.purge(); err == nil {
		t.Fatal("purge accepted")
	}
	mustExist(t, filepath.Join(left, "Default", "Cookies"), "leftover (no sweep after a refusal)")
}

// The marker is removed last: a purge that fails part way (a folder that cannot be
// emptied) leaves the tombstone still carrying its marker, so the next purge's sweep
// recognises and finishes it.
func TestEmptyAndRemove_FailsPartWay_MarkerKept_SweepFinishes(t *testing.T) {
	f := newTombFixture(t)
	locked := filepath.Join(f.g, "Default")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.WalkDir(f.root, func(p string, d os.DirEntry, err error) error { os.Chmod(p, 0o700); return nil })
	})
	if _, err := f.purge(); err == nil {
		t.Skip("running with rights that ignore the folder mode")
	}
	var tomb string
	es, _ := os.ReadDir(f.root)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), tombstonePrefix) {
			tomb = filepath.Join(f.root, e.Name())
		}
	}
	if tomb == "" {
		t.Fatal("no tombstone left")
	}
	mustExist(t, filepath.Join(tomb, ProfileMarkerName), "the marker (removed last)")
	os.Chmod(filepath.Join(tomb, "Default"), 0o700)
	// another group's purge finishes it
	markProfile(t, f.root, "h", "throwaway")
	if removed, err := purgeManaged(filepath.Join(f.root, "hat-h"), f.root, "h", testOwner); err != nil || !removed {
		t.Fatalf("purge h: %v %v", removed, err)
	}
	mustNotExist(t, tomb, "the tombstone of the failed run")
}

// ---------------------------------------------------------------- last step

// The verified folder is moved aside inside the root in the window before the final
// removal, and an empty folder is put at the tombstone name: the verified folder is
// found and removed at its new name (no empty folder left behind, success reported
// only then). The empty folder at the tombstone name is the stated residual.
func TestRemoveOwned_VerifiedFolderMovedInWindow_FoundAndRemoved(t *testing.T) {
	f := newTombFixture(t)
	moved := filepath.Join(f.root, "moved-1")
	setAllSeams(t, r1Seams{afterFinal: func(tomb string) {
		p := filepath.Join(f.root, tomb)
		if err := os.Rename(p, moved); err != nil {
			t.Fatal(err)
		}
		os.Mkdir(p, 0o700)
	}})
	removed, err := f.purge()
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	mustNotExist(t, moved, "the verified (emptied) folder")
	mustNotExist(t, f.g, "the purged folder")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "foreign folder")
}

// The verified folder is moved again in every one of the three rounds of the last step
// (a program that keeps moving it while it is being removed). The call does not report
// success, names where the emptied folder is now, and says it holds nothing. Nothing
// else is touched. Control: a folder moved in the first round only is removed (the test
// above), and the same hook that does nothing lets the purge succeed.
func TestRemoveOwned_VerifiedFolderMovedInEveryRound_FailsAndNamesWhereItIs(t *testing.T) {
	f := newTombFixture(t)
	var last string
	setAllSeams(t, r1Seams{})
	removeSeamEachRound = func(name string, attempt int) {
		last = fmt.Sprintf("moved-round-%d", attempt)
		if err := os.Rename(filepath.Join(f.root, name), filepath.Join(f.root, last)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { removeSeamEachRound = nil })
	removed, err := f.purge()
	if err == nil || removed {
		t.Fatalf("removed=%v err=%v: the call must fail", removed, err)
	}
	want := fmt.Sprintf("was emptied but its set-aside folder is still on disk as %q (it was moved while being removed); it holds nothing", last)
	if last != "moved-round-2" || !strings.Contains(err.Error(), want) {
		t.Errorf("last %q, sentence %q lacks %q", last, err, want)
	}
	if es, rerr := os.ReadDir(filepath.Join(f.root, last)); rerr != nil || len(es) != 0 {
		t.Errorf("the folder named in the sentence: %v %v", es, rerr)
	}
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "foreign folder")
	// control: the hook that moves nothing lets the same purge succeed
	g := newTombFixture(t)
	removeSeamEachRound = func(string, int) {}
	if removed, err := g.purge(); err != nil || !removed {
		t.Fatalf("control: removed=%v err=%v", removed, err)
	}
	mustNotExist(t, g.g, "the purged folder")
}

// Moved aside and the name left NON-empty by someone else: the foreign data survives,
// the emptied verified folder is found and removed, and the call does not claim success
// for the foreign folder.
func TestRemoveOwned_VerifiedFolderMovedAndForeignFullFolder_ForeignSurvives(t *testing.T) {
	f := newTombFixture(t)
	moved := filepath.Join(f.root, "moved-2")
	var p string
	setAllSeams(t, r1Seams{afterFinal: func(tomb string) {
		p = filepath.Join(f.root, tomb)
		os.Rename(p, moved)
		writeF(t, filepath.Join(p, "keep.txt"), "k")
	}})
	_, err := f.purge()
	mustExist(t, filepath.Join(p, "keep.txt"), "the foreign folder at the tombstone name")
	if err == nil {
		// verified folder at moved-2 is removed, the foreign one is not touched; success
		// is allowed only because the verified folder is gone
		mustNotExist(t, moved, "the verified folder")
	}
}

// ---------------------------------------------------------------- legacy path

func legacyFixture(t *testing.T) (f tombFixture, dir string) {
	f = newTombFixture(t)
	dir = filepath.Join(f.base, "legacy", "group-x")
	plantTombData(dir)
	return f, dir
}

func TestLegacy_NormalPathDeletes(t *testing.T) {
	f, dir := legacyFixture(t)
	if err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, dir, "legacy folder")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "sibling group")
	es, _ := os.ReadDir(filepath.Dir(dir))
	for _, e := range es {
		if strings.HasPrefix(e.Name(), tombstonePrefix) {
			t.Errorf("tombstone left: %s", e.Name())
		}
	}
}

func TestLegacy_MissingIsNotAnError(t *testing.T) {
	f, _ := legacyFixture(t)
	if err := purgeThrowawayProfileFolder(filepath.Join(f.base, "legacy", "nope"), "", testOwner, "legacy"); err != nil {
		t.Fatal(err)
	}
}

// The deterministic swap: after the last check, the checked folder is moved away and a
// foreign folder with data is put at its name. Nothing is deleted; the call refuses; the
// foreign folder is back at its name.
func TestLegacy_FolderSwappedAfterCheck_NeverDeleted(t *testing.T) {
	f, dir := legacyFixture(t)
	foreign := filepath.Join(f.base, "legacy", "group-durable")
	writeF(t, filepath.Join(foreign, "Default", "Login Data"), "secret")
	aside := filepath.Join(f.base, "aside-legacy")
	setSeams(t, func() {
		if err := os.Rename(dir, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(foreign, dir); err != nil {
			t.Fatal(err)
		}
	}, nil)
	err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy")
	if err == nil {
		t.Fatal("a swapped folder was accepted")
	}
	mustExist(t, filepath.Join(dir, "Default", "Login Data"), "the swapped-in folder, back at its name")
	mustExist(t, filepath.Join(aside, "Default", "Cookies"), "the folder that was checked")
}

// Swapped after the tombstone rename (a second folder takes the tombstone name).
func TestLegacy_TombstoneSwapped_ForeignSurvives(t *testing.T) {
	f, dir := legacyFixture(t)
	foreign := filepath.Join(f.base, "foreign-legacy")
	writeF(t, filepath.Join(foreign, "Default", "Login Data"), "secret")
	aside := filepath.Join(f.base, "aside-legacy")
	var p string
	setSeams(t, nil, func(tomb string) {
		p = filepath.Join(filepath.Dir(dir), tomb)
		os.Rename(p, aside)
		os.Rename(foreign, p)
	})
	if err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy"); err == nil {
		t.Fatal("accepted")
	}
	mustExist(t, filepath.Join(dir, "Default", "Login Data"), "foreign folder (put back at the old name)")
	mustExist(t, filepath.Join(aside, "Default", "Cookies"), "checked folder")
}

// A link at the tombstone name, to a foreign folder: refused, nothing followed.
func TestLegacy_LinkAtTombstoneName_Refused(t *testing.T) {
	f, dir := legacyFixture(t)
	aside := filepath.Join(f.base, "aside-legacy")
	setSeams(t, nil, func(tomb string) {
		p := filepath.Join(filepath.Dir(dir), tomb)
		os.Rename(p, aside)
		os.Symlink(f.other, p)
	})
	if err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy"); err == nil {
		t.Fatal("accepted")
	}
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "folder behind the link")
	mustExist(t, filepath.Join(aside, "Default", "Cookies"), "checked folder")
}

// The profile name is itself a link to a foreign folder: the link may go (as
// os.RemoveAll did), never the target.
func TestLegacy_LinkAtTheName_TargetSurvives(t *testing.T) {
	f, _ := legacyFixture(t)
	ln := filepath.Join(f.base, "legacy", "group-link")
	if err := os.Symlink(f.other, ln); err != nil {
		t.Fatal(err)
	}
	_ = purgeThrowawayProfileFolder(ln, "", testOwner, "legacy")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "folder behind the link")
}

// A link inside the profile is removed as a link; its target is never entered.
func TestLegacy_LinkInsideNeverFollowed(t *testing.T) {
	f, dir := legacyFixture(t)
	if err := os.Symlink(f.other, filepath.Join(dir, "Default", "ln")); err != nil {
		t.Fatal(err)
	}
	if err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, dir, "legacy folder")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "folder behind the link")
}

// A marker that appears in the legacy folder after the path check is refused.
func TestLegacy_MarkerAppearsAfterCheck_Refused(t *testing.T) {
	_, dir := legacyFixture(t)
	setSeams(t, func() { writeF(t, filepath.Join(dir, "Default", ProfileMarkerName), "{}") }, nil)
	if err := purgeThrowawayProfileFolder(dir, "", testOwner, "legacy"); err == nil {
		t.Fatal("a folder holding an ownership marker was deleted")
	}
	mustExist(t, filepath.Join(dir, "Default", "Cookies"), "the data")
}

// The reaper's legacy branch goes through the same step.
func TestLegacy_ReaperBranchUsesIdentityDelete(t *testing.T) {
	_, dir := legacyFixture(t)
	called := false
	setSeams(t, func() { called = true }, nil)
	if err := removeLegacyProfile(dir, nil); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Error("identity step not used")
	}
	mustNotExist(t, dir, "folder")
}

// ---------------------------------------------------------------- files (safedel)

func TestRemoveCreatedFile_SwappedAfterCheck_Survives(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	writeF(t, filepath.Join(d, "m"), "mine")
	want, _ := r.Lstat("m")
	var once sync.Once
	FileRemoveAfterRename = func(tomb string) {
		once.Do(func() {
			os.Rename(filepath.Join(d, tomb), filepath.Join(d, "mine-moved"))
			writeF(t, filepath.Join(d, tomb), "USER DATA")
		})
	}
	t.Cleanup(func() { FileRemoveAfterRename = nil })
	if err := removeCreatedFile(r, "m", want); err == nil {
		t.Fatal("accepted")
	}
	b, err := os.ReadFile(filepath.Join(d, "m"))
	if err != nil || string(b) != "USER DATA" {
		t.Fatalf("what was swapped in is gone or changed: %v %q", err, b)
	}
	mustExist(t, filepath.Join(d, "mine-moved"), "the created file")
}

func TestRemoveCreatedFile_NameAlreadyOtherFile_NothingMoved(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	writeF(t, filepath.Join(d, "m"), "mine")
	want, _ := r.Lstat("m")
	os.Rename(filepath.Join(d, "m"), filepath.Join(d, "gone"))
	writeF(t, filepath.Join(d, "m"), "USER DATA")
	if err := removeCreatedFile(r, "m", want); err == nil {
		t.Fatal("accepted")
	}
	mustExist(t, filepath.Join(d, "m"), "the foreign file")
	es, _ := os.ReadDir(d)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), fileTombPrefix) {
			t.Errorf("tombstone made for a file that was not the checked one: %s", e.Name())
		}
	}
}

func TestRemoveCreatedFile_NormalPath_AndNested(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	writeF(t, filepath.Join(d, "sub", "m"), "mine")
	want, _ := r.Lstat("sub/m")
	if err := removeCreatedFile(r, "sub/m", want); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, filepath.Join(d, "sub", "m"), "the file")
}

func TestRemoveCreatedFile_LinkAtNameNeverFollowed(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	foreign := filepath.Join(d, "foreign")
	writeF(t, foreign, "keep")
	writeF(t, filepath.Join(d, "m"), "mine")
	want, _ := r.Lstat("m")
	os.Rename(filepath.Join(d, "m"), filepath.Join(d, "gone"))
	os.Symlink(foreign, filepath.Join(d, "m"))
	if err := removeCreatedFile(r, "m", want); err == nil {
		t.Fatal("accepted")
	}
	mustExist(t, foreign, "link target")
}

// A directory is never removed by the file helper.
func TestSafedel_DirectoryRefused(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	os.Mkdir(filepath.Join(d, "sub"), 0o700)
	want, _ := r.Lstat("sub")
	if err := RemoveFileIfSame(r, "sub", want); err == nil {
		t.Fatal("a directory was removed")
	}
	mustExist(t, filepath.Join(d, "sub"), "directory")
}

// ---------------------------------------------------------------- unapply marker

func TestUnapply_MarkerSwappedAfterTheLastCheck_Survives(t *testing.T) {
	e := uaApply(t)
	victim := filepath.Join(e.root, "hat-keep")
	var once sync.Once
	FileRemoveAfterRename = func(tomb string) {
		once.Do(func() {
			tp := filepath.Join(victim, tomb)
			if _, err := os.Lstat(tp); err != nil {
				return // another hat's marker; not the one aimed at
			}
			os.Rename(tp, filepath.Join(e.base, "marker-moved"))
			writeF(t, tp, "USER DATA")
		})
	}
	t.Cleanup(func() { FileRemoveAfterRename = nil })
	res := e.unapply(false)
	b, err := os.ReadFile(filepath.Join(victim, ProfileMarkerName))
	if err != nil || string(b) != "USER DATA" {
		t.Fatalf("the file swapped in at the marker name was deleted or changed: %v %q (%+v)", err, b, res.Left)
	}
	if !res.Failed() {
		t.Errorf("must be refused: %+v", res)
	}
}
