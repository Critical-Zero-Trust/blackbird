package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences of apply when a folder or a marker cannot be written. Each case uses an
// ordinary condition (a read-only folder, a folder with content that is not this tool's)
// and reads the whole sentence. Nothing is recorded as made when a sentence is returned.

func TestEnsureManagedWriteRefusalSentences(t *testing.T) {
	needNotRoot(t)
	hat := []ManagedHat{{Name: "keep", Class: "durable"}}

	// an empty profiles root with no marker that cannot be written to
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	must(t, os.Mkdir(root, 0o700))
	must(t, os.Chmod(root, 0o500))
	_, err := EnsureManaged(root, hat, testOwner)
	must(t, os.Chmod(root, 0o700))
	if err == nil || !strings.Contains(err.Error(), "write root marker: ") {
		t.Errorf("root marker: %v", err)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("the refused apply left %v", ents)
	}

	// a marked root that cannot take a new folder
	home = tempHome(t)
	root = filepath.Join(home, "profiles")
	markRoot(t, root)
	must(t, os.Chmod(root, 0o500))
	res, err := EnsureManaged(root, hat, testOwner)
	must(t, os.Chmod(root, 0o700))
	if err == nil || !strings.HasPrefix(err.Error(), `create profile dir for hat "keep": `) || len(res.Folders) != 0 {
		t.Errorf("create dir: %v %+v", err, res)
	}

	// an empty hat folder that cannot take its marker
	home = tempHome(t)
	root = filepath.Join(home, "profiles")
	markRoot(t, root)
	dir := filepath.Join(root, "hat-keep")
	must(t, os.Mkdir(dir, 0o700))
	must(t, os.Chmod(dir, 0o500))
	res, err = EnsureManaged(root, hat, testOwner)
	must(t, os.Chmod(dir, 0o700))
	if err == nil || !strings.HasPrefix(err.Error(), `write profile marker for hat "keep": `) || len(res.Markers) != 0 {
		t.Errorf("write marker: %v %+v", err, res)
	}

	// control: a usable root and folder are prepared
	home = tempHome(t)
	root = filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, hat, testOwner); err != nil {
		t.Errorf("control: %v", err)
	}
}

// The new folder cannot be opened by the step that writes its marker.
func TestEnsureManagedOpenRefusalSentence(t *testing.T) {
	needNotRoot(t)
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	markRoot(t, root)
	dir := filepath.Join(root, "hat-keep")
	old := applyAfterMkdir
	applyAfterMkdir = func(p string) { os.Chmod(p, 0o000) }
	t.Cleanup(func() { applyAfterMkdir = old })
	_, err := EnsureManaged(root, []ManagedHat{{Name: "keep", Class: "durable"}}, testOwner)
	applyAfterMkdir = old
	os.Chmod(dir, 0o700)
	if err == nil || !strings.Contains(err.Error(), `open profile folder for hat "keep": `) {
		t.Errorf("got %v", err)
	}
}

// A folder with content that is not this tool's is not used, and the sentence says why.
func TestEnsureManagedForeignFolderSentence(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	markRoot(t, root)
	dir := filepath.Join(root, "hat-keep")
	must(t, os.Mkdir(dir, 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "thesis.txt"), []byte("x"), 0o600))
	_, err := EnsureManaged(root, []ManagedHat{{Name: "keep", Class: "durable"}}, testOwner)
	want := `profile directory for hat "keep" exists but was not created by this tool (no ownership marker); it will not be deleted or used. Move it aside or rename the hat`
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}
	if _, e := os.Stat(filepath.Join(dir, "thesis.txt")); e != nil {
		t.Errorf("the file was touched: %v", e)
	}
}

// A folder this run made is moved and another put at its name before the marker is written:
// the marker is not written into it, and the sentence says what happened.
func TestEnsureManagedMovedFolderSentence(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	markRoot(t, root)
	dir := filepath.Join(root, "hat-keep")
	beforeCreate(t, filepath.Join(dir, ProfileMarkerName), func() {
		os.Rename(dir, dir+".moved")
		os.Mkdir(dir, 0o700)
	})
	_, err := EnsureManaged(root, []ManagedHat{{Name: "keep", Class: "durable"}}, testOwner)
	want := "the folder this run made is no longer at its path (another program moved or replaced it); nothing about it was recorded; made and NOT recorded: the folder moved, so any marker this run wrote went with it and is not named (folders this run made: " + dir + ")"
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
	if _, e := os.Lstat(filepath.Join(dir, ProfileMarkerName)); e == nil {
		t.Errorf("a marker was written into the folder that took the name")
	}
}
