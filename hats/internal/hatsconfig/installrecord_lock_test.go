//go:build unix

package hatsconfig

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shortWait(t *testing.T, d time.Duration) {
	old := InstallRecordLockWait
	InstallRecordLockWait = d
	t.Cleanup(func() { InstallRecordLockWait = old })
}

func TestLockInstallRecordExcludesAndTimesOutWithAClearError(t *testing.T) {
	rec := filepath.Join(t.TempDir(), InstallRecordName)
	un, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	shortWait(t, 100*time.Millisecond)
	start := time.Now()
	_, err = LockInstallRecord(rec) // a second holder in the same process excludes as well
	if !errors.Is(err, ErrInstallRecordLocked) {
		t.Fatalf("err=%v, want ErrInstallRecordLocked", err)
	}
	if !strings.Contains(err.Error(), "another blackbird hats command is changing the install record") || !strings.Contains(err.Error(), "try again") {
		t.Errorf("the message is not clear: %q", err)
	}
	if d := time.Since(start); d < 90*time.Millisecond || d > 3*time.Second {
		t.Errorf("waited %s, want about 100ms", d)
	}
	un()
	un2, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	un2()
	if ents, _ := os.ReadDir(filepath.Dir(rec)); len(ents) != 0 {
		t.Errorf("the lock left something in the folder: %v", ents)
	}
}

// A holder that is killed (no chance to clean up) leaves nothing that blocks the next one.
func TestLockInstallRecordIsDroppedWhenTheHolderIsKilled(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, InstallRecordName)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldInstallRecordLock$")
	cmd.Env = []string{"HATSCONFIG_HOLD_RECORD_LOCK=" + rec, "PATH=/usr/bin:/bin"}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatalf("the holder did not lock: %q", line)
	}
	shortWait(t, 100*time.Millisecond)
	if _, err := LockInstallRecord(rec); !errors.Is(err, ErrInstallRecordLocked) {
		t.Fatalf("while held: err=%v", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	shortWait(t, 2*time.Second)
	un, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatalf("after the holder was killed: %v", err)
	}
	un()
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("left behind: %v", ents)
	}
}

// Not a test: the helper process of the test above.
func TestHelperHoldInstallRecordLock(t *testing.T) {
	rec := os.Getenv("HATSCONFIG_HOLD_RECORD_LOCK")
	if rec == "" {
		t.Skip("helper process")
	}
	if _, err := LockInstallRecord(rec); err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(3)
	}
	os.Stdout.WriteString("locked\n")
	time.Sleep(10 * time.Minute)
}

// A command that waited while the folder was moved away and made again does not end
// up holding the lock of the old folder as if it were the record's.
func TestLockInstallRecordFollowsAFolderThatWasReplacedWhileWaiting(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "cfg")
	os.Mkdir(dir, 0o700)
	rec := filepath.Join(dir, InstallRecordName)
	un, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func(), 1)
	go func() { u, _ := LockInstallRecord(rec); got <- u }()
	time.Sleep(200 * time.Millisecond)
	os.Rename(dir, dir+".old")
	os.Mkdir(dir, 0o700)
	un()
	u1 := <-got
	shortWait(t, 300*time.Millisecond)
	if u2, err := LockInstallRecord(rec); err == nil {
		t.Error("two holders of the lock of one record path at the same time")
		u2()
	}
	u1()
}

func TestLockInstallRecordUntilUsesTheCallersDeadline(t *testing.T) {
	rec := filepath.Join(t.TempDir(), InstallRecordName)
	un, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	defer un()
	start := time.Now()
	_, err = LockInstallRecordUntil(rec, start.Add(150*time.Millisecond))
	if !errors.Is(err, ErrInstallRecordLocked) || time.Since(start) > 2*time.Second {
		t.Errorf("err=%v after %s", err, time.Since(start))
	}
	// A deadline that has passed still makes one attempt.
	un2, err := LockInstallRecordUntil(filepath.Join(t.TempDir(), "x"), start.Add(-time.Hour))
	if err != nil {
		t.Errorf("one attempt on a free folder: %v", err)
	} else {
		un2()
	}
}
