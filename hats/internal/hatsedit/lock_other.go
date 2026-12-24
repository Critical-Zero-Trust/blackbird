//go:build !unix

package hatsedit

import "time"

// lockDir is not available here: editing is refused rather than done without a lock.
func lockDir(dir string) (func(), error) {
	return nil, errf(ErrLocked, "editing the configuration needs file locking, which this system does not provide")
}

func lockDirUntil(dir string, _ time.Time) (func(), error) { return lockDir(dir) }
