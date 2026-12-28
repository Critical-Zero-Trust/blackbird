package browser

// The lock rule of RemoveHatData (removeLockHeld) on real links in a temporary folder,
// and RemoveHatData on a throwaway hat. No process table is read; the only processes
// named are this test's own and one that ran and was reaped.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func reapedProcessID(t *testing.T) int {
	t.Helper()
	for i := 0; i < 5; i++ {
		c := exec.Command("/usr/bin/true")
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(c.Process.Pid, 0); errors.Is(err, syscall.ESRCH) {
			return c.Process.Pid
		}
	}
	t.Fatal("no reaped process id found")
	return 0
}

func TestRemoveLockHeld_Rules(t *testing.T) {
	old := lockHostName
	t.Cleanup(func() { lockHostName = old })
	gone := strconv.Itoa(reapedProcessID(t))
	live := strconv.Itoa(os.Getpid())
	cases := []struct {
		name     string
		lock     string // link text; "" no lock; "FILE" a plain file
		host     func() (string, error)
		held     bool
		reasonIn string
	}{
		{"no lock", "", nil, false, ""},
		{"a plain file", "FILE", nil, false, ""},
		{"this computer, process gone", "this-mac-" + gone, nil, false, ""},
		{"this computer, host name with dashes, process gone", "my-mac-2-" + gone, func() (string, error) { return "my-mac-2", nil }, false, ""},
		{"this computer, process running", "this-mac-" + live, nil, true, "names a running process"},
		{"another computer, process gone", "tthis-mac-" + gone, nil, true, "names another computer"},
		{"another computer, same name in another case", "THIS-mac-" + gone, nil, true, "names another computer"},
		{"this computer's name cannot be read", "this-mac-" + gone, func() (string, error) { return "", errors.New("no name") }, true, "cannot be read"},
		{"no process id", "this-mac", nil, true, "could not be read or understood"},
		{"process id not a number", "this-mac-x", nil, true, "could not be read or understood"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			switch c.lock {
			case "":
			case "FILE":
				plantFile(t, filepath.Join(dir, "SingletonLock"))
			default:
				if err := os.Symlink(c.lock, filepath.Join(dir, "SingletonLock")); err != nil {
					t.Fatal(err)
				}
			}
			lockHostName = func() (string, error) { return "this-mac", nil }
			if c.host != nil {
				lockHostName = c.host
			}
			ph, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer ph.Close()
			held, why := removeLockHeld(ph)
			if held != c.held || !strings.Contains(why, c.reasonIn) {
				t.Errorf("held=%v why=%q, want held=%v with %q", held, why, c.held, c.reasonIn)
			}
			// launch's own rule (lockHeldIn) agrees except on the host.
			if lh, _ := lockHeldIn(ph); lh && !held {
				t.Errorf("launch's check says held where remove's does not")
			}
		})
	}
}

// RemoveHatData with no InUse stand-in and an empty process table: a lock of a gone
// process on this computer does not refuse; one of a running process does.
func TestRemoveHatData_ProductionCheckJudgesTheLockByItsProcess(t *testing.T) {
	restore := SetProcessTable(func() (string, error) { return "  1 /sbin/launchd\n", nil })
	t.Cleanup(restore)
	old := lockHostName
	t.Cleanup(func() { lockHostName = old })
	lockHostName = func() (string, error) { return "this-mac", nil }

	f, cfg := removeFixture(t, "durable")
	lock := filepath.Join(f.dir, "SingletonLock")
	if err := os.Symlink("this-mac-"+strconv.Itoa(os.Getpid()), lock); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{}); err == nil || !strings.Contains(err.Error(), "names a running process") {
		t.Fatalf("live lock: err=%v", err)
	}
	survives(t, f.victim, "live lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("this-mac-"+strconv.Itoa(reapedProcessID(t)), lock); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{}); err != nil {
		t.Fatalf("gone lock: %v", err)
	}
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Errorf("folder still there: %v", err)
	}
}

// A throwaway hat: its data is removed by identity like a durable hat's; a folder that holds
// only its marker is Empty and kept; its own throwaway tombstone is finished, a durable one
// of the same name is not its to take.
func TestRemoveHatData_ThrowawayHat(t *testing.T) {
	t.Run("data removed", func(t *testing.T) {
		f, cfg := removeFixture(t, "throwaway")
		res, err := RemoveHatData(cfg, "tmp", true, Deps{}, never)
		if err != nil || res.Absent || res.Empty {
			t.Fatalf("dry: res=%+v err=%v", res, err)
		}
		survives(t, f.victim, "dry run")
		res, err = RemoveHatData(cfg, "tmp", false, Deps{}, never)
		if err != nil || res.Absent || res.Empty {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
			t.Errorf("folder still there: %v", err)
		}
	})
	t.Run("only the marker", func(t *testing.T) {
		f, cfg := removeFixture(t, "throwaway")
		if err := os.Remove(f.victim); err != nil {
			t.Fatal(err)
		}
		for _, dry := range []bool{true, false} {
			res, err := RemoveHatData(cfg, "tmp", dry, Deps{}, never)
			if err != nil || !res.Empty || res.Absent || len(res.Tombstones) != 0 {
				t.Fatalf("dry=%v res=%+v err=%v", dry, res, err)
			}
		}
		survives(t, filepath.Join(f.dir, ProfileMarkerName), "marker")
	})
	t.Run("busy refuses", func(t *testing.T) {
		f, cfg := removeFixture(t, "throwaway")
		if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{InUse: func(string, *os.Root) bool { return true }}); err == nil {
			t.Fatal("a running browser did not refuse")
		}
		survives(t, f.victim, "busy")
	})
	t.Run("tombstones", func(t *testing.T) {
		f, cfg := removeFixture(t, "throwaway")
		own := filepath.Join(f.root, tombstonePrefix+strings.Repeat("0", 30)+"aa")
		if err := os.Rename(f.dir, own); err != nil {
			t.Fatal(err)
		}
		durable := filepath.Join(f.root, tombstonePrefix+strings.Repeat("0", 30)+"bb")
		plantFile(t, filepath.Join(durable, "theirs"))
		putMarker(t, filepath.Join(durable, ProfileMarkerName), markerBody(2, testInstallationID, "profile", "durable"))
		res, err := RemoveHatData(cfg, "tmp", false, Deps{}, never)
		if err != nil || !res.FolderAbsent || len(res.Tombstones) != 1 {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if _, err := os.Lstat(own); !os.IsNotExist(err) {
			t.Errorf("own throwaway tombstone still there: %v", err)
		}
		survives(t, filepath.Join(durable, "theirs"), "durable tombstone")
	})
}
