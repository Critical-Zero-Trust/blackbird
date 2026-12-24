//go:build !unix

package hatsedit

import "os"

func linkCount(fi os.FileInfo) uint64           { return 1 }
func copyGroup(f *os.File, fi os.FileInfo) bool { return true }
func foreignOwner(fi os.FileInfo) bool          { return false }
