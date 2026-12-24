//go:build darwin

package hatsedit

import (
	"os"
	"syscall"
	"unsafe"
)

// sysRenameatx is SYS_renameatx_np (bsd/kern/syscalls.master); renameSwap is RENAME_SWAP
// (sys/stdio.h); sysClonefileat is SYS_clonefileat. They are called with the raw number
// through syscall.Syscall6, as internal/browser does for RENAME_EXCL (no cgo).
const (
	sysRenameatx   = 488
	renameSwap     = 0x2
	sysClonefileat = 462
	cloneNoFollow  = 0x1
	cloneACL       = 0x4
)

// atFDCWD is AT_FDCWD (-2 on darwin).
const atFDCWD = ^uintptr(1)

// swapPaths atomically exchanges the two entries a and b (same folder, absolute paths).
// errSwapUnsupported means this file system has no such operation.
func swapPaths(a, b string) error {
	pa, err := syscall.BytePtrFromString(a)
	if err != nil {
		return err
	}
	pb, err := syscall.BytePtrFromString(b)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(sysRenameatx, atFDCWD, uintptr(unsafe.Pointer(pa)), atFDCWD, uintptr(unsafe.Pointer(pb)), renameSwap, 0)
	switch e {
	case 0:
		return nil
	case syscall.ENOTSUP, syscall.EINVAL, syscall.ENOSYS:
		return errSwapUnsupported
	}
	return &os.LinkError{Op: "renameatx_np(RENAME_SWAP)", Old: a, New: b, Err: e}
}

// cloneFile makes dst a copy-on-write clone of src: same mode, owner, group, ACL and
// extended attributes. dst must not exist.
func cloneFile(src, dst string) error {
	ps, err := syscall.BytePtrFromString(src)
	if err != nil {
		return err
	}
	pd, err := syscall.BytePtrFromString(dst)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(sysClonefileat, atFDCWD, uintptr(unsafe.Pointer(ps)), atFDCWD, uintptr(unsafe.Pointer(pd)), cloneNoFollow|cloneACL, 0)
	if e == 0 {
		return nil
	}
	if e == syscall.ENOTSUP || e == syscall.ENOSYS {
		return errCloneUnavailable
	}
	return &os.LinkError{Op: "clonefileat", Old: src, New: dst, Err: e}
}
