//go:build unix

package hatsconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The folder is moved away and made again in the instant after the lock was taken on it
// and before it is compared with the path. With a deadline that has passed, the command
// does not hold the old folder's lock as if it were the record's, does not try again, and
// says the folder kept changing. The swap is made by a seam that runs at that instant.
// Control: with no swap the same call holds the lock.
func TestLockInstallRecordFolderChangedAtTheLastMomentAfterTheDeadline(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "cfg")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(dir, InstallRecordName)
	t.Cleanup(func() { lockAfterFlock = nil })
	swaps := 0
	lockAfterFlock = func(d string) {
		swaps++
		if err := os.Rename(d, d+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unlock, err := LockInstallRecordUntil(rec, time.Now().Add(-time.Second))
	if unlock != nil {
		unlock()
		t.Fatal("the lock was held although its folder had been replaced")
	}
	if !errors.Is(err, ErrInstallRecordLocked) || !strings.HasSuffix(err.Error(), "; the folder kept changing; try again in a moment") {
		t.Errorf("err = %v", err)
	}
	if swaps != 1 {
		t.Errorf("the seam ran %d times, want 1 (no second attempt after the deadline)", swaps)
	}
	// the lock of the abandoned folder was let go: it can be taken at once
	lockAfterFlock = nil
	un2, err := LockInstallRecordUntil(filepath.Join(base, "cfg.old", InstallRecordName), time.Now().Add(-time.Second))
	if err != nil {
		t.Fatalf("the old folder's lock was still held: %v", err)
	}
	un2()
	// control: no swap, the same call holds the lock
	un3, err := LockInstallRecordUntil(rec, time.Now().Add(-time.Second))
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	un3()
}
