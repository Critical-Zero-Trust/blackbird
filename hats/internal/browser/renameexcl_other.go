//go:build !darwin && !(linux && (amd64 || arm64))

package browser

import (
	"errors"
	"os"
)

// renameNoReplace: this platform offers no rename that refuses to replace here. The
// caller leaves the refused item at its tombstone name and reports it; a plain rename
// is never used instead.
func renameNoReplace(dir *os.Root, from, to string) error {
	return errors.New("a rename that never replaces is not supported on this platform")
}
