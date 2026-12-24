//go:build unix

package hatsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockAfterFlock is a test seam, nil in production: it runs once the lock is held and
// before the folder that was locked is compared with the folder the path names now.
var lockAfterFlock func(dir string)

// LockInstallRecord is LockInstallRecordUntil with the usual wait, InstallRecordLockWait.
func LockInstallRecord(recPath string) (func(), error) {
	return LockInstallRecordUntil(recPath, time.Now().Add(InstallRecordLockWait))
}

// LockInstallRecordUntil takes an exclusive advisory lock on the folder that holds the
// install record (the configuration's folder) and returns the function that releases
// it, waiting no later than deadline (one attempt is always made). Every command that
// reads the record in order to change it, and the folders and markers it describes,
// holds this lock from before it reads the record until after it has written it: apply,
// uninstall and remove. Two such commands started at the same moment therefore run one
// after the other, and neither can write a record that lacks what the other made.
//
// The lock is on an open file description of the folder, not on a lock file: the system
// drops it when the process ends however it ends (a killed holder leaves nothing behind),
// no file is made or has to be deleted, and two holders in one process exclude each other
// too. When the deadline passes it returns an error that satisfies
// errors.Is(err, ErrInstallRecordLocked). After the lock is held the folder that was
// opened is compared with the folder the path names now; if it was moved away and made
// again while this command waited, the lock is let go and taken on the new one.
//
// Lock order: this lock is taken first and held across everything else a command does.
// The editor's lock (hatsedit) is on the same folder and is released before an add
// goes on to apply, so the two never nest. The adoption lock of browser.lockAdoption is
// on a hat folder and is taken only by a launch that adopts one; apply and remove switch
// adoption off, and no command holds the adoption lock while waiting for this one.
func LockInstallRecordUntil(recPath string, deadline time.Time) (func(), error) {
	dir := filepath.Dir(recPath)
	for {
		d, err := os.Open(dir)
		if err != nil {
			if os.IsPermission(err) {
				return nil, fmt.Errorf("the folder %s cannot be opened for locking (it may allow writing but not listing); give yourself read permission on it: %w", dir, err)
			}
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
				return nil, fmt.Errorf("%w; try again in a moment", ErrInstallRecordLocked)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			d.Close()
			if err == syscall.ENOTSUP || err == syscall.ENOLCK || err == syscall.EOPNOTSUPP {
				return nil, fmt.Errorf("%w: the folder %s is on a file system without file locking (%v)", ErrInstallRecordLocked, dir, err)
			}
			return nil, err
		}
		if lockAfterFlock != nil {
			lockAfterFlock(dir)
		}
		// The folder this lock is on must still be the folder the path names.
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
			return nil, fmt.Errorf("%w; the folder kept changing; try again in a moment", ErrInstallRecordLocked)
		}
	}
}
