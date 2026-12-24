//go:build unix

package hatsedit

import (
	"os"
	"syscall"
)

// linkCount is the number of names the file has.
func linkCount(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

// copyGroup gives f the group of the original; false if it cannot be done.
func copyGroup(f *os.File, fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	cur, err := f.Stat()
	if err == nil {
		if cs, ok := cur.Sys().(*syscall.Stat_t); ok && cs.Gid == st.Gid {
			return true
		}
	}
	return f.Chown(-1, int(st.Gid)) == nil
}

// foreignOwner reports whether the file belongs to another account than the one running:
// a replacement file would belong to this account.
func foreignOwner(fi os.FileInfo) bool {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid) != os.Geteuid()
	}
	return false
}
