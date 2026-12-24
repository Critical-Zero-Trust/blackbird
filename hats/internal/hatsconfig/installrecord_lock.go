package hatsconfig

import (
	"errors"
	"time"
)

// ErrInstallRecordLocked is returned by LockInstallRecord when another command holds the
// lock for longer than InstallRecordLockWait (or the system has no locking).
var ErrInstallRecordLocked = errors.New("another blackbird hats command is changing the install record")

// InstallRecordLockWait bounds how long a command waits for the install record lock; a
// variable so that a test can shorten it. Sixty commands started together queue up and
// each holds the lock for a few milliseconds, so the bound is generous.
var InstallRecordLockWait = 30 * time.Second
