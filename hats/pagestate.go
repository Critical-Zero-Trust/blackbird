package hats

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsedit"
)

// What this file does is look: it lists this user's processes and folders in the
// temporary folder and names what it finds. It stops nothing and removes nothing.

// psLines lists this user's processes, one "pid command" line each.
func defaultPsLines() ([]string, error) {
	out, err := exec.Command("/bin/ps", "-x", "-o", "pid=,command=").Output()
	if err != nil {
		return nil, err
	}
	return strings.Split(string(out), "\n"), nil
}

// pageLineRe is the exact structure of a page process's command line: any program path
// (spaces allowed) whose last element is blackbird, then `hats serve-page --config PATH`.
var pageLineRe = regexp.MustCompile(`^\s*([0-9]+)\s+(?:.*/)?blackbird\s+hats\s+serve-page\s+--config\s+(.+?)\s*$`)

// runningPages returns the process ids of this user's hats page processes for the
// configuration at cfg, and whether that is known: when ps cannot be read it is not.
func (a *app) runningPages(cfg string) (pids []int, known bool) {
	ps := a.psFn
	if ps == nil {
		ps = defaultPsLines
	}
	lines, err := ps()
	if err != nil {
		return nil, false
	}
	// The page's process was started with an absolute path, whatever form the user wrote.
	if abs, aerr := filepath.Abs(cfg); aerr == nil && cfg != "" {
		cfg = abs
	}
	return pagePids(lines, os.Getpid(), cfg), true
}

// pagePids picks the page processes out of process lines ("pid command"). A cfg that is
// not empty keeps only the pages that serve that configuration.
func pagePids(lines []string, self int, cfg string) []int {
	var pids []int
	for _, ln := range lines {
		m := pageLineRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		pid, err := strconv.Atoi(m[1])
		if err != nil || pid == self {
			continue
		}
		if cfg != "" && filepath.Clean(m[2]) != filepath.Clean(cfg) {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}

// pidList is for people: "pid 1001, pid 1002".
func pidList(p []int) string {
	var s []string
	for _, n := range p {
		s = append(s, fmt.Sprintf("pid %d", n))
	}
	return strings.Join(s, ", ")
}

// killCommand is the command that stops these pages now: `kill 1001 1002`.
func killCommand(p []int) string {
	s := []string{"kill"}
	for _, n := range p {
		s = append(s, strconv.Itoa(n))
	}
	return strings.Join(s, " ")
}

// pageRunningText says whether a hats page is running, for status.
func (a *app) pageRunningText(cfg string) string {
	p, known := a.runningPages(cfg)
	switch {
	case !known:
		return "not known (the process list could not be read)"
	case len(p) == 0:
		return "none running"
	}
	return fmt.Sprintf("%d running (%s); each stops 15 minutes after its last page tab is closed (an open tab counts as use), after 12 hours at the latest, or after 2 minutes if the browser never opened it", len(p), pidList(p))
}

var openerFolderRe = regexp.MustCompile(`^bbhats-[0-9]{1,20}$`)

// openerFolders returns how many folders of the names the hats page's opener files use
// are in the user's temporary folder and belong to this user. They are removed by the
// page when its ticket is used or it stops, and by the next start after ten minutes.
func openerFolders() int {
	tmp := os.TempDir()
	ents, err := os.ReadDir(tmp)
	if err != nil {
		return 0
	}
	uid := os.Getuid()
	n := 0
	for _, e := range ents {
		if !openerFolderRe.MatchString(e.Name()) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(tmp, e.Name()))
		if err != nil || !fi.IsDir() {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid {
			n++
		}
	}
	return n
}

// pageNotes is doctor's section on the hats page and the editing of the configuration.
// Nothing in it changes the exit code.
func (a *app) pageNotes(path string) []seenItem {
	var out []seenItem
	if p, known := a.runningPages(path); !known {
		out = append(out, seenItem{"page", proveNotChecked, "not known: the process list could not be read", 0})
	} else if len(p) > 0 {
		out = append(out, seenItem{"page", doctorSeen, fmt.Sprintf("%d hats page(s) running (%s); each stops 15 minutes after its last page tab is closed (an open tab counts as use), after 12 hours at the latest, or after 2 minutes if the browser never opened it", len(p), pidList(p)), 0})
	} else {
		out = append(out, seenItem{"page", doctorSeen, "no hats page is running", 0})
	}
	if n := openerFolders(); n > 0 {
		out = append(out, seenItem{"page-opener", doctorSeen, fmt.Sprintf("%d folder(s) named bbhats-<number> in the temporary folder hold an opener file of a hats page; a running page removes its own, and the next page start removes ones older than ten minutes; nothing here was removed", n), 0})
	} else {
		out = append(out, seenItem{"page-opener", doctorSeen, "no opener folder of a hats page is left in the temporary folder", 0})
	}
	if left := hatsedit.Leftovers(path); len(left) > 0 {
		names := make([]string, len(left))
		for i, l := range left {
			names[i] = filepath.Base(l)
		}
		if len(names) > 5 {
			names = append(names[:5], "...")
		}
		out = append(out, seenItem{"edit-files", doctorSeen, "files beside the configuration may be left by an interrupted edit or may be a version kept aside: " + strings.Join(names, ", ") + ". None was touched. One can hold another program's save of your configuration, so compare each with the configuration before you delete it", 0})
	} else {
		out = append(out, seenItem{"edit-files", doctorSeen, "no file of an interrupted edit is beside the configuration", 0})
	}
	return out
}
