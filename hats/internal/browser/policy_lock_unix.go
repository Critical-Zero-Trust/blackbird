//go:build unix

package browser

import (
	"fmt"
	"os"
	"syscall"
)

// lockPolicyDir takes the one lock of the machine-wide policy writers: an exclusive,
// non-blocking advisory lock on the folder that holds the policy file, so two runs of
// any writer or remover cannot interleave. A folder that does not exist
// has nothing to lock (nothing is installed). The lock is held until the returned
// function runs and is released by the system if the process dies.
func lockPolicyDir(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return func() {}, nil
		}
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, fmt.Errorf("another policy install or remove is running on %s; refusing, file unchanged", dir)
		}
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
