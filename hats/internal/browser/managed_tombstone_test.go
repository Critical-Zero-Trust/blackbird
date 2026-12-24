package browser

// removeOwnedProfile deletes the folder it checked, not the name.

import (
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type tombFixture struct {
	base, root, g, other, aside string
}

// newTombFixture: a marked root with a marked throwaway profile hat-g holding data,
// and a foreign "legacy durable" folder outside the root holding data.
func newTombFixture(t *testing.T) tombFixture {
	t.Helper()
	tempHome(t)
	base := resolvedTemp(t)
	f := tombFixture{base: base, root: filepath.Join(base, "profiles"),
		other: filepath.Join(base, "legacy", "group-work"), aside: filepath.Join(base, "aside")}
	f.g = filepath.Join(f.root, "hat-g")
	markRoot(t, f.root)
	markProfile(t, f.root, "g", "throwaway")
	plantTombData(f.g)
	plantTombData(f.other)
	return f
}

func plantTombData(dir string) {
	d := filepath.Join(dir, "Default")
	os.MkdirAll(d, 0o700)
	os.WriteFile(filepath.Join(d, "Cookies"), []byte("c"), 0o600)
}

func (f tombFixture) purge() (bool, error) { return purgeManaged(f.g, f.root, "g", testOwner) }

func (f tombFixture) tombstones(t *testing.T) []string {
	t.Helper()
	es, err := os.ReadDir(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), tombstonePrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

func setSeams(t *testing.T, check func(), after func(string)) {
	t.Helper()
	removeSeamAfterCheck, removeSeamAfterRename = check, after
	t.Cleanup(func() { removeSeamAfterCheck, removeSeamAfterRename = nil, nil })
}

func TestRemoveOwned_DeletesVerifiedFolderLeavesNoTombstone(t *testing.T) {
	f := newTombFixture(t)
	removed, err := f.purge()
	if err != nil || !removed {
		t.Fatalf("purge: removed=%v err=%v", removed, err)
	}
	mustNotExist(t, f.g, "the purged folder")
	mustExist(t, filepath.Join(f.root, RootMarkerName), "root marker")
	if ts := f.tombstones(t); len(ts) != 0 {
		t.Errorf("tombstone left: %v", ts)
	}
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "unrelated folder")
}

// The deterministic case: the exchange happens after the last check.
func TestRemoveOwned_ExchangeAfterCheck_ForeignFolderSurvives(t *testing.T) {
	f := newTombFixture(t)
	setSeams(t, func() {
		if err := os.Rename(f.g, f.aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(f.other, f.g); err != nil {
			t.Fatal(err)
		}
	}, nil)
	removed, err := f.purge()
	if err == nil || removed {
		t.Fatalf("purge of an exchanged folder: removed=%v err=%v; want a refusal", removed, err)
	}
	// The foreign folder is back at the name it was moved into, with its data.
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "foreign folder's data")
	// The group's own verified folder is untouched where it was put.
	mustExist(t, filepath.Join(f.aside, ProfileMarkerName), "group's own folder")
	mustExist(t, filepath.Join(f.aside, "Default", "Cookies"), "group's own data")
	if ts := f.tombstones(t); len(ts) != 0 {
		t.Errorf("tombstone left although the name was free: %v", ts)
	}
}

// The exchange target has the group's own marker (a lookalike): identity still refuses.
func TestRemoveOwned_ExchangeWithMarkedLookalike_Refused(t *testing.T) {
	f := newTombFixture(t)
	markProfile(t, filepath.Dir(f.other), "work", "throwaway")
	look := filepath.Join(filepath.Dir(f.other), "hat-work")
	os.WriteFile(filepath.Join(look, "keep.txt"), []byte("k"), 0o600)
	// give it the marker of hat g so only identity can tell it apart
	data, err := os.ReadFile(filepath.Join(f.g, ProfileMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(look, ProfileMarkerName), data, 0o600)
	setSeams(t, func() {
		os.Rename(f.g, f.aside)
		os.Rename(look, f.g)
	}, nil)
	if _, err := f.purge(); err == nil {
		t.Fatal("a marked lookalike put into the name was accepted")
	}
	mustExist(t, filepath.Join(f.g, "keep.txt"), "lookalike's data")
	mustExist(t, filepath.Join(f.aside, "Default", "Cookies"), "group's own data")
}

// The name is taken again between the rename and the put-back: nothing is overwritten,
// the folder stays under the tombstone name, the call fails. An empty directory is the
// one thing rename(2) would silently replace, so it is tested apart from a full one.
func TestRemoveOwned_OldNameTaken_LeavesTombstoneAndReports(t *testing.T) {
	for _, withFile := range []bool{false, true} {
		f := newTombFixture(t)
		setSeams(t, func() {
			os.Rename(f.g, f.aside)
			os.Rename(f.other, f.g)
		}, func(tomb string) {
			// after the rename the old name is free; a third party creates it again
			if err := os.Mkdir(f.g, 0o700); err != nil {
				t.Fatal(err)
			}
			if withFile {
				os.WriteFile(filepath.Join(f.g, "new.txt"), []byte("n"), 0o600)
			}
		})
		_, err := f.purge()
		if err == nil {
			t.Fatalf("withFile=%v: want a refusal", withFile)
		}
		ts := f.tombstones(t)
		if len(ts) != 1 || !strings.Contains(err.Error(), ts[0]) {
			t.Fatalf("withFile=%v: tombstones %v; error %q must name the one left", withFile, ts, err)
		}
		if es, _ := os.ReadDir(f.g); (len(es) == 1) != withFile {
			t.Errorf("withFile=%v: what appeared at the old name was changed: %v", withFile, es)
		}
		mustExist(t, filepath.Join(f.root, ts[0], "Default", "Cookies"), "foreign data kept in the tombstone")
		mustExist(t, filepath.Join(f.aside, "Default", "Cookies"), "group's own data")
	}
}

// The tombstone's own name is swapped after the rename (needs the random name): the
// removal does not go through the swapped-in folder.
func TestRemoveOwned_TombstoneSwapped_ForeignSurvives(t *testing.T) {
	f := newTombFixture(t)
	setSeams(t, nil, func(tomb string) {
		tp := filepath.Join(f.root, tomb)
		os.Rename(tp, f.aside)
		os.Rename(f.other, tp)
	})
	if _, err := f.purge(); err == nil {
		t.Fatal("want a refusal")
	}
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "foreign folder's data (put back at the old name)")
	mustExist(t, filepath.Join(f.aside, "Default", "Cookies"), "group's own data")
}

// The folder keeps its identity but loses its marker after the checks: the tombstone is
// verified again by marker and refused.
func TestRemoveOwned_MarkerGoneAfterCheck_Refused(t *testing.T) {
	f := newTombFixture(t)
	setSeams(t, func() { os.Remove(filepath.Join(f.g, ProfileMarkerName)) }, nil)
	if _, err := f.purge(); err == nil {
		t.Fatal("a folder that lost its marker was deleted")
	}
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "the folder's data")
}

func TestRemoveOwned_NestedMarkerAfterCheck_Refused(t *testing.T) {
	f := newTombFixture(t)
	setSeams(t, func() {
		os.WriteFile(filepath.Join(f.g, "Default", RootMarkerName), []byte("{}"), 0o600)
	}, nil)
	if _, err := f.purge(); err == nil {
		t.Fatal("a folder with a nested root marker was deleted")
	}
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "the folder's data")
}

// A tombstone left by a killed run is not a group: a purge aimed at it is refused. One
// that still carries this installation's throwaway marker is finished by the sweep that
// follows a successful purge (by-identity deletion; see delete_identity_test.go for what the
// sweep leaves alone).
func TestRemoveOwned_LeftoverTombstone_SweptAfterPurge_NotAGroup(t *testing.T) {
	f := newTombFixture(t)
	left := filepath.Join(f.root, tombstonePrefix+"00112233445566778899aabbccddeeff")
	plantTombData(left)
	os.WriteFile(filepath.Join(left, ProfileMarkerName), mustRead(t, filepath.Join(f.g, ProfileMarkerName)), 0o600)
	// a purge aimed at the tombstone's name is refused (not a group's folder) and does not sweep
	if err := purgeThrowawayProfileFolder(left, f.root, testOwner, ""); err == nil {
		t.Error("a purge aimed at a tombstone was accepted")
	}
	mustExist(t, filepath.Join(left, "Default", "Cookies"), "leftover tombstone (refused purge does not sweep)")
	if removed, err := f.purge(); err != nil || !removed {
		t.Fatalf("purge: %v %v", removed, err)
	}
	mustNotExist(t, left, "leftover tombstone with this installation's throwaway marker")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "unrelated folder")
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A tombstone name is never a group's folder name.
func TestTombstonePrefix_NotAGroupName(t *testing.T) {
	if strings.HasPrefix(tombstonePrefix, ProfileDirPrefix) {
		t.Fatalf("tombstone prefix %q starts with the group prefix %q", tombstonePrefix, ProfileDirPrefix)
	}
	if ManagedProfileDirName("x") == tombstonePrefix+"x" {
		t.Fatal("collision")
	}
}

// Root empty: the legacy path. It no longer deletes by name: it uses the
// same tombstone step as the managed path, so the seam runs, the folder is removed and
// an unrelated folder is untouched.
func TestRemoveOwned_EmptyRootUsesLegacyIdentityDelete(t *testing.T) {
	f := newTombFixture(t)
	called := false
	setSeams(t, func() { called = true }, nil)
	legacy := filepath.Join(f.base, "legacy", "hat-zz")
	plantTombData(legacy)
	if err := purgeThrowawayProfileFolder(legacy, "", testOwner, "legacy"); err != nil {
		t.Fatalf("legacy purge: %v", err)
	}
	if !called {
		t.Error("the legacy delete did not go through the identity step")
	}
	mustNotExist(t, legacy, "the legacy folder")
	mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "unrelated folder")
}

func tombEnv(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return d
}

// Race, no seam: a rename exchange of the group's folder with a foreign folder runs
// while the purge runs. Every iteration has its own folders and its own unique tag file
// in the foreign folder, and nothing is ever deleted between iterations. A foreign
// deletion is counted only when the tag exists nowhere under the iteration's folder
// afterwards; a foreign folder that was only moved (by the purge's put-back, or by
// the toggler failing to undo its own exchange) is not a deletion. The old by-name
// delete shows hits.
func TestRemoveOwned_ExchangeRace_NoForeignDeletion(t *testing.T) {
	iters := tombEnv("TOMBSTONE_ITERS", 300)
	tempHome(t)
	parent := resolvedTemp(t)
	var mu sync.Mutex
	var cur *tombFixture
	stop, done := make(chan struct{}), make(chan struct{})
	toggle := os.Getenv("TOMBSTONE_NOTOGGLE") == ""
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if toggle {
				mu.Lock()
				if f := cur; f != nil {
					if os.Rename(f.g, f.aside) == nil {
						if os.Rename(f.other, f.g) != nil {
							os.Rename(f.aside, f.g)
						}
					}
					for i, n := 0, rand.Intn(20000); i < n; i++ {
					}
					if _, err := os.Lstat(f.aside); err == nil {
						os.Rename(f.g, f.other)
						os.Rename(f.aside, f.g)
					}
				}
				mu.Unlock()
			}
			runtime.Gosched()
			for i, n := 0, rand.Intn(200000); i < n; i++ {
			}
		}
	}()
	hits, moved, purged, refused := 0, 0, 0, 0
	for i := 0; i < iters; i++ {
		base := filepath.Join(parent, "it"+strconv.Itoa(i))
		f := tombFixture{base: base, root: filepath.Join(base, "profiles"),
			other: filepath.Join(base, "legacy", "group-work"), aside: filepath.Join(base, "aside")}
		f.g = filepath.Join(f.root, "hat-g")
		tag := "tag-" + strconv.Itoa(i)
		mu.Lock()
		markRoot(t, f.root)
		markProfile(t, f.root, "g", "throwaway")
		plantTombData(f.g)
		plantTombData(f.other)
		if err := os.WriteFile(filepath.Join(f.other, "Default", tag), []byte("t"), 0o600); err != nil {
			t.Fatal(err)
		}
		cur = &f
		mu.Unlock()
		if ok, err := f.purge(); ok {
			purged++
		} else if err != nil {
			refused++
		}
		mu.Lock()
		cur = nil
		if !fileExists(filepath.Join(f.other, "Default", tag)) {
			if findTag(f.base, tag) {
				moved++
			} else {
				hits++
				t.Errorf("iteration %d: the foreign folder's tag file is gone from %s", i, f.base)
			}
		}
		mu.Unlock()
	}
	close(stop)
	<-done
	t.Logf("TOMBSTONERACE|toggle=%v|iters=%d|purged=%d|refused=%d|moved-not-deleted=%d|foreign-deletions=%d", toggle, iters, purged, refused, moved, hits)
}

// findTag reports whether a file of that name exists anywhere under base.
func findTag(base, tag string) bool {
	found := false
	filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == tag {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func mustNotExist(t *testing.T, p, what string) {
	t.Helper()
	if _, err := os.Lstat(p); err == nil {
		t.Errorf("%s still exists: %s", what, p)
	}
}
