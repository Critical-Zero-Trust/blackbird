//go:build !unix

package browser

// lockPolicyDir: the policy file exists only on macOS; elsewhere there is nothing to lock.
func lockPolicyDir(string) (func(), error) { return func() {}, nil }
