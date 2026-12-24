//go:build darwin

package browser

import (
	"os"
	"syscall"
)

// fileImmutable reports the user immutable flag (uchg) of the file fi describes.
func fileImmutable(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return !ok || st.Flags&0x2 != 0 // UF_IMMUTABLE; unknown: assume set
}

// fileFlags returns the file flags of the file fi describes.
func fileFlags(fi os.FileInfo) uint32 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Flags
	}
	return 0
}

// fchflags sets the file flags of the open file f.
func fchflags(f *os.File, flags uint32) error {
	return syscall.Fchflags(int(f.Fd()), int(flags))
}
