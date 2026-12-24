//go:build !darwin

package hatsedit

import "os"

func lockedFlags(fi os.FileInfo) uint32               { return 0 }
func fileACL(path string) (has, deny bool, err error) { return false, false, nil }
