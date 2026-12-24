//go:build linux

package browser

import (
	"syscall"
	"unsafe"
)

// atRemoveDir is AT_REMOVEDIR on linux; the syscall package's own Unlinkat passes no flag.
const atRemoveDir = 0x200

func unlinkatDir(dirfd int, name string) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(dirfd), uintptr(unsafe.Pointer(p)), atRemoveDir)
	if e != 0 {
		return e
	}
	return nil
}
