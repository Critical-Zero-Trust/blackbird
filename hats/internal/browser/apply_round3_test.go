package browser

// The install record: a folder this run made is recorded only after every check that
// follows its creation passed (handle opened, same folder, empty, marker written,
// identity checked again). Each check has a test in which it alone decides.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func afterMkdir(t *testing.T, path string, fn func()) {
	t.Helper()
	old := applyAfterMkdir
	applyAfterMkdir = func(p string) {
		if p == path {
			fn()
		}
	}
	t.Cleanup(func() { applyAfterMkdir = old })
}

func afterMarker(t *testing.T, path string, fn func()) {
	t.Helper()
	old := applyAfterMarker
	applyAfterMarker = func(p string) {
		if p == path {
			fn()
		}
	}
	t.Cleanup(func() { applyAfterMarker = old })
}

// swapFor moves dir away and puts another folder at its path; fill fills the new one.
func swapFor(dir string, fill func(string)) {
	os.Rename(dir, dir+".moved")
	os.Mkdir(dir, 0o700)
	if fill != nil {
		fill(dir)
	}
}

func foreignData(d string) { os.WriteFile(filepath.Join(d, "thesis.txt"), []byte("x"), 0o600) }
func foreignMarker(d string, kind, hat, class string) {
	b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: "someone-else", Kind: kind, Hat: hat, Class: class})
	name := RootMarkerName
	if kind == "profile" {
		name = ProfileMarkerName
	}
	os.WriteFile(filepath.Join(d, name), b, 0o600)
}

func refusedAndNotRecorded(t *testing.T, j *recJournal, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("the run was not refused")
	}
	if len(j.calls) != 0 {
		t.Errorf("a refused folder was recorded: %v", j.calls)
	}
	if !strings.Contains(err.Error(), "NOT recorded") {
		t.Errorf("the error does not say the folder is not recorded: %v", err)
	}
}

// Root: the new root is swapped for another program's folder before the handle
// is opened (seam at the handle) or right after the Mkdir (seam after the Mkdir):
// whatever check refuses it, nothing is recorded.
func TestRound3_RootSwappedForForeignFolderIsNeverRecorded(t *testing.T) {
	fills := map[string]func(string){
		"data":           foreignData,
		"foreign marker": func(d string) { foreignMarker(d, "root", "", "") },
	}
	for name, fill := range fills {
		t.Run("at handle/"+name, func(t *testing.T) {
			root := filepath.Join(tempHome(t), "profiles")
			beforeRootHandle(t, func() { swapFor(root, fill) })
			j := &recJournal{}
			_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
			refusedAndNotRecorded(t, j, err)
		})
		t.Run("after mkdir/"+name, func(t *testing.T) {
			root := filepath.Join(tempHome(t), "profiles")
			afterMkdir(t, root, func() { swapFor(root, fill) })
			j := &recJournal{}
			_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
			refusedAndNotRecorded(t, j, err)
		})
	}
	t.Run("vanished", func(t *testing.T) {
		root := filepath.Join(tempHome(t), "profiles")
		afterMkdir(t, root, func() { os.Rename(root, root+".moved") })
		j := &recJournal{}
		_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
		refusedAndNotRecorded(t, j, err)
	})
}

// Hat: the new hat folder is swapped between this run's Mkdir and the open.
func TestRound3_HatSwappedForForeignFolderIsNeverRecorded(t *testing.T) {
	fills := map[string]func(string){
		"data":           foreignData,
		"foreign marker": func(d string) { foreignMarker(d, "profile", "keep", "durable") },
		"vanished":       nil,
	}
	for name, fill := range fills {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(tempHome(t), "profiles")
			if _, err := EnsureManaged(root, nil, testOwner); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "hat-keep")
			afterMkdir(t, dir, func() {
				if fill == nil {
					os.Rename(dir, dir+".moved")
					return
				}
				swapFor(dir, fill)
			})
			j := &recJournal{}
			_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
			refusedAndNotRecorded(t, j, err)
		})
	}
}

// The root passed its checks but a later hat is refused: the root stays recorded, the
// refused hat is not.
func TestRound3_ARefusedHatDoesNotUnrecordTheRoot(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	dir := filepath.Join(root, "hat-keep")
	afterMkdir(t, dir, func() { swapFor(dir, foreignData) })
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if err == nil || len(j.calls) != 1 || j.calls[0][0] != "profiles" {
		t.Fatalf("calls %v err %v", j.calls, err)
	}
}

// Check "hat folder is the folder at the path, before the marker is written": the marker
// is not written into the folder that moved (it is read in the moved folder).
func TestRound3_HatPreWriteIdentityCheckAlone(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	dir := filepath.Join(root, "hat-keep")
	beforeCreate(t, filepath.Join(dir, ProfileMarkerName), func() { swapFor(dir, nil) })
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if !errors.Is(err, errMoved) {
		t.Fatalf("err=%v", err)
	}
	if _, e := os.Lstat(filepath.Join(dir+".moved", ProfileMarkerName)); e == nil {
		t.Error("a marker was written into the folder that had moved")
	}
	if len(j.calls) != 1 {
		t.Errorf("calls %v", j.calls)
	}
}

// Check "hat folder is the folder at the path, after the marker is written".
func TestRound3_HatPostWriteIdentityCheckAlone(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	dir := filepath.Join(root, "hat-keep")
	afterMarker(t, filepath.Join(dir, ProfileMarkerName), func() { swapFor(dir, nil) })
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j)
	if !errors.Is(err, errMoved) {
		t.Fatalf("err=%v", err)
	}
	if len(j.calls) != 1 || j.calls[0][0] != "profiles" {
		t.Errorf("a folder that moved was recorded: %v", j.calls)
	}
	// The message says the folder moved and does not name a marker path where the
	// marker no longer is.
	msg := err.Error()
	if strings.Contains(msg, filepath.Join(dir, ProfileMarkerName)) || !strings.Contains(msg, "moved") {
		t.Errorf("message: %v", msg)
	}
}

// Check "root is the folder at the path, before the marker is written".
func TestRound3_RootPreWriteIdentityCheckAlone(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	beforeCreate(t, filepath.Join(root, RootMarkerName), func() { swapFor(root, nil) })
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, nil, testOwner, j)
	if !errors.Is(err, errMoved) {
		t.Fatalf("err=%v", err)
	}
	if _, e := os.Lstat(filepath.Join(root+".moved", RootMarkerName)); e == nil {
		t.Error("a marker was written into the folder that had moved")
	}
	if len(j.calls) != 0 {
		t.Errorf("calls %v", j.calls)
	}
}

// Check "root is the folder at the path, after the marker is written".
func TestRound3_RootPostWriteIdentityCheckAlone(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	afterMarker(t, filepath.Join(root, RootMarkerName), func() { swapFor(root, nil) })
	j := &recJournal{}
	_, err := EnsureManagedJournaled(root, nil, testOwner, j)
	if !errors.Is(err, errMoved) {
		t.Fatalf("err=%v", err)
	}
	if len(j.calls) != 0 {
		t.Errorf("a root that moved was recorded: %v", j.calls)
	}
	if strings.Contains(err.Error(), filepath.Join(root, RootMarkerName)) || !strings.Contains(err.Error(), "moved") {
		t.Errorf("message: %v", err)
	}
}

// The success path still records, once per folder, after its checks.
func TestRound3_SuccessRecordsRootAndHat(t *testing.T) {
	root := filepath.Join(tempHome(t), "profiles")
	j := &recJournal{}
	if _, err := EnsureManagedJournaled(root, applyHats[:1], testOwner, j); err != nil || len(j.calls) != 2 {
		t.Fatalf("calls %v err %v", j.calls, err)
	}
}
