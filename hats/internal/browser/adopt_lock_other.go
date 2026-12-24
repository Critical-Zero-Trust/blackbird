//go:build !unix

package browser

import "os"

// lockAdoption has no advisory lock on this platform; the revalidation in
// adoptMarker narrows the window but does not close it.
func lockAdoption(*os.Root, string) (func(), error) { return func() {}, nil }
