//go:build !darwin && !(linux && (amd64 || arm64))

package browser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// On a system without a rename that refuses to replace, renameNoReplace returns its
// message and moves nothing. Built only where renameexcl_other.go is.
// Control: the source is checked to be there before the call.
func TestRenameNoReplaceUnsupportedMovesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "src"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := os.Stat(filepath.Join(dir, "src")); err != nil {
		t.Fatalf("control: the source is not there before the call: %v", err)
	}
	if err := renameNoReplace(r, "src", "dst"); !errors.Is(err, errNoRenameNoReplace) {
		t.Errorf("err = %v, want %v", err, errNoRenameNoReplace)
	}
	if _, err := os.Stat(filepath.Join(dir, "src")); err != nil {
		t.Errorf("the source moved: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "dst")); err == nil {
		t.Error("the target name was created")
	}
}
