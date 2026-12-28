//go:build !linux && !darwin

package browser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// On a system without removal through a parent handle, removeDirAt returns its message
// and keeps the folder, even an empty one. Built only where rmdirat_other.go is.
// Control: the folder is checked to be there before the call.
func TestRemoveDirAtUnsupportedKeepsTheFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	h, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := os.Stat(filepath.Join(dir, "empty")); err != nil {
		t.Fatalf("control: the folder is not there before the call: %v", err)
	}
	if err := removeDirAt(h, "empty"); !errors.Is(err, errNoRemoveDirAt) {
		t.Errorf("err = %v, want %v", err, errNoRemoveDirAt)
	}
	if _, err := os.Stat(filepath.Join(dir, "empty")); err != nil {
		t.Errorf("the folder was removed: %v", err)
	}
}
