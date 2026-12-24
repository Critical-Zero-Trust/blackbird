//go:build !unix

package hatsconfig

import (
	"fmt"
	"time"
)

// LockInstallRecord is not available here: the commands that change the install record
// are refused rather than run without a lock.
func LockInstallRecord(string) (func(), error) {
	return nil, fmt.Errorf("%w: this system has no file locking", ErrInstallRecordLocked)
}

// LockInstallRecordUntil is not available here either.
func LockInstallRecordUntil(string, time.Time) (func(), error) { return LockInstallRecord("") }
