//go:build linux || darwin

package browser

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// removeDirAt must remove an empty folder and nothing else: not a file, not a link
// (to a folder or to a file), not a folder with content, not a name with a slash.
func TestRemoveDirAt_OnlyAnEmptyDirectory(t *testing.T) {
	base := t.TempDir()
	h, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(base, "empty"), 0o700))
	must(os.Mkdir(filepath.Join(base, "full"), 0o700))
	must(os.WriteFile(filepath.Join(base, "full", "x"), []byte("data"), 0o600))
	must(os.WriteFile(filepath.Join(base, "file"), []byte("data"), 0o600))
	must(os.Mkdir(filepath.Join(base, "target"), 0o700))
	must(os.WriteFile(filepath.Join(base, "target", "y"), []byte("data"), 0o600))
	must(os.Symlink("target", filepath.Join(base, "linkdir")))
	must(os.Symlink("file", filepath.Join(base, "linkfile")))
	must(os.Symlink("nowhere", filepath.Join(base, "dangling")))

	for _, n := range []string{"file", "linkdir", "linkfile", "dangling", "full", "../x", "a/b", ".", "..", ""} {
		if err := removeDirAt(h, n); err == nil {
			t.Errorf("removeDirAt(%q) succeeded", n)
		}
	}
	for _, n := range []string{"file", "linkdir", "linkfile", "dangling", "full", "target"} {
		if _, err := os.Lstat(filepath.Join(base, n)); err != nil {
			t.Errorf("%s was damaged: %v", n, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(base, "file")); string(b) != "data" {
		t.Errorf("file content changed: %q", b)
	}
	// the kernel's own answers, so a wrong flag shows
	err = removeDirAt(h, "file")
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("file: %v, want ENOTDIR", err)
	}
	err = removeDirAt(h, "full")
	if !errors.Is(err, syscall.ENOTEMPTY) {
		t.Errorf("full: %v, want ENOTEMPTY", err)
	}
	if err := removeDirAt(h, "empty"); err != nil {
		t.Fatalf("empty folder: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(base, "empty")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("empty folder still there: %v", err)
	}
	if err := removeDirAt(h, "empty"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("absent: %v", err)
	}
}
