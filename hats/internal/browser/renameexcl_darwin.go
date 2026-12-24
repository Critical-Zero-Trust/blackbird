//go:build darwin

package browser

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// sysRenameatx is SYS_renameatx_np on darwin (bsd/kern/syscalls.master); renameExcl is
// RENAME_EXCL (sys/stdio.h): fail with EEXIST instead of replacing the target.
const (
	sysRenameatx = 488
	renameExcl   = 0x4
)

// renameNoReplace renames the entry from of dir to to (both single names in dir),
// and fails with EEXIST if to exists: it never replaces anything. It is renameatx_np
// with RENAME_EXCL, called through syscall.Syscall6 with the raw number, as measured
// to work here (the unlinkat call needs libSystem; this one does not).
func renameNoReplace(dir *os.Root, from, to string) error {
	if err := checkRenameName(from); err != nil {
		return err
	}
	if err := checkRenameName(to); err != nil {
		return err
	}
	d, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	pf, err := syscall.BytePtrFromString(from)
	if err != nil {
		return err
	}
	pt, err := syscall.BytePtrFromString(to)
	if err != nil {
		return err
	}
	fd := d.Fd()
	_, _, e := syscall.Syscall6(sysRenameatx, fd, uintptr(unsafe.Pointer(pf)), fd, uintptr(unsafe.Pointer(pt)), renameExcl, 0)
	runtime.KeepAlive(d)
	if e != 0 {
		return &os.LinkError{Op: "renameatx_np(RENAME_EXCL)", Old: from, New: to, Err: e}
	}
	return nil
}
