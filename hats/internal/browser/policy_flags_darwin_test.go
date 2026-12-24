//go:build darwin

package browser

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// fileImmutable reads the real user immutable flag: set, cleared, and a file that
// never had it.
func TestFileImmutable_ReadsTheRealFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Chflags(path, 0) }) // runs before the folder is removed
	fi, _ := os.Lstat(path)
	if fileImmutable(fi) {
		t.Error("a new file is reported immutable")
	}
	if err := syscall.Chflags(path, 0x2); err != nil { // UF_IMMUTABLE
		t.Skipf("cannot set the flag here: %v", err)
	}
	fi, _ = os.Lstat(path)
	if !fileImmutable(fi) {
		t.Error("a file with uchg is reported not immutable")
	}
	if err := syscall.Chflags(path, 0x4); err != nil { // UF_APPEND is another bit
		t.Skipf("cannot set the flag here: %v", err)
	}
	fi, _ = os.Lstat(path)
	if fileImmutable(fi) {
		t.Error("a file with only the append flag is reported immutable")
	}
}

// The real descriptor flag change: sets uchg, keeps the other flags, and clears it
// again, on a file the user owns (no root).
func TestFchflags_SetsKeepsAndClearsTheRealFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Cleanup(func() { _ = syscall.Chflags(path, 0) })
	const ufNodump = 0x1
	if err := fchflags(f, ufNodump); err != nil {
		t.Fatalf("fchflags nodump: %v", err)
	}
	fi, _ := f.Stat()
	if err := fchflags(f, fileFlags(fi)|ufImmutable); err != nil {
		t.Fatalf("fchflags uchg: %v", err)
	}
	fi, _ = os.Lstat(path)
	if !fileImmutable(fi) || fileFlags(fi)&ufNodump == 0 {
		t.Fatalf("flags %#x: want uchg set and nodump kept", fileFlags(fi))
	}
	if err := fchflags(f, fileFlags(fi)&^ufImmutable); err != nil {
		t.Fatalf("fchflags clear: %v", err)
	}
	fi, _ = os.Lstat(path)
	if fileImmutable(fi) || fileFlags(fi)&ufNodump == 0 {
		t.Fatalf("flags %#x: want uchg cleared and nodump kept", fileFlags(fi))
	}
}
