//go:build unix

package hatsedit

import (
	"os"
	"syscall"
	"time"
)

// lockWait bounds how long an edit waits for another editor, or for an apply that holds
// the same folder (hatsconfig.LockInstallRecord); a variable so a test
// can shorten it.
var lockWait = 30 * time.Second

// lockDir takes an exclusive advisory lock on the folder dir and returns the function
// that releases it. The lock lives on an open file description, so the system drops
// it when the process dies, and two editors in one process exclude each other too.
// The folder itself is locked, so no lock file is left behind.
func lockDir(dir string) (func(), error) { return lockDirUntil(dir, time.Now().Add(lockWait)) }

// lockDirUntil is lockDir with a deadline of the caller's.
func lockDirUntil(dir string, deadline time.Time) (func(), error) {
	for {
		d, err := os.Open(dir)
		if err != nil {
			return nil, err
		}
		for {
			err = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
			if err == syscall.EINTR {
				continue
			}
			if err != syscall.EWOULDBLOCK {
				break
			}
			if !time.Now().Before(deadline) {
				d.Close()
				return nil, errf(ErrLocked, "another process is editing the configuration; try again in a moment")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			d.Close()
			return nil, err
		}
		// The folder that was locked must still be the folder the path names; if it was
		// moved away and made again while this editor waited, take the new one.
		a, e1 := d.Stat()
		b, e2 := os.Stat(dir)
		if e1 == nil && e2 == nil && os.SameFile(a, b) {
			return func() {
				syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
				d.Close()
			}, nil
		}
		syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
		d.Close()
		if !time.Now().Before(deadline) {
			return nil, errf(ErrLocked, "another process is editing the configuration; try again in a moment")
		}
	}
}
