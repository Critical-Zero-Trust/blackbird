//go:build !darwin

package browser

import "os"

// fileImmutable: only macOS has uchg; elsewhere the flag is assumed set, as before.
func fileImmutable(os.FileInfo) bool { return true }

// fileFlags: only macOS has file flags.
func fileFlags(os.FileInfo) uint32 { return 0 }

// fchflags: only macOS has file flags, so there is nothing to set.
func fchflags(*os.File, uint32) error { return nil }
