package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The program named to the proof suite is made absolute but not cleaned: "<base>/link/../x"
// names the parent of the folder the link points to, and cleaning it by text names another file.
func TestAbsProgramKeepsTheCheckedTextAbsoluteAndRelative(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"real/sub"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "real", "prog"), []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "real", "sub"), filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	p := base + "/link/../prog"
	if got, err := absProgram(p); err != nil || got != p {
		t.Errorf("absolute: %q %v, want %q", got, err, p)
	}
	// the cleaned text names a file that does not exist: it must not be what is checked
	if _, err := os.Stat(filepath.Join(base, "prog")); err == nil {
		t.Fatal("test set-up: the cleaned path exists")
	}
	t.Chdir(base)
	wd, _ := os.Getwd()
	if got, err := absProgram("link/../prog"); err != nil || got != wd+"/link/../prog" {
		t.Errorf("relative: %q %v, want %q", got, err, wd+"/link/../prog")
	}
}
