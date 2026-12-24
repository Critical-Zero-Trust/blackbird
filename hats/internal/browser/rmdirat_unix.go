//go:build linux || darwin

package browser

import (
	"errors"
	"os"
	"runtime"
	"strings"
)

// removeDirAt removes the entry name of the folder h is open on, and removes it ONLY
// if it is an empty directory: it is unlinkat(fd, name, AT_REMOVEDIR) on h's own
// descriptor (see rmdirat_linux.go and rmdirat_darwin.go for how each platform
// reaches that call), which the kernel answers with ENOTDIR for a file or a link
// (neither is touched) and ENOTEMPTY for a folder that holds anything. name must be
// one path element. It never follows a link and never reaches a path outside h.
func removeDirAt(h *os.Root, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return errors.New("not a single folder name")
	}
	d, err := h.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	err = unlinkatDir(int(d.Fd()), name)
	runtime.KeepAlive(d)
	if err != nil {
		return &os.PathError{Op: "unlinkat(AT_REMOVEDIR)", Path: name, Err: err}
	}
	return nil
}
