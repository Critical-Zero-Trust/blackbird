//go:build darwin

package browser

import _ "unsafe" // for linkname

// atRemoveDir is AT_REMOVEDIR on darwin (sys/fcntl.h).
const atRemoveDir = 0x80

// The syscall package has no exported unlinkat on darwin, and darwin refuses a raw
// system-call number (SIGSYS, measured), so the call goes through libSystem's
// unlinkat as the syscall package itself reaches it. syscall/linkname_darwin.go marks
// unlinkat for exactly this kind of use; a Go release that drops it fails to link
// here, loudly, rather than silently losing the guarantee.
//
//go:linkname unlinkat syscall.unlinkat
func unlinkat(dirfd int, path string, flags int) error

func unlinkatDir(dirfd int, name string) error { return unlinkat(dirfd, name, atRemoveDir) }
