//go:build !darwin && !linux

package hats

import "os"

// fileIsTerminal has no device query on this system; the caller has already required
// a character device.
func fileIsTerminal(*os.File) bool { return true }
