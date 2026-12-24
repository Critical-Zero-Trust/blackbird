//go:build !unix

package browser

// accessExecute has no effective-access check on this platform; the mode-bit
// check in checkExecutableFile stands alone.
func accessExecute(string) error { return nil }
