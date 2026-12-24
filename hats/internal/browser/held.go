package browser

// held.go — the one answer to "may a browser hold this profile folder right now?".
// Launch (throwaway emptying), ReapThrowaway, the marker flush and hat removal all
// ask it. The process table's text cannot carry the answer alone (ps escapes
// non-ASCII bytes, a value may be spelled with dot segments or a link, and where a
// value ends is unclear), so the folder is HELD if ANY of these says so:
//  1. Chrome's own lock: the folder's SingletonLock symbolic link names a live pid.
//  2. The process table text, by profileTextHeld.
//  3. The folder's identity: a --user-data-dir value that is the same file.
//  4. The process table cannot be read.
// A wrong "held" only delays work; a wrong "not held" destroys a live session, so
// every doubt answers held.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Reasons profileHeld gives, as printed in the notice launch raises.
const (
	heldNot        = ""
	heldRunning    = "a browser is running on this hat"
	heldLockOdd    = "the lock file in the folder could not be read or understood, so a running browser cannot be ruled out"
	heldUnclear    = "a browser may be running on this hat; the process table's spelling of the folder is unclear"
	heldUnreadable = "the process table could not be read, so a running browser cannot be ruled out"
)

// userDataFlag is matched without its leading dashes so that "-user-data-dir=" (the
// single-dash form Chrome also takes) and "--user-data-dir=" both match.
const userDataFlag = "-user-data-dir="

// profileHeld answers for dir, reading the process table once. The reason is "" when
// the folder is not held.
func profileHeld(dir string) (bool, string) { return profileHeldIn(dir, nil) }

// profileHeldIn is profileHeld plus, when pinned is not nil, the identity of a folder
// the caller holds open (so a name swapped since is still caught).
func profileHeldIn(dir string, pinned os.FileInfo) (bool, string) {
	if dir == "" {
		return true, heldUnclear
	}
	if h, why := lockHeldAt(dir); h {
		return true, why
	}
	out, err := psCommandLines()
	if err != nil {
		return true, heldUnreadable
	}
	if lvl := textHeldLevel(out, dir); lvl == textRunning {
		return true, heldRunning
	} else if lvl == textUnclear {
		return true, heldUnclear
	}
	want := pinned
	if want == nil {
		if fi, err := os.Stat(dir); err == nil {
			want = fi
		}
	}
	if want != nil && aliasHeldIn(out, want) {
		return true, heldRunning
	}
	return false, heldNot
}

// lockHeldAt reads Chrome's SingletonLock in dir without following it (see lockState).
func lockHeldAt(dir string) (bool, string) {
	fi, err := os.Lstat(filepath.Join(dir, "SingletonLock"))
	return lockState(fi, err, func() (string, error) { return os.Readlink(filepath.Join(dir, "SingletonLock")) })
}

// lockHeldIn is lockHeldAt through a handle on the folder (no path is followed).
func lockHeldIn(ph *os.Root) (bool, string) {
	fi, err := ph.Lstat("SingletonLock")
	return lockState(fi, err, func() (string, error) { return ph.Readlink("SingletonLock") })
}

// lockState judges Chrome's lock. Chrome makes it a symbolic link whose text ends in
// "-<pid>". Held when that process exists (signal 0 answers nil or EPERM; the reason
// says what was seen: a running process, which may or may not be the browser, as ids
// are reused), when the link is there but cannot be read or parsed, or when it cannot
// be looked at for a reason other than "not there". Not there, a plain file (Chrome
// never makes one), or a gone process: says nothing. Host names in the text are not
// compared (macOS changes them).
func lockState(fi os.FileInfo, err error, readlink func() (string, error)) (bool, string) {
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, heldNot
		}
		return true, heldLockOdd
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return false, heldNot
	}
	target, err := readlink()
	if err != nil {
		return true, heldLockOdd
	}
	i := strings.LastIndexByte(target, '-')
	if i < 0 {
		return true, heldLockOdd
	}
	pid, err := strconv.Atoi(target[i+1:])
	if err != nil || pid <= 0 || pid > 1<<31-1 {
		return true, heldLockOdd
	}
	if err := syscall.Kill(pid, 0); err == nil || errors.Is(err, syscall.EPERM) {
		return true, "the lock file in the folder names a running process (id " + strconv.Itoa(pid) + "), most likely the browser"
	}
	return false, heldNot
}

// maxFlagTail bounds the work on one command line: the text after a flag that is
// longer than this counts as held without being scanned (the scan is quadratic).
const maxFlagTail = 16 << 10

// errHeldAfterRename is the refusal of the check made after a folder was set aside for
// deletion: a browser started in the instant between the first check and the rename.
var errHeldAfterRename = errors.New("is held by a running browser")

// heldAfterRename is the check Launch, reap and the purge make on the folder they set
// aside, before emptying it: the lock through the open handle, and the process table
// for the folder's old name through held (the guard of the caller). Nil: held == launchProfileInUse.
func heldAfterRename(oldDir string, ph *os.Root, held func(string) (bool, string)) error {
	if held == nil {
		held = launchProfileInUse
	}
	if h, why := lockHeldIn(ph); h {
		return fmt.Errorf("%w (%s)", errHeldAfterRename, why)
	}
	if h, why := held(oldDir); h {
		return fmt.Errorf("%w (%s)", errHeldAfterRename, why)
	}
	return nil
}

const (
	textNone = iota
	textUnclear
	textRunning
)

// nameContinues reports whether b can only be a further character of a folder name:
// a byte that proves the text before it was not the whole name. Anything else (end
// of line, space, slash, quote, control character, any punctuation a shell or a
// following argument might put after a path) leaves the value's end open, so the
// folder counts as held.
func nameContinues(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	case b == '_', b == '-', b == '.', b == '+', b == '@':
		return true
	}
	return b >= 0x80
}

// profileTextHeld is the text rule as a bool (see textHeldLevel).
func profileTextHeld(out, dir string) bool { return textHeldLevel(out, dir) != textNone }

// textHeldLevel judges the process table text out against dir. The folder is held
// (textRunning when the value plainly ends at it, textUnclear when it might) if, for
// any flag occurrence (an optional quote may open the value; text is case folded):
//   - the value starts with the cleaned dir and the next byte is not one that
//     nameContinues (so scratch2 is not scratch, but "scratch 2", "scratch/", "scratch/."
//     and a line that ends there are held);
//   - a candidate value (every prefix ending at a space, and the whole rest) has dot
//     segments or doubled slashes and cleans to dir or below it, or is relative with
//     dot segments;
//   - dir has a byte outside printable ASCII, a backslash or a caret (ps prints those
//     escaped, in a spelling that is not known) and the value starts with the part of
//     dir before the first such byte;
//   - the line ends inside the last component of dir (a cut-off table).
//
// dir with a control character (0x00-0x1f, 0x7f), or empty, is held. dir is cleaned first, so a
// configured trailing slash does not hide a match.
func textHeldLevel(out, dir string) int {
	if dir == "" {
		return textUnclear
	}
	if filepath.IsAbs(dir) {
		dir = filepath.Clean(dir)
	}
	for i := 0; i < len(dir); i++ {
		if dir[i] < 0x20 || dir[i] == 0x7f {
			return textUnclear // a line-based table cannot show it whole
		}
	}
	want := strings.ToLower(dir)
	bad := -1
	// The first byte ps may print escaped is looked for in the ORIGINAL text: lower-casing
	// turns some letters (U+0130, U+212A) into plain ASCII ones.
	for i := 0; i < len(dir); i++ {
		if c := dir[i]; c < 0x20 || c > 0x7e || c == '\\' || c == '^' {
			bad = i
			break
		}
	}
	cut := strings.LastIndexByte(want, '/') + 1 // start of the last component
	level := textNone
	raise := func(l int) {
		if l > level {
			level = l
		}
	}
	for _, line := range strings.Split(strings.ToLower(out), "\n") {
		rest := line
		for {
			i := strings.Index(rest, userDataFlag)
			if i < 0 {
				break
			}
			rest = rest[i+len(userDataFlag):]
			if len(rest) > maxFlagTail {
				raise(textUnclear) // too long to judge
				continue
			}
			val := rest
			if val != "" && (val[0] == '"' || val[0] == '\'') {
				val = val[1:]
			}
			if bad >= 0 {
				if bad == 0 || strings.HasPrefix(val, strings.ToLower(dir[:bad])) {
					raise(textUnclear)
				}
			}
			if strings.HasPrefix(val, want) {
				after := val[len(want):]
				switch {
				case after == "" || after[0] == '"' || after[0] == '\'' || strings.HasPrefix(after, " -"):
					raise(textRunning)
				case !nameContinues(after[0]):
					raise(textUnclear)
				}
			} else if len(val) > cut && strings.HasPrefix(want, val) {
				raise(textUnclear) // the line ends inside the last component
			}
			if dotCandidateHeld(val, want) {
				raise(textUnclear)
			}
		}
	}
	return level
}

// dotCandidateHeld reports whether some candidate value in val (every prefix ending
// at a space, and the whole of val) is spelled with dot segments or doubled slashes
// and, once cleaned, names want (the same end rule as the plain value), or is a relative value with dot segments.
func dotCandidateHeld(val, want string) bool {
	dotty := func(c string) bool {
		return strings.Contains(c, "/./") || strings.Contains(c, "/../") || strings.Contains(c, "//") ||
			strings.HasSuffix(c, "/.") || strings.HasSuffix(c, "/..")
	}
	judge := func(c string) bool {
		c = strings.TrimRight(c, `"'`)
		if filepath.IsAbs(c) {
			if !dotty(c) {
				return false
			}
			cl := filepath.Clean(c)
			return strings.HasPrefix(cl, want) && (len(cl) == len(want) || !nameContinues(cl[len(want)]))
		}
		return c == "." || c == ".." || strings.HasPrefix(c, "./") || strings.HasPrefix(c, "../") ||
			strings.Contains(c, "/./") || strings.Contains(c, "/../") || strings.HasSuffix(c, "/.") || strings.HasSuffix(c, "/..")
	}
	for j := 0; j < len(val); j++ {
		if val[j] == ' ' && judge(val[:j]) {
			return true
		}
	}
	return judge(val)
}
