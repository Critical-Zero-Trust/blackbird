//go:build unix

package browser

import "syscall"

// policyOpenFlags: never follow a link at the policy path, never block on a pipe.
const policyOpenFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
