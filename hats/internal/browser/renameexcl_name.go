package browser

import (
	"fmt"
	"strings"
)

// checkRenameName requires a single path component: not empty, not "." or "..", no
// '/' (and no NUL). renameNoReplace goes through a raw system call on a directory
// descriptor, which, unlike os.Root, does not itself keep a path inside the folder.
func checkRenameName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("%q is not a single folder entry name", name)
	}
	return nil
}
