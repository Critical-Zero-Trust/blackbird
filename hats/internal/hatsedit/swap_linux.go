//go:build linux && (amd64 || arm64)

package hatsedit

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const renameExchange = 2

func sysRenameat2() uintptr {
	if runtime.GOARCH == "arm64" {
		return 276
	}
	return 316
}

// atFDCWD is AT_FDCWD (-100 on linux).
const atFDCWD = ^uintptr(99)

// swapPaths atomically exchanges the two entries a and b (renameat2 with RENAME_EXCHANGE).
func swapPaths(a, b string) error {
	pa, err := syscall.BytePtrFromString(a)
	if err != nil {
		return err
	}
	pb, err := syscall.BytePtrFromString(b)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(sysRenameat2(), atFDCWD, uintptr(unsafe.Pointer(pa)), atFDCWD, uintptr(unsafe.Pointer(pb)), renameExchange, 0)
	switch e {
	case 0:
		return nil
	case syscall.ENOSYS, syscall.EINVAL, syscall.ENOTSUP:
		return errSwapUnsupported
	}
	return &os.LinkError{Op: "renameat2(RENAME_EXCHANGE)", Old: a, New: b, Err: e}
}

// cloneFile: not available here; the caller copies the group and mode itself.
func cloneFile(src, dst string) error { return errCloneUnavailable }
