package hats

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMakeRootParents(t *testing.T) {
	base := t.TempDir()
	// Two missing levels (blackbird, hats) are made, owner only.
	root := filepath.Join(base, "a", "blackbird", "hats", "profiles")
	if err := os.Mkdir(filepath.Join(base, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeRootParents(root)
	for _, d := range []string{filepath.Join(base, "a", "blackbird"), filepath.Join(base, "a", "blackbird", "hats")} {
		fi, err := os.Stat(d)
		if err != nil {
			t.Fatalf("%s not made: %v", d, err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s has mode %v, want 0700", d, fi.Mode().Perm())
		}
	}
	if _, err := os.Stat(root); err == nil {
		t.Error("the root itself was made; apply makes it")
	}
	// Three missing levels make nothing.
	root3 := filepath.Join(base, "b", "x", "y", "z", "profiles")
	if err := os.Mkdir(filepath.Join(base, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeRootParents(root3)
	if _, err := os.Stat(filepath.Join(base, "b", "x")); err == nil {
		t.Error("three missing levels: a folder was made")
	}
}
