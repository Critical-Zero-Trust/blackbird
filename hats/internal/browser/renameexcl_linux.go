//go:build linux && (amd64 || arm64)

package browser

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// renameNoReplaceFlag is RENAME_NOREPLACE (linux/fs.h).
const renameNoReplaceFlag = 1

// sysRenameat2 is the renameat2 number for the two shipped architectures (the syscall
// package has the constant only for arm64).
func sysRenameat2() uintptr {
	if runtime.GOARCH == "arm64" {
		return 276
	}
	return 316
}

// renameNoReplace renames the entry from of dir to to (single names in dir) and fails
// with EEXIST if to exists: renameat2 with RENAME_NOREPLACE. It never replaces anything.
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
	_, _, e := syscall.Syscall6(sysRenameat2(), fd, uintptr(unsafe.Pointer(pf)), fd, uintptr(unsafe.Pointer(pt)), renameNoReplaceFlag, 0)
	runtime.KeepAlive(d)
	if e != 0 {
		return &os.LinkError{Op: "renameat2(RENAME_NOREPLACE)", Old: from, New: to, Err: e}
	}
	return nil
}
