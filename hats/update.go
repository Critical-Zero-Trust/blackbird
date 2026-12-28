package hats

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// updateScriptName is the update script that ./install.sh puts next to the program. `blackbird hats update` runs it and
// does nothing else: the download, the checks of the release and the install are the script's. This program keeps
// its promise to contact nothing; the script is the only part of blackbird that contacts GitHub.
const updateScriptName = "blackbird-update.sh"

// updateShell runs the script.
const updateShell = "/bin/sh"

func (a *app) cmdUpdate(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintf(stderr, "blackbird hats update: unexpected argument %q\n\n%s", args[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats update: refusing to run as root: it replaces the program in your own account, and as root it would leave files you cannot change. Run it as your own user\n")
		return 1
	}
	exe, err := a.executablePath()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats update: cannot find where this program is: %v\n", err)
		return 1
	}
	if strings.Contains(exe, "/Cellar/") {
		fmt.Fprintf(stderr, "blackbird hats update: this program (%s) was installed by Homebrew. Update it with: brew update, then brew upgrade blackbird. Nothing was changed.\n", exe)
		return 1
	}
	script := filepath.Join(filepath.Dir(exe), updateScriptName)
	fi, err := os.Lstat(script)
	if err != nil || !fi.Mode().IsRegular() {
		fmt.Fprintf(stderr, "blackbird hats update: there is no update script next to this program (%s), so it was not installed by the ./install.sh of version 0.2 or later: it was built by hand, or installed by version 0.1.0, which installed no update script. To update, download the new release and run its ./install.sh, or build it again as you did before (the guide, section Update). After an install by ./install.sh, this command works for later releases. Nothing was changed.\n", script)
		return 1
	}
	cmd := exec.Command(updateShell, script)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 2 {
			return 2
		}
		if !errors.As(err, &ee) {
			fmt.Fprintf(stderr, "blackbird hats update: cannot run %s: %v\n", script, err)
		}
		return 1
	}
	return 0
}

// executablePath is this program's own file, with links resolved, so that a link on PATH to an installed program
// finds the update script next to the program itself.
func (a *app) executablePath() (string, error) {
	if a.exeFn != nil {
		return a.exeFn()
	}
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
