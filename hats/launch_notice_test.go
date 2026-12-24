package hats

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// When launch leaves a throwaway hat's data in place it says so on stderr,
// with the reason. The lock of a live process (this test's own pid) holds the folder.
func TestLaunchSaysWhenItDoesNotEmptyAThrowawayHat(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("apply rc=%d %s", rc, er)
	}
	dir := filepath.Join(e.root, "hat-tmp")
	kept := filepath.Join(dir, "Default", "kept.txt")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("host-"+strconv.Itoa(os.Getpid()), filepath.Join(dir, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(er, "not emptied before launch") || !strings.Contains(er, "names a running process") {
		t.Errorf("rc=%d stderr=%q", rc, er)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("the live hat's data was removed: %v", err)
	}
}
