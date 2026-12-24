//go:build unix

package browser

import "syscall"

// accessExecute checks effective execute permission for the current user.
func accessExecute(path string) error {
	return syscall.Access(path, 1)
}
