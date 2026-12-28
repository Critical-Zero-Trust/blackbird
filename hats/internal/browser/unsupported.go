package browser

import "errors"

// On a system with no rename that refuses to replace, or no way to remove a folder only
// if it is an empty directory relative to an open parent handle, the operation does
// nothing and returns one of these errors. macOS and Linux on amd64 and arm64 have both
// operations; renameexcl_other.go and rmdirat_other.go return these on other systems.
// The text lives here, built on every system, so that a test on macOS reads it too.
var (
	errNoRenameNoReplace = errors.New("a rename that never replaces is not supported on this platform")
	errNoRemoveDirAt     = errors.New("removing a folder through a parent handle is not supported on this platform; folder kept")
)
