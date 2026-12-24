//go:build !linux && !darwin

package browser

import (
	"errors"
	"os"
)

// removeDirAt: this platform offers no way here to remove a folder only if it is an
// empty directory relative to an open parent handle. The folder is kept (the caller
// reports it); nothing narrower is used.
func removeDirAt(h *os.Root, name string) error {
	return errors.New("removing a folder through a parent handle is not supported on this platform; folder kept")
}
