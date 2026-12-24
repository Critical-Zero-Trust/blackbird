//go:build unix

package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// adoptLockWait bounds how long an adoption waits for another holder of the
// folder lock; it is a variable so a test can shorten it.
var adoptLockWait = 5 * time.Second

// lockAdoption takes an exclusive advisory lock on the directory dir of root rh and
// returns the function that releases it. The lock lives on an open file description,
// so it is dropped if the process dies.
func lockAdoption(rh *os.Root, dir string) (func(), error) {
	d, err := rh.Open(dir)
	if err != nil {
		return nil, err
	}
	shown := filepath.Join(rh.Name(), dir)
	deadline := time.Now().Add(adoptLockWait)
	for {
		err = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == syscall.EINTR {
			continue
		}
		if err != syscall.EWOULDBLOCK {
			break
		}
		if !time.Now().Before(deadline) {
			err = fmt.Errorf("folder %s is locked by another process; close it and run the adoption again", shown)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
		d.Close()
	}, nil
}
