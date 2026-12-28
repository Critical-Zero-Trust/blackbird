package browser

// Unapply: folders are removed by a directory-only operation, a folder that
// received data gets its marker back, a profile with data is kept without being
// walked, and the messages say how to finish an interrupted run. Every test runs in a
// temporary tree under a temporary HOME (uaApply -> tempHome).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func withSeam(t *testing.T, f func(string)) {
	t.Helper()
	old := unapplyAfterCheck
	unapplyAfterCheck = f
	t.Cleanup(func() { unapplyAfterCheck = old })
}

func removedHas(r UnapplyResult, p string) bool {
	for _, x := range r.Removed {
		if x == p {
			return true
		}
	}
	return false
}

// A file, or a link, swapped in at the hat folder's name between the last check and
// the removing call survives: the call can remove an empty directory and nothing else.
func TestUnapply_FileOrLinkSwappedAtTheHatFolderNameSurvives(t *testing.T) {
	for _, kind := range []string{"file", "link to a folder with data", "link to a file", "dangling link"} {
		t.Run(kind, func(t *testing.T) {
			e := uaApply(t)
			victim := filepath.Join(e.root, "hat-keep")
			elsewhere := filepath.Join(e.base, "elsewhere")
			os.MkdirAll(elsewhere, 0o700)
			os.WriteFile(filepath.Join(elsewhere, "data"), []byte("d"), 0o600)
			withSeam(t, func(p string) {
				if p != victim {
					return
				}
				if err := os.Rename(victim, victim+"-moved"); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "file":
					err = os.WriteFile(victim, []byte("USER DATA"), 0o600)
				case "link to a folder with data":
					err = os.Symlink(elsewhere, victim)
				case "link to a file":
					err = os.Symlink(filepath.Join(elsewhere, "data"), victim)
				default:
					err = os.Symlink(filepath.Join(e.base, "nowhere"), victim)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			res := e.unapply(false)
			fi, err := os.Lstat(victim)
			if err != nil {
				t.Fatalf("what was swapped in at %s was deleted: %v", victim, err)
			}
			if kind == "file" {
				if b, _ := os.ReadFile(victim); string(b) != "USER DATA" {
					t.Errorf("file content: %q", b)
				}
			} else if fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link replaced: %v", fi.Mode())
			}
			if b, _ := os.ReadFile(filepath.Join(elsewhere, "data")); string(b) != "d" {
				t.Errorf("link target data changed")
			}
			if removedHas(res, victim) {
				t.Errorf("the output says %s was removed: %+v", victim, res.Removed)
			}
			if !res.Failed() || !uaLeftHas(res, victim, "kept as found") {
				t.Errorf("must be REFUSED and say it was kept as found: %+v", res.Left)
			}
		})
	}
}

// The same for the profiles root, whose name is in the PARENT folder (outside the root).
func TestUnapply_FileOrLinkSwappedAtTheRootNameSurvives(t *testing.T) {
	for _, kind := range []string{"file", "link to a folder with data", "link to a file"} {
		t.Run(kind, func(t *testing.T) {
			e := uaApply(t)
			elsewhere := filepath.Join(e.base, "elsewhere")
			os.MkdirAll(elsewhere, 0o700)
			os.WriteFile(filepath.Join(elsewhere, "data"), []byte("d"), 0o600)
			withSeam(t, func(p string) {
				if p != e.root {
					return
				}
				if err := os.Rename(e.root, e.root+"-moved"); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "file":
					err = os.WriteFile(e.root, []byte("USER DATA"), 0o600)
				case "link to a folder with data":
					err = os.Symlink(elsewhere, e.root)
				default:
					err = os.Symlink(filepath.Join(elsewhere, "data"), e.root)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			res := e.unapply(false)
			fi, err := os.Lstat(e.root)
			if err != nil {
				t.Fatalf("what was swapped in at the root's name was deleted: %v", err)
			}
			if kind == "file" {
				if b, _ := os.ReadFile(e.root); string(b) != "USER DATA" {
					t.Errorf("file content: %q", b)
				}
			} else if fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link replaced: %v", fi.Mode())
			}
			if b, _ := os.ReadFile(filepath.Join(elsewhere, "data")); string(b) != "d" {
				t.Errorf("link target data changed")
			}
			if removedHas(res, e.root) {
				t.Errorf("the output says the root was removed: %+v", res.Removed)
			}
			if !res.Failed() {
				t.Errorf("must be REFUSED: %+v", res.Left)
			}
		})
	}
}

// Data that arrives after the emptiness check: the marker goes back, the folder is
// kept (not refused), launch still sees an owned folder, a later run says the same.
func TestUnapply_DataArrivingAfterTheChecksPutsTheMarkerBack(t *testing.T) {
	for _, at := range []string{"before the marker is unlinked", "after the marker is unlinked"} {
		t.Run(at, func(t *testing.T) {
			e := uaApply(t)
			victim := filepath.Join(e.root, "hat-keep")
			mp := filepath.Join(victim, ProfileMarkerName)
			trigger := mp
			if strings.HasPrefix(at, "after") {
				trigger = victim
			}
			withSeam(t, func(p string) {
				if p == trigger {
					os.WriteFile(filepath.Join(victim, "Local State"), []byte("browser wrote this"), 0o600)
				}
			})
			res := e.unapply(false)
			if res.Failed() {
				t.Fatalf("kept data is not a refusal: %+v", res)
			}
			if b, _ := os.ReadFile(filepath.Join(victim, "Local State")); string(b) != "browser wrote this" {
				t.Fatal("the data is gone")
			}
			if _, err := readMarker(mustRoot(t, victim), ProfileMarkerName, testOwner); err != nil {
				t.Fatalf("the marker was not put back: %v", err)
			}
			if st, err := ProfileOwnership(e.root, "keep", "durable", testOwner); err != nil || st == "" {
				t.Errorf("launch no longer accepts the folder: %q %v", st, err)
			}
			if removedHas(res, mp) || removedHas(res, victim) {
				t.Errorf("reported as removed: %+v", res.Removed)
			}
			if !e.listed(victim) || !e.listed(mp) {
				t.Errorf("the record must still list the folder and its marker: %v %v", e.j.folders, e.j.markers)
			}
			if !uaLeftHas(res, victim, "put back") {
				t.Errorf("must say the marker was put back: %+v", res.Left)
			}
			withSeam(t, func(string) {})
			again := e.unapply(false)
			if again.Failed() || !uaLeftHas(again, victim, "your profile data") {
				t.Errorf("a later run: %+v", again)
			}
		})
	}
}

// If the marker cannot be put back (a file took its name) the folder is reported
// REFUSED and nothing is deleted.
func TestUnapply_MarkerThatCannotBePutBackIsReported(t *testing.T) {
	e := uaApply(t)
	victim := filepath.Join(e.root, "hat-keep")
	mp := filepath.Join(victim, ProfileMarkerName)
	withSeam(t, func(p string) {
		if p == victim {
			os.WriteFile(filepath.Join(victim, "Local State"), []byte("x"), 0o600)
			os.WriteFile(mp, []byte("someone else's file"), 0o600) // takes the marker's name
		}
	})
	res := e.unapply(false)
	if !res.Failed() {
		t.Errorf("must be refused: %+v", res)
	}
	if b, _ := os.ReadFile(mp); string(b) != "someone else's file" {
		t.Errorf("the file at the marker's name was overwritten: %q", b)
	}
}

// The same for the profiles root: data arriving after its marker went.
func TestUnapply_DataArrivingInTheRootPutsItsMarkerBack(t *testing.T) {
	e := uaApply(t)
	late := filepath.Join(e.root, ".DS_Store")
	withSeam(t, func(p string) {
		if p == e.root {
			os.WriteFile(late, []byte("finder"), 0o600)
		}
	})
	res := e.unapply(false)
	if res.Failed() {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(late); err != nil {
		t.Fatal("late file lost")
	}
	if _, err := readMarker(mustRoot(t, e.root), RootMarkerName, testOwner); err != nil {
		t.Errorf("the root marker was not put back: %v", err)
	}
	if !e.listed(e.root) {
		t.Errorf("the record must still list the root")
	}
}

// A hat folder that existed before apply and was only adopted loses its marker and is
// kept (it is not in the record's list of folders apply made).
func TestUnapply_AdoptedHatFolderIsKept(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	os.MkdirAll(filepath.Dir(root), 0o700)
	rp := &recordedPaths{}
	if _, err := EnsureManagedJournaled(root, applyHats[1:], testOwner, rp); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(root, "hat-keep"), 0o700) // the user's own empty folder
	if _, err := EnsureManagedJournaled(root, applyHats, testOwner, rp); err != nil {
		t.Fatal(err)
	}
	j := &memJournal{folders: rp.folders, markers: rp.markers}
	res := Unapply(root, j.folders, j.markers, testOwner, false, j)
	if res.Failed() {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "hat-keep")); err != nil {
		t.Errorf("adopted folder removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "hat-keep", ProfileMarkerName)); err == nil {
		t.Errorf("its marker was not removed")
	}
	if !uaLeftHas(res, filepath.Join(root, "hat-keep"), "existed before") {
		t.Errorf("must say it existed before: %+v", res.Left)
	}
}

// A folder with data is kept, and never walked: a nested marker or an unreadable
// subfolder in the user's data is not a refusal.
func TestUnapply_ProfileDataIsKeptWithoutWalkingIt(t *testing.T) {
	t.Run("nested marker", func(t *testing.T) {
		e := uaApply(t)
		victim := filepath.Join(e.root, "hat-keep")
		os.MkdirAll(filepath.Join(victim, "sub"), 0o700)
		os.WriteFile(filepath.Join(victim, "sub", ProfileMarkerName), []byte("x"), 0o600)
		res := e.unapply(false)
		if res.Failed() || !uaLeftHas(res, victim, "your profile data") {
			t.Errorf("%+v", res)
		}
	})
	t.Run("unreadable subfolder", func(t *testing.T) {
		e := uaApply(t)
		victim := filepath.Join(e.root, "hat-keep")
		sub := filepath.Join(victim, "Locked")
		os.MkdirAll(sub, 0o700)
		os.Chmod(sub, 0o000)
		t.Cleanup(func() { os.Chmod(sub, 0o700) })
		res := e.unapply(false)
		if res.Failed() || !uaLeftHas(res, victim, "your profile data") {
			t.Errorf("%+v", res)
		}
	})
}

// The messages for an empty unmarked folder (what an interrupted run leaves) name the
// way to finish it; the message for a root that holds other things names them.
func TestUnapply_MessagesNameTheWayToFinishAndTheOtherEntries(t *testing.T) {
	e := uaApply(t)
	victim := filepath.Join(e.root, "hat-tmp")
	os.Remove(filepath.Join(victim, ProfileMarkerName)) // what a kill after the marker's removal leaves
	os.WriteFile(filepath.Join(e.root, ".DS_Store"), []byte("f"), 0o600)
	res := e.unapply(false)
	if !uaLeftHas(res, victim, "`blackbird hats apply`") || !uaLeftHas(res, victim, "`blackbird hats uninstall` finishes it") {
		t.Errorf("hat message: %+v", res.Left)
	}
	if !uaLeftHas(res, e.root, ".DS_Store") {
		t.Errorf("root message must name the other entries: %+v", res.Left)
	}
	// An empty root without a marker.
	e2 := uaApply(t)
	for _, n := range []string{"hat-keep", "hat-tmp"} {
		os.Remove(filepath.Join(e2.root, n, ProfileMarkerName))
		os.Remove(filepath.Join(e2.root, n))
	}
	os.Remove(filepath.Join(e2.root, RootMarkerName))
	r2 := e2.unapply(false)
	if !uaLeftHas(r2, e2.root, "`blackbird hats apply`") || !uaLeftHas(r2, e2.root, "`blackbird hats uninstall` finishes it") {
		t.Errorf("root message: %+v", r2.Left)
	}
}

// Deletion never adopts: a version 1 marker survives even when the caller's owner asks
// for adoption (apply's and launch's option), and is not rewritten.
func TestUnapply_LegacyMarkerSurvivesEvenIfTheCallerAsksToAdopt(t *testing.T) {
	e := uaApply(t)
	mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
	replaceMarker(t, mp, testOwner, true)
	before, _ := os.ReadFile(mp)
	adopting := testOwner
	adopting.AdoptLegacy = true
	res := Unapply(e.root, e.j.folders, e.j.markers, adopting, false, e.j)
	if !res.Failed() {
		t.Errorf("a version 1 marker must be refused: %+v", res)
	}
	if after, err := os.ReadFile(mp); err != nil || string(after) != string(before) {
		t.Errorf("the version 1 marker was removed or rewritten: %q %v", after, err)
	}
}

// An unmarked folder with content is "never removed", and the message says why (not the
// message for an empty unmarked folder).
func TestUnapply_UnmarkedFolderWithContentSaysSo(t *testing.T) {
	e := uaApply(t)
	victim := filepath.Join(e.root, "hat-keep")
	os.Remove(filepath.Join(victim, ProfileMarkerName))
	os.WriteFile(filepath.Join(victim, "mine"), []byte("m"), 0o600)
	res := e.unapply(false)
	if !res.Failed() || !uaLeftHas(res, victim, "holds other content") {
		t.Errorf("%+v", res.Left)
	}
	if _, err := os.Stat(filepath.Join(victim, "mine")); err != nil {
		t.Errorf("content lost")
	}
}

// A marker of the wrong kind at the root marker's name (valid for this installation, but
// a profile marker) is not removed as the root's marker.
func TestUnapply_ProfileKindMarkerAtTheRootMarkerNameIsRefused(t *testing.T) {
	e := uaApply(t)
	rm := filepath.Join(e.root, RootMarkerName)
	os.Remove(rm)
	h := mustRoot(t, e.root)
	if err := writeMarker(h, RootMarkerName, marker{Kind: "profile", Hat: "keep", Class: "durable"}, testOwner); err != nil {
		t.Fatal(err)
	}
	res := e.unapply(false)
	if !res.Failed() {
		t.Errorf("%+v", res.Left)
	}
	if _, err := os.Lstat(rm); err != nil {
		t.Errorf("the marker was removed")
	}
}

// A marker replaced by a folder after the checks: the folder is not removed.
func TestUnapply_MarkerReplacedByAFolderAfterTheChecksSurvives(t *testing.T) {
	e := uaApply(t)
	mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
	withSeam(t, func(p string) {
		if p == mp {
			os.Remove(mp)
			os.Mkdir(mp, 0o700)
		}
	})
	res := e.unapply(false)
	if fi, err := os.Lstat(mp); err != nil || !fi.IsDir() {
		t.Errorf("the folder at the marker's name was removed: %v", err)
	}
	if !res.Failed() {
		t.Errorf("must be reported: %+v", res)
	}
}

// A folder or root that existed before apply (so no folder removal follows the marker's)
// also gets its marker back when data arrives while the marker is being removed.
func TestUnapply_DataArrivingInAnAdoptedFolderOrRootPutsTheMarkerBack(t *testing.T) {
	t.Run("adopted hat folder", func(t *testing.T) {
		tempHome(t)
		_, root := mkRootTree(t)
		os.MkdirAll(filepath.Dir(root), 0o700)
		rp := &recordedPaths{}
		if _, err := EnsureManagedJournaled(root, applyHats[1:], testOwner, rp); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(root, "hat-keep")
		os.Mkdir(victim, 0o700) // the user's own empty folder, adopted by the next apply
		if _, err := EnsureManagedJournaled(root, applyHats, testOwner, rp); err != nil {
			t.Fatal(err)
		}
		j := &memJournal{folders: rp.folders, markers: rp.markers}
		withSeam(t, func(p string) {
			if p == filepath.Join(victim, ProfileMarkerName) {
				os.WriteFile(filepath.Join(victim, "Local State"), []byte("x"), 0o600)
			}
		})
		res := Unapply(root, j.folders, j.markers, testOwner, false, j)
		if res.Failed() {
			t.Fatalf("%+v", res)
		}
		if _, err := readMarker(mustRoot(t, victim), ProfileMarkerName, testOwner); err != nil {
			t.Errorf("the marker was not put back: %v", err)
		}
	})
	t.Run("adopted root", func(t *testing.T) {
		tempHome(t)
		_, root := mkRootTree(t)
		os.MkdirAll(root, 0o700)
		rp := &recordedPaths{}
		if _, err := EnsureManagedJournaled(root, applyHats, testOwner, rp); err != nil {
			t.Fatal(err)
		}
		j := &memJournal{folders: rp.folders, markers: rp.markers}
		withSeam(t, func(p string) {
			if p == filepath.Join(root, RootMarkerName) {
				os.WriteFile(filepath.Join(root, ".DS_Store"), []byte("x"), 0o600)
			}
		})
		res := Unapply(root, j.folders, j.markers, testOwner, false, j)
		if res.Failed() {
			t.Fatalf("%+v", res)
		}
		if _, err := readMarker(mustRoot(t, root), RootMarkerName, testOwner); err != nil {
			t.Errorf("the root marker was not put back: %v", err)
		}
	})
}
