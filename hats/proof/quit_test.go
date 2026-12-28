package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// quitWorld is a table of processes on one folder, with the lock file the browser keeps there.
type quitWorld struct {
	mu        sync.Mutex
	folder    string
	alive     bool
	asked     []int
	signalled []int
	// what each way of stopping does
	quitWorks   bool // a normal quit ends the process
	termWorks   bool // SIGTERM ends the process
	lockOnLeave bool // the process leaves its lock file behind when it ends
}

func (w *quitWorld) procs() ([]procInfo, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.alive {
		return nil, nil
	}
	return []procInfo{
		{PID: 41, Cmd: "/browser --user-data-dir=" + w.folder + " --flag"},
		{PID: 42, Cmd: "/browser --type=renderer --user-data-dir=" + w.folder},
		{PID: 99, Cmd: "/browser --user-data-dir=" + w.folder + "-other"},
	}, nil
}

func (w *quitWorld) end() {
	w.alive = false
	if !w.lockOnLeave {
		_ = os.Remove(filepath.Join(w.folder, "SingletonLock"))
	}
}

func (w *quitWorld) terminate(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, pid)
	if w.quitWorks {
		w.end()
	}
	return nil
}

func (w *quitWorld) sigterm(pid int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.signalled = append(w.signalled, pid)
	if w.termWorks {
		w.end()
	}
	return nil
}

func newQuitWorld(t *testing.T) (*quitWorld, *realDriver, *bytes.Buffer) {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "hat-a")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	// Chrome keeps the lock as a symbolic link
	if err := os.Symlink("host-1234", filepath.Join(folder, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	w := &quitWorld{folder: folder, alive: true}
	var log bytes.Buffer
	d := &realDriver{
		workdir: filepath.Dir(folder), log: &log, procs: w.procs,
		quitWait: 300 * time.Millisecond, pollEvery: 5 * time.Millisecond,
		terminate: w.terminate, sigterm: w.sigterm,
	}
	return w, d, &log
}

func TestQuitNormalQuitAsksOnlyTheMainProcessOnThatFolder(t *testing.T) {
	w, d, log := newQuitWorld(t)
	w.quitWorks = true
	if err := d.Quit(w.folder); err != nil {
		t.Fatal(err)
	}
	if len(w.asked) != 1 || w.asked[0] != 41 {
		t.Errorf("asked %v, want only the main process 41 (not the helper 42, not the process on another folder 99)", w.asked)
	}
	if len(w.signalled) != 0 {
		t.Errorf("a signal was sent after a normal quit worked: %v", w.signalled)
	}
	if lockLeft(w.folder) {
		t.Error("the lock file is still there after a normal quit")
	}
	if strings.Contains(log.String(), "falling back") {
		t.Errorf("a fallback was logged for a normal quit: %q", log.String())
	}
}

func TestQuitLockFileLeftBehindIsAnErrorAndIsNotRemoved(t *testing.T) {
	w, d, _ := newQuitWorld(t)
	w.quitWorks = true
	w.lockOnLeave = true
	err := d.Quit(w.folder)
	if err == nil {
		t.Fatal("a lock file left behind passed")
	}
	if !strings.Contains(err.Error(), "SingletonLock") {
		t.Errorf("the error does not name the lock file: %v", err)
	}
	if !lockLeft(w.folder) {
		t.Error("the proof removed the lock file; it must never tidy up for the product")
	}
}

func TestQuitFallsBackToSigtermAndLogsIt(t *testing.T) {
	w, d, log := newQuitWorld(t)
	w.termWorks = true
	if err := d.Quit(w.folder); err != nil {
		t.Fatal(err)
	}
	if len(w.signalled) != 1 || w.signalled[0] != 41 {
		t.Errorf("signalled %v, want only 41", w.signalled)
	}
	if !strings.Contains(log.String(), "falling back to SIGTERM") {
		t.Errorf("the fallback was not logged: %q", log.String())
	}
}

func TestQuitFallbackThatLeavesTheLockIsAnError(t *testing.T) {
	w, d, log := newQuitWorld(t)
	w.termWorks = true
	w.lockOnLeave = true
	err := d.Quit(w.folder)
	if err == nil || !strings.Contains(err.Error(), "SingletonLock") {
		t.Fatalf("want an error naming the lock file, got %v", err)
	}
	if !strings.Contains(log.String(), "falling back") || !lockLeft(w.folder) {
		t.Error("fallback not logged or lock file removed")
	}
}

func TestQuitProcessThatNeverGoesIsAnError(t *testing.T) {
	w, d, _ := newQuitWorld(t)
	if err := d.Quit(w.folder); err == nil {
		t.Fatal("a process that never went passed")
	}
}

func TestQuitNothingRunningAndNoLockIsFine(t *testing.T) {
	w, d, _ := newQuitWorld(t)
	w.alive = false
	_ = os.Remove(filepath.Join(w.folder, "SingletonLock"))
	if err := d.Quit(w.folder); err != nil || len(w.asked) != 0 {
		t.Errorf("err %v asked %v", err, w.asked)
	}
}

// The normal quit must not call `terminate` as a function: JavaScript for Automation runs a method with no arguments when
// the property is read, so `app.terminate()` throws "app.terminate is not a function" after the request was sent.
func TestTerminateScriptReadsTerminateAsAProperty(t *testing.T) {
	if strings.Contains(terminateScript, "terminate()") {
		t.Errorf("the script calls terminate as a function:\n%s", terminateScript)
	}
	if !strings.Contains(terminateScript, "if (!app.terminate) {") {
		t.Errorf("the script no longer asks the application to quit and checks the answer:\n%s", terminateScript)
	}
}
