//go:build !darwin && !(linux && (amd64 || arm64))

package hatsedit

func swapPaths(a, b string) error     { return errSwapUnsupported }
func cloneFile(src, dst string) error { return errCloneUnavailable }
