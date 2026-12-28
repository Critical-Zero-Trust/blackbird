package browser

import (
	"strings"
	"testing"
)

// The two messages for a system without the operation say what is not supported and,
// for the folder, that it is kept. This test runs on every system; the files
// unsupported_*_other_test.go check that the functions return them where they apply.
// Control: a message without the words the check looks for fails it.
func TestUnsupportedOperationMessages(t *testing.T) {
	check := func(msg string, words ...string) bool {
		for _, w := range words {
			if !strings.Contains(msg, w) {
				return false
			}
		}
		return true
	}
	if got := errNoRenameNoReplace.Error(); got != "a rename that never replaces is not supported on this platform" {
		t.Errorf("rename message = %q", got)
	}
	if got := errNoRemoveDirAt.Error(); got != "removing a folder through a parent handle is not supported on this platform; folder kept" {
		t.Errorf("folder message = %q", got)
	}
	if !check(errNoRemoveDirAt.Error(), "not supported", "folder kept") || !check(errNoRenameNoReplace.Error(), "not supported", "never replaces") {
		t.Error("a message lacks the words that say what happened")
	}
	if check("removing a folder failed", "not supported", "folder kept") {
		t.Fatal("control: the word check passes a message that says neither thing")
	}
}
