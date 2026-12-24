package browser

// Deleting by identity: the last step of removeOwnedProfile (the emptied
// tombstone), and one test for each guard decision of the tombstone path.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type r1Seams struct {
	afterCheck  func()
	afterRename func(string)
	afterOpen   func(string)
	beforeEmpty func(string)
	beforeFinal func(string)
	afterFinal  func(string)
	rand        func([]byte) (int, error)
}

func setAllSeams(t *testing.T, s r1Seams) {
	t.Helper()
	removeSeamAfterCheck, removeSeamAfterRename, removeSeamAfterOpen = s.afterCheck, s.afterRename, s.afterOpen
	removeSeamBeforeEmpty, removeSeamBeforeFinal, removeSeamAfterFinal = s.beforeEmpty, s.beforeFinal, s.afterFinal
	removeTombRand = s.rand
	t.Cleanup(func() {
		removeSeamAfterCheck, removeSeamAfterRename, removeSeamAfterOpen = nil, nil, nil
		removeSeamBeforeEmpty, removeSeamBeforeFinal, removeSeamAfterFinal = nil, nil, nil
		removeTombRand = nil
	})
}

func r1Runs(def int) int { return tombEnv("TOMBSTONE_RUNS", def) }

// foreign things put at the tombstone's name once it is emptied. Each is made at path p.
var r1Foreigns = []struct {
	name string
	make func(t *testing.T, f tombFixture, p string)
	// keep: path (after the purge) that must still exist
	keep func(f tombFixture, p string) string
}{
	{"regular-file", func(t *testing.T, f tombFixture, p string) {
		if err := os.WriteFile(p, []byte("user data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}, func(f tombFixture, p string) string { return p }},
	{"empty-folder", func(t *testing.T, f tombFixture, p string) {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}, nil},
	{"link-to-foreign-folder", func(t *testing.T, f tombFixture, p string) {
		if err := os.Symlink(f.other, p); err != nil {
			t.Fatal(err)
		}
	}, func(f tombFixture, p string) string { return filepath.Join(f.other, "Default", "Cookies") }},
	{"non-empty-folder", func(t *testing.T, f tombFixture, p string) {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "keep.txt"), []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
	}, func(f tombFixture, p string) string { return filepath.Join(p, "keep.txt") }},
}

// After the contents are removed and before the final comparison, the emptied
// tombstone is moved aside and something foreign is put at its name: nothing at that
// name is removed (not a file, a folder, a link or a full folder), the purge fails.
func TestRemoveOwned_FinalStep_ForeignAtTombstoneNameSurvives(t *testing.T) {
	for _, c := range r1Foreigns {
		c := c
		for _, where := range []string{"beforeFinal", "afterFinal"} {
			where := where
			t.Run(c.name+"/"+where, func(t *testing.T) {
				for i := 0; i < r1Runs(5); i++ {
					f := newTombFixture(t)
					var p string
					swap := func(tomb string) {
						p = filepath.Join(f.root, tomb)
						if err := os.Rename(p, f.aside); err != nil {
							t.Fatal(err)
						}
						c.make(t, f, p)
					}
					s := r1Seams{}
					if where == "beforeFinal" {
						s.beforeFinal = swap
					} else {
						s.afterFinal = swap
					}
					setAllSeams(t, s)
					removed, err := f.purge()
					if c.name == "empty-folder" && where == "afterFinal" {
						// The window that remains (see removeOwnedProfile): an empty folder
						// put there after the comparison is the one thing removed.
						continue
					}
					if err == nil || removed {
						t.Fatalf("run %d: removed=%v err=%v; want a failure and no removal", i, removed, err)
					}
					if c.keep != nil {
						mustExist(t, c.keep(f, p), "what was put at the tombstone name")
					} else {
						mustExist(t, p, "the empty folder put at the tombstone name")
					}
					mustExist(t, filepath.Join(f.other, "Default", "Cookies"), "unrelated folder")
				}
			})
		}
	}
}

// No seam: a process that lists the root and puts a regular file at the tombstone name
// as soon as it sees it never loses that file (a file cannot be removed by the final
// step), whatever the size of the profile.
func TestRemoveOwned_FinalStep_PollingFileSwapNeverDeleted(t *testing.T) {
	for _, n := range []int{10, 300} {
		lost := 0
		for i := 0; i < r1Runs(20); i++ {
			lost += r1PollRace(t, n, "file")
		}
		if lost != 0 {
			t.Errorf("%d files: %d foreign files deleted", n, lost)
		}
	}
}

// r1PollRace runs one purge of a profile of n files while a goroutine polls the root
// listing; on seeing a tombstone it moves it aside and puts a foreign entry (kind
// "file" or "emptydir") at its name. It returns 1 if that entry is gone afterwards.
func r1PollRace(t *testing.T, n int, kind string) int {
	f := newTombFixture(t)
	for j := 0; j < n; j++ {
		os.WriteFile(filepath.Join(f.g, "Default", fmt.Sprintf("f%05d", j)), []byte("x"), 0o600)
	}
	var stop atomic.Bool
	var swapped atomic.Value
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			es, _ := os.ReadDir(f.root)
			for _, e := range es {
				if strings.HasPrefix(e.Name(), tombstonePrefix) {
					tp := filepath.Join(f.root, e.Name())
					if os.Rename(tp, f.aside) != nil {
						continue
					}
					if kind == "file" {
						os.WriteFile(tp, []byte("user data"), 0o600)
					} else {
						os.Mkdir(tp, 0o700)
					}
					swapped.Store(tp)
					return
				}
			}
		}
	}()
	f.purge()
	stop.Store(true)
	<-done
	tp, _ := swapped.Load().(string)
	if tp == "" {
		return 0
	}
	if fileExists(tp) {
		return 0
	}
	// the purge's put-back may have moved it to the group's name
	if fi, err := os.Lstat(f.g); err == nil && !fi.IsDir() == (kind == "file") {
		return 0
	}
	return 1
}

// The tombstone's name is swapped for a foreign folder after every check and before
// the contents are removed: the contents are removed through the handle of the checked
// folder, so the foreign folder's contents survive and the purge fails. (Kills: deleting
// the tombstone by name.)
func TestRemoveOwned_TombstoneSwappedBeforeEmpty_ForeignSurvives(t *testing.T) {
	for i := 0; i < r1Runs(5); i++ {
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{beforeEmpty: func(tomb string) {
			tp := filepath.Join(f.root, tomb)
			if err := os.Rename(tp, f.aside); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(f.other, tp); err != nil {
				t.Fatal(err)
			}
		}})
		removed, err := f.purge()
		if err == nil || removed {
			t.Fatalf("run %d: removed=%v err=%v; want a failure", i, removed, err)
		}
		ts := f.tombstones(t)
		if len(ts) != 1 {
			t.Fatalf("run %d: tombstones %v", i, ts)
		}
		mustExist(t, filepath.Join(f.root, ts[0], "Default", "Cookies"), "foreign folder's data")
	}
}

// A-B-A: a marked lookalike is at the tombstone name when it is opened, and the
// group's own folder is back at the name before the name is compared. The handle is on
// the lookalike, so the handle comparison alone refuses it. (Kills: dropping the
// comparison of the open handle.)
func TestRemoveOwned_OpenedFolderIsNotTheChecked_ABA_Refused(t *testing.T) {
	f := newTombFixture(t)
	aside2 := filepath.Join(f.base, "aside2")
	markProfile(t, filepath.Dir(f.other), "work", "throwaway")
	look := filepath.Join(filepath.Dir(f.other), "hat-work")
	os.WriteFile(filepath.Join(look, "keep.txt"), []byte("k"), 0o600)
	os.WriteFile(filepath.Join(look, ProfileMarkerName), mustRead(t, filepath.Join(f.g, ProfileMarkerName)), 0o600)
	setAllSeams(t, r1Seams{
		afterRename: func(tomb string) { // B in: the lookalike is at the tombstone name
			tp := filepath.Join(f.root, tomb)
			os.Rename(tp, f.aside)
			os.Rename(look, tp)
		},
		afterOpen: func(tomb string) { // A back: the own folder is at the name again
			tp := filepath.Join(f.root, tomb)
			os.Rename(tp, aside2)
			os.Rename(f.aside, tp)
		},
	})
	removed, err := f.purge()
	if err == nil || removed {
		t.Fatalf("removed=%v err=%v; want a refusal", removed, err)
	}
	mustExist(t, filepath.Join(aside2, "keep.txt"), "lookalike's data")
	mustExist(t, filepath.Join(aside2, ProfileMarkerName), "lookalike's marker")
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "group's own data (put back)")
}

// The handle is on the checked folder but its name now refers to another folder: the
// name comparison refuses, and nothing of the checked folder is deleted. (Kills:
// dropping the comparison of the name.)
func TestRemoveOwned_NameIsNotTheChecked_Refused_OwnDataKept(t *testing.T) {
	f := newTombFixture(t)
	setAllSeams(t, r1Seams{afterOpen: func(tomb string) {
		tp := filepath.Join(f.root, tomb)
		os.Rename(tp, f.aside) // the opened folder moves away, with its data
		os.Rename(f.other, tp) // a foreign folder takes the name
	}})
	removed, err := f.purge()
	if err == nil || removed {
		t.Fatalf("removed=%v err=%v; want a refusal", removed, err)
	}
	mustExist(t, filepath.Join(f.aside, "Default", "Cookies"), "the opened folder's data")
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "foreign folder's data (put back at the old name)")
}

// A tombstone name that already exists is refused before anything is renamed, with
// that reason (the rename itself would also fail, with another message). (Kills:
// dropping the pre-rename check.)
func TestRemoveOwned_TombstoneNameAlreadyExists_Refused(t *testing.T) {
	f := newTombFixture(t)
	fixed := make([]byte, 16)
	for i := range fixed {
		fixed[i] = byte(i + 1)
	}
	left := filepath.Join(f.root, tombstonePrefix+fmt.Sprintf("%x", fixed))
	plantTombData(left)
	setAllSeams(t, r1Seams{rand: func(b []byte) (int, error) { return copy(b, fixed), nil }})
	removed, err := f.purge()
	if err == nil || removed || !strings.Contains(err.Error(), "tombstone name already exists") {
		t.Fatalf("removed=%v err=%v; want the refusal 'tombstone name already exists'", removed, err)
	}
	mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "the group's data")
	mustExist(t, filepath.Join(left, "Default", "Cookies"), "the existing tombstone")
}

// The tombstone name is random: 128 bits in hex after the prefix, different for every
// purge. (Kills: a fixed name.)
func TestRemoveOwned_TombstoneNameIsRandom(t *testing.T) {
	f := newTombFixture(t)
	re := regexp.MustCompile("^" + regexp.QuoteMeta(tombstonePrefix) + "[0-9a-f]{32}$")
	seen := map[string]bool{}
	setAllSeams(t, r1Seams{afterRename: func(tomb string) {
		if !re.MatchString(tomb) {
			t.Errorf("tombstone name %q is not %s", tomb, re)
		}
		if seen[tomb] {
			t.Errorf("tombstone name %q was used twice", tomb)
		}
		seen[tomb] = true
	}})
	for i := 0; i < 5; i++ {
		if i > 0 {
			markProfile(t, f.root, "g", "throwaway")
			plantTombData(f.g)
		}
		if removed, err := f.purge(); err != nil || !removed {
			t.Fatalf("purge %d: %v %v", i, removed, err)
		}
	}
	if len(seen) != 5 {
		t.Errorf("%d different names in 5 purges", len(seen))
	}
}

// Measurement (not run by default: TOMBSTONE_MEASURE=1). The seam-free polling race with an
// empty folder as the foreign entry, and the time from the final comparison to the end
// of the removal (an upper bound of the window that remains).
func TestRemoveOwned_FinalStep_Measure(t *testing.T) {
	if os.Getenv("TOMBSTONE_MEASURE") == "" {
		t.Skip("measurement only")
	}
	for _, n := range []int{10, 2000} {
		runs := 300
		if n > 10 {
			runs = 100
		}
		lostE, lostF := 0, 0
		for i := 0; i < runs; i++ {
			lostE += r1PollRace(t, n, "emptydir")
			lostF += r1PollRace(t, n, "file")
		}
		t.Logf("MEASURED-POLL|files=%d|runs=%d|empty-folder-deleted=%d|file-deleted=%d", n, runs, lostE, lostF)
	}
	var durs []time.Duration
	for i := 0; i < 2000; i++ {
		f := newTombFixture(t)
		var t0 time.Time
		setAllSeams(t, r1Seams{afterFinal: func(string) { t0 = time.Now() }})
		if ok, err := f.purge(); !ok || err != nil {
			t.Fatal(ok, err)
		}
		durs = append(durs, time.Since(t0))
	}
	var max, sum time.Duration
	for _, d := range durs {
		sum += d
		if d > max {
			max = d
		}
	}
	t.Logf("MEASURED-WINDOW|n=%d|mean=%v|max=%v", len(durs), sum/time.Duration(len(durs)), max)
}
