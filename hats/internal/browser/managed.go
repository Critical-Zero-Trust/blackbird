package browser

// managed.go — ownership proof for the standalone (managed-root) path.
//
// When Config.ManagedRoot is set, a directory is deleted only if this code
// created it: the root carries a root marker, each profile directory carries a
// profile marker naming the hat and its class, and both are written by this code
// at creation time. A directory without its marker is never deleted. All
// comparisons against the home directory, its ancestors and system directories use
// file identity (os.SameFile), not path text, so a different letter case or Unicode
// form of the same directory is caught. Deletion goes through an os.Root handle so
// it cannot leave the verified root.
//
// With ManagedRoot empty none of this runs.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Marker file names (fixed). Mode 0600, written exclusively, never through a symlink.
const (
	RootMarkerName    = ".hats-root.json"
	ProfileMarkerName = ".hats-profile.json"
	markerTool        = "hats-managed"
	// markerVersion 2 carries the installation id of the writer. Version 1 (written
	// before the id existed) is read as "installation unknown" and is accepted only
	// under Owner.AdoptLegacy. Any other version is refused, never repaired.
	markerVersion       = 2
	legacyMarkerVersion = 1
	maxMarkerBytes      = 4096

	// ProfileDirPrefix is put in front of a hat's name to form its directory name under
	// a managed root, so the name can never coincide with a directory another program
	// creates in the same place (for example "Default" or "Profile 1").
	ProfileDirPrefix = "hat-"
)

// ManagedProfileDirName is the directory name of a hat under a managed root.
func ManagedProfileDirName(hat string) string { return ProfileDirPrefix + hat }

// Root states reported by ManagedRootState.
const (
	RootAbsent   = "absent"
	RootEmpty    = "empty"
	RootMarked   = "marked"
	RootUnmarked = "unmarked"
)

type marker struct {
	Tool         string `json:"tool"`
	Version      int    `json:"version"`
	Installation string `json:"installation,omitempty"`
	Kind         string `json:"kind"`
	Hat          string `json:"hat,omitempty"`
	Class        string `json:"class,omitempty"`
}

// Owner names the installation on whose behalf the package acts: it
// writes its ID into every marker it creates and acts only on markers that carry
// that ID. A root or profile marked by another installation is refused by launch,
// purge, reap and flush.
type Owner struct {
	// ID is 32 lowercase hexadecimal characters (see NewInstallationID). An empty
	// or malformed ID refuses every managed-root operation.
	ID string
	// AdoptLegacy accepts a version 1 marker (written before installation ids
	// existed) as this installation's own and upgrades it in place. Only the
	// explicit adoption step of a caller sets it; it is never the default.
	AdoptLegacy bool
}

// NewInstallationID returns a fresh random installation id.
func NewInstallationID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ValidInstallationID reports whether s has the form NewInstallationID produces.
func ValidInstallationID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (o Owner) check() error {
	if !ValidInstallationID(o.ID) {
		return errors.New("no valid installation id is configured; the profiles root cannot be checked, used or deleted from")
	}
	return nil
}

var (
	errForeignInstallation = errors.New("marked by another installation")
	errLegacyMarker        = errors.New("carries a version 1 marker (installation unknown); it is accepted only by the explicit adoption step (blackbird hats launch --adopt-legacy-markers)")
)

// managedRoot is an open profiles root together with the installation it was
// opened for, so that every marker read through it is judged against that id.
type managedRoot struct {
	*os.Root
	own Owner
}

// usersDir is the folder that holds every account's home folder. Paths under it
// are built from this constant, so the source holds no literal home-folder path.
const usersDir = "/Users"

// systemDirs may never be a managed root (compared by identity, equality only).
var systemDirs = []string{
	"/", usersDir, usersDir + "/Shared", "/Volumes", "/private", "/private/tmp", "/private/var",
	"/private/etc", "/tmp", "/var", "/Library", "/Applications", "/System", "/usr", "/opt",
	"/etc", "/bin", "/sbin", "/cores", "/dev", "/System/Volumes/Data",
}

// homeSubdirs (relative to home) may never be a managed root themselves, but a root
// may live inside them (the default root is under Library/Application Support).
var homeSubdirs = []string{"Library", "Library/Application Support", "Applications"}

// protectedHomeDirs (relative to home): a root may not be, be inside, or contain these.
var protectedHomeDirs = []string{
	"Library/Keychains", "Library/Containers", "Library/Group Containers",
	"Library/Mobile Documents", "Library/CloudStorage",
	"Desktop", "Documents", "Downloads", "Pictures", "Movies", "Music", "Public",
}

// browserDataDirs (relative to home): any browser's own data directory under Library.
// A root here could be filled by that browser later, so it is refused whether or not
// the directory exists yet.
var browserDataDirs = []string{
	"Library/Application Support/Google",
	"Library/Application Support/Chromium",
	"Library/Application Support/BraveSoftware",
	"Library/Application Support/Microsoft Edge",
	"Library/Application Support/Arc",
	"Library/Application Support/Vivaldi",
	"Library/Application Support/Opera",
	"Library/Application Support/Opera Software",
	"Library/Application Support/com.operasoftware.Opera",
	"Library/Application Support/Firefox",
	"Library/Application Support/Safari",
	"Library/Safari",
	"Library/Caches/Google",
	"Library/Caches/Chromium",
	"Library/Caches/BraveSoftware",
	"Library/Caches/Microsoft Edge",
	"Library/Caches/Arc",
	"Library/Caches/Vivaldi",
	"Library/Caches/Firefox",
	"Library/Caches/com.operasoftware.Opera",
	"Library/Caches/com.apple.Safari",
}

// protectedAbs: absolute locations a root may not be, be inside, or contain.
var protectedAbs = []string{"/usr/local", "/opt/homebrew"}

// accountHomeFn returns the home directory from the operating system's account
// record. A package variable only so tests can point it at a temp directory; it is
// not reachable from configuration.
var accountHomeFn = func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// managedHomes returns every home directory the checks apply to: the one from the
// environment and the one from the account record, when they differ both are used.
func managedHomes(extra ...string) []string {
	var out []string
	add := func(h string) {
		if h == "" {
			return
		}
		h = filepath.Clean(h)
		for _, o := range out {
			if o == h {
				return
			}
		}
		out = append(out, h)
	}
	for _, h := range extra {
		add(h)
	}
	if h, err := os.UserHomeDir(); err == nil {
		add(h)
	}
	if h, err := accountHomeFn(); err == nil {
		add(h)
	}
	return out
}

func resolve(p string) (string, error) { return filepath.EvalSymlinks(filepath.Clean(p)) }

// resolveLoose resolves symlinks in p; when p (or a tail of it) does not exist, the
// deepest existing ancestor is resolved and the missing tail appended. exists reports
// whether the whole path exists.
func resolveLoose(p string) (resolved string, exists bool, err error) {
	p = filepath.Clean(p)
	var rest []string
	cur := p
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{r}, rest...)...), len(rest) == 0, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false, err
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
}

// chainInfos returns file info for the resolved path and every ancestor of it.
func chainInfos(p string) []os.FileInfo {
	var out []os.FileInfo
	for {
		if fi, err := os.Stat(p); err == nil {
			out = append(out, fi)
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return out
}

// homeChain returns file info for the resolved home directory and every ancestor.
func homeChain(home string) []os.FileInfo {
	if home == "" {
		return nil
	}
	p, err := resolve(home)
	if err != nil {
		p = filepath.Clean(home)
	}
	return chainInfos(p)
}

func homesChain(homes []string) []os.FileInfo {
	var out []os.FileInfo
	for _, h := range homes {
		out = append(out, homeChain(h)...)
	}
	return out
}

func sameAsAny(fi os.FileInfo, set []os.FileInfo) bool {
	for _, o := range set {
		if os.SameFile(fi, o) {
			return true
		}
	}
	return false
}

func devOf(fi os.FileInfo) (uint64, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), true //nolint:unconvert // width differs by platform
	}
	return 0, false
}

func resolvedHome(h string) string {
	if hr, err := resolve(h); err == nil {
		return hr
	}
	return filepath.Clean(h)
}

// rootInfoProblem checks an existing directory (by identity) as a managed root.
// resolvedPath is its symlink-resolved path (used only to find its parent).
func rootInfoProblem(fi os.FileInfo, resolvedPath string, homes []string) string {
	if !fi.IsDir() {
		return "is not a directory"
	}
	if sameAsAny(fi, homesChain(homes)) {
		return "is the home directory, a parent of it, or the same directory spelled another way"
	}
	for _, s := range systemDirs {
		if sfi, err := os.Stat(s); err == nil && os.SameFile(fi, sfi) {
			return "is a system directory (" + s + ")"
		}
	}
	for _, h := range homes {
		hr := resolvedHome(h)
		for _, sub := range homeSubdirs {
			if sfi, err := os.Stat(filepath.Join(hr, sub)); err == nil && os.SameFile(fi, sfi) {
				return "is a standard folder of the home directory (~/" + sub + ")"
			}
		}
	}
	if resolvedPath != "" {
		if pfi, err := os.Stat(filepath.Dir(resolvedPath)); err == nil {
			d1, ok1 := devOf(fi)
			d2, ok2 := devOf(pfi)
			if ok1 && ok2 && d1 != d2 {
				return "is the top of a volume"
			}
		}
	}
	return ""
}

func comps(p string) []string {
	return strings.Split(strings.Trim(filepath.Clean(p), string(filepath.Separator)), string(filepath.Separator))
}

// textRel compares two absolute paths component-wise, ignoring letter case:
// "is", "inside" (a inside b), "contains" (a contains b) or "".
func textRel(a, b string) string {
	ac, bc := comps(a), comps(b)
	n := len(ac)
	if len(bc) < n {
		n = len(bc)
	}
	for i := 0; i < n; i++ {
		if !strings.EqualFold(ac[i], bc[i]) {
			return ""
		}
	}
	switch {
	case len(ac) == len(bc):
		return "is"
	case len(ac) > len(bc):
		return "inside"
	default:
		return "contains"
	}
}

// protectedProblem refuses a root that is, is inside, or contains a protected
// location, by path (works for a root or location that does not exist yet) and by
// identity (works for another spelling of the same directory).
func protectedProblem(rr string, fi os.FileInfo, homes []string) string {
	type loc struct{ path, label string }
	var locs []loc
	for _, a := range protectedAbs {
		locs = append(locs, loc{a, a})
	}
	for _, h := range homes {
		hr := resolvedHome(h)
		for _, sub := range protectedHomeDirs {
			locs = append(locs, loc{filepath.Join(hr, sub), "~/" + sub})
		}
		for _, sub := range browserDataDirs {
			locs = append(locs, loc{filepath.Join(hr, sub), "~/" + sub + " (a browser's data directory)"})
		}
	}
	rootChain := chainInfos(rr)
	rootAnc := ancestorTails(rr)
	for _, l := range locs {
		rel := textRel(rr, l.path)
		if rel == "" {
			rel = ancestorRel(rootAnc, l.path)
		}
		if pr, err := resolve(l.path); err == nil && rel == "" {
			rel = textRel(rr, pr)
		}
		if rel == "" {
			if pfi, err := os.Stat(l.path); err == nil {
				switch {
				case fi != nil && os.SameFile(fi, pfi):
					rel = "is"
				case len(rootChain) > 1 && sameAsAny(pfi, rootChain[1:]):
					rel = "inside"
				case fi != nil && pfiInsideRoot(l.path, fi):
					rel = "contains"
				}
			}
		}
		switch rel {
		case "is":
			return "is a protected location (" + l.label + ") and cannot be a profiles root"
		case "inside":
			return "is inside a protected location (" + l.label + ") that holds other data"
		case "contains":
			return "contains a protected location (" + l.label + ") that holds other data"
		}
	}
	return ""
}

// ancTail is an existing ancestor of a path (by file identity) and the path components
// that follow it.
type ancTail struct {
	fi   os.FileInfo
	tail []string
}

// ancestorTails lists every existing ancestor of p (p itself included when it exists)
// with the remaining components. It lets a path that does not exist yet be compared by
// the identity of its deepest existing ancestor, so a spelling such as the
// /System/Volumes/Data firmlink gives the same answer as the usual one.
func ancestorTails(p string) []ancTail {
	var out []ancTail
	var tail []string
	cur := filepath.Clean(p)
	for {
		if fi, err := os.Stat(cur); err == nil {
			out = append(out, ancTail{fi, append([]string(nil), tail...)})
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return out
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}

// ancestorRel compares the root (as ancestor/tail pairs) with a protected location
// (resolved loosely, then split the same way): where an ancestor of each is the same
// directory, the remaining components are compared, ignoring letter case.
func ancestorRel(root []ancTail, loc string) string {
	lp := loc
	if r, _, err := resolveLoose(loc); err == nil {
		lp = r
	}
	for _, la := range ancestorTails(lp) {
		for _, ra := range root {
			if !os.SameFile(la.fi, ra.fi) {
				continue
			}
			a, b := ra.tail, la.tail
			n := len(a)
			if len(b) < n {
				n = len(b)
			}
			ok := true
			for i := 0; i < n; i++ {
				if !strings.EqualFold(a[i], b[i]) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			switch {
			case len(a) == len(b):
				return "is"
			case len(a) > len(b):
				return "inside"
			default:
				return "contains"
			}
		}
	}
	return ""
}

// pfiInsideRoot reports whether any ancestor of (resolved) path is the directory fi.
func pfiInsideRoot(path string, fi os.FileInfo) bool {
	p, err := resolve(path)
	if err != nil {
		p = filepath.Clean(path)
	}
	c := chainInfos(p)
	if len(c) < 2 {
		return false
	}
	return sameAsAny(fi, c[1:])
}

// nestingProblem refuses a root whose ancestor (up to the filesystem root) carries a
// root marker or a profile marker: such a root would live inside another root's
// profile and be deleted with it. rr is the symlink-resolved path.
func nestingProblem(rr string) string {
	p := filepath.Dir(rr)
	for {
		for _, name := range []string{RootMarkerName, ProfileMarkerName} {
			if _, err := os.Lstat(filepath.Join(p, name)); err == nil {
				return fmt.Sprintf("lies inside %q, which carries an ownership marker (%s): a profiles root may not be nested inside another root or profile", p, name)
			} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				return fmt.Sprintf("cannot be checked for nesting (%v)", err)
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
		p = parent
	}
}

// ValidateManagedRoot reports whether root is acceptable as a managed root, by
// identity and path, without touching the disk beyond stat/readlink. A root that does
// not exist yet is checked by path; the caller creates it later. home may be empty
// (the account record's home and $HOME are always consulted as well, and every check
// applies to each of them).
func ValidateManagedRoot(root, home string) error {
	return validateManagedRoot(root, managedHomes(home))
}

// rootCheckSeam is a test seam (nil in production): it runs in the root check when nothing
// was found at the name, on every pass of the look again (pass 0, 1, 2), at stage
// rootCheckBeforeLook (just before the name itself is looked at) and at stage
// rootCheckSawSomething (something was at the name, just before it is resolved again).
var rootCheckSeam func(path string, pass, stage int)

const (
	rootCheckBeforeLook = iota
	rootCheckSawSomething
)

func validateManagedRoot(root string, homes []string) error {
	if root == "" || !filepath.IsAbs(root) {
		return errors.New("managed root must be an absolute path")
	}
	for _, el := range strings.Split(root, string(filepath.Separator)) {
		if el == ".." {
			return errors.New("managed root must not contain .. elements")
		}
	}
	c := filepath.Clean(root)
	if c == "/" || strings.Count(c, string(filepath.Separator)) < 2 {
		return errors.New("managed root is too shallow to be a dedicated directory")
	}
	rr, exists, err := resolveLoose(c)
	// Nothing was found at the name. Look at the name itself: something may have been made
	// there meanwhile (another command's mkdir of the same root), and it is then judged as
	// if it had been there from the start. Only a symbolic link that still resolves to
	// nothing is a dangling link.
	for tries := 0; err == nil && !exists; tries++ {
		if rootCheckSeam != nil {
			rootCheckSeam(c, tries, rootCheckBeforeLook)
		}
		if _, lerr := os.Lstat(c); lerr != nil {
			break // nothing at the name: an absent root, checked by path below
		}
		if rootCheckSeam != nil {
			rootCheckSeam(c, tries, rootCheckSawSomething)
		}
		if rr, exists, err = resolveLoose(c); err != nil || exists {
			break
		}
		if li, lerr := os.Lstat(c); lerr == nil && li.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("managed root %q is a dangling symbolic link", root)
		}
		if tries == 2 {
			return fmt.Errorf("managed root %q kept changing while it was checked", root)
		}
	}
	if err != nil {
		return fmt.Errorf("managed root %q: %w", root, err)
	}
	var fi os.FileInfo
	if exists {
		fi, err = os.Stat(rr)
		if err != nil {
			return fmt.Errorf("managed root %q: %w", root, err)
		}
		if p := rootInfoProblem(fi, rr, homes); p != "" {
			return fmt.Errorf("managed root %q %s", root, p)
		}
	}
	if p := protectedProblem(rr, fi, homes); p != "" {
		return fmt.Errorf("managed root %q %s", root, p)
	}
	if p := nestingProblem(rr); p != "" {
		return fmt.Errorf("managed root %q %s", root, p)
	}
	return nil
}

// resolvePurgePath resolves intermediate symlinks and dot-dot components using
// filesystem path semantics, while leaving a final symlink unresolved because
// RemoveAll removes that link rather than its target.
func resolvePurgePath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("purge path %q is not absolute", path)
	}

	volume := filepath.VolumeName(path)
	remaining := strings.TrimPrefix(path, volume)
	resolved := volume + string(filepath.Separator)
	parts := strings.Split(remaining, string(filepath.Separator))
	for i, part := range parts {
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}

		candidate := filepath.Join(resolved, part)
		fi, err := os.Lstat(candidate)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
			resolved = candidate
			continue
		}
		if fi.Mode()&fs.ModeSymlink != 0 && hasPathComponent(parts[i+1:]) {
			resolved, err = filepath.EvalSymlinks(candidate)
			if err != nil {
				return "", err
			}
			continue
		}
		resolved = candidate
	}
	return resolved, nil
}

func hasPathComponent(parts []string) bool {
	for _, part := range parts {
		if part != "" {
			return true
		}
	}
	return false
}

// ownershipMarkerOnPath finds either ownership marker at or below the resolved
// target, or in any of its ancestor directories. Ancestor checks use Lstat on the
// known names, requiring search permission but not directory-list permission.
// The walk below the target does not follow symlinks; incomplete scans fail closed.
// A marker can still be added after this scan and before the caller removes the
// target; the path-based check and removal are not atomic.
func ownershipMarkerOnPath(dir string) (string, error) {
	dir = filepath.Clean(dir)
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		for _, name := range []string{RootMarkerName, ProfileMarkerName} {
			marker := filepath.Join(p, name)
			if _, err := os.Lstat(marker); err == nil {
				return marker, nil
			} else if !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
		if parent := filepath.Dir(p); parent == p {
			break
		}
	}

	found := ""
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if strings.EqualFold(entry.Name(), RootMarkerName) || strings.EqualFold(entry.Name(), ProfileMarkerName) {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return found, nil
}

// readMarker reads and strictly validates a marker file: a regular file of at most
// maxMarkerBytes whose bytes are exactly what writeMarker produces (exact key names
// and order, no unknown or duplicate keys, nothing before or after), with this tool's
// identifier and version.
func readMarker(rh *os.Root, rel string, own Owner) (marker, error) {
	m, _, err := readMarkerBytes(rh, rel, own)
	return m, err
}

// readMarkerSeamAfterLstat is a test seam (nil in production): it runs after the marker's
// type was checked and before the marker is opened.
var readMarkerSeamAfterLstat func(rel string)

// A marker is created and then filled in a single write, so for a moment another process
// can find it with no bytes in it. A marker that is empty and was changed in the last
// markerEmptyFresh is read again, markerEmptyTries times with markerEmptyWait between, before
// it is refused; an older empty one is refused at once. Every try makes every check, so a
// marker that stays empty is never a valid marker.
const (
	markerEmptyTries = 50
	markerEmptyFresh = 2 * time.Second
)

var (
	markerEmptyWait = 10 * time.Millisecond
	errEmptyMarker  = errors.New("is empty")
)

// markerAppearTries bounds how often a folder is judged again because its marker appeared
// between the look for the marker and the look at the folder's entries.
const markerAppearTries = 3

// afterMarkerMissing is a test seam (nil in production): it runs after a marker was not
// found and before the folder's entries are read.
var afterMarkerMissing func()

// markerAppeared reports whether an entry is at rel now. It only decides whether the folder
// is judged again from the start, never what the judgement is.
func markerAppeared(rh *os.Root, rel string) bool {
	_, err := rh.Lstat(rel)
	return err == nil
}

// folderHasEntries opens the folder rel of rh and reports whether it has any entry.
func folderHasEntries(rh *os.Root, rel string) (has bool, openErr, readErr error) {
	if afterMarkerMissing != nil {
		afterMarkerMissing()
	}
	d, err := rh.Open(rel)
	if err != nil {
		return false, err, nil
	}
	defer d.Close()
	has, err = hasEntries(d)
	return has, nil, err
}

// readMarkerBytes is readMarker that also returns the exact bytes it validated. Each try
// starts from the name again and makes every check.
func readMarkerBytes(rh *os.Root, rel string, own Owner) (marker, []byte, error) {
	for try := 0; ; try++ {
		m, b, err := readMarkerBytesOnce(rh, rel, own)
		if !errors.Is(err, errEmptyMarker) || try >= markerEmptyTries {
			return m, b, err
		}
		time.Sleep(markerEmptyWait)
	}
}

func readMarkerBytesOnce(rh *os.Root, rel string, own Owner) (marker, []byte, error) {
	var m marker
	if err := own.check(); err != nil {
		return m, nil, err
	}
	fi, err := rh.Lstat(rel)
	if err != nil {
		return m, nil, err
	}
	if !fi.Mode().IsRegular() {
		return m, nil, fmt.Errorf("%s is not a regular file", rel)
	}
	if fi.Size() > maxMarkerBytes {
		return m, nil, fmt.Errorf("%s is not a valid marker: too large", rel)
	}
	if readMarkerSeamAfterLstat != nil {
		readMarkerSeamAfterLstat(rel)
	}
	// The type was checked by name above and the open is by name again, so a process of
	// the same user can swap a named pipe in between. Open without blocking, never through
	// a link at the last component, and check that what was opened is the regular file that
	// was looked at (os.Root itself follows links that stay inside the root, so the identity
	// comparison is what refuses a link swapped in after the check).
	f, err := rh.OpenFile(rel, os.O_RDONLY|policyOpenFlags, 0)
	if err != nil {
		return m, nil, err
	}
	defer f.Close()
	if hi, herr := f.Stat(); herr != nil {
		return m, nil, herr
	} else if !hi.Mode().IsRegular() {
		return m, nil, fmt.Errorf("%s is not a regular file", rel)
	} else if !os.SameFile(fi, hi) {
		return m, nil, fmt.Errorf("%s changed while it was being read", rel)
	} else if hi.Size() > maxMarkerBytes {
		return m, nil, fmt.Errorf("%s is not a valid marker: too large", rel)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxMarkerBytes+1))
	if err != nil {
		return m, nil, err
	}
	if len(b) > maxMarkerBytes {
		return m, nil, fmt.Errorf("%s is not a valid marker: too large", rel)
	}
	if len(b) == 0 {
		if hi, herr := f.Stat(); herr == nil && time.Since(hi.ModTime()) > markerEmptyFresh {
			return m, nil, fmt.Errorf("%s is not a valid marker: the file is empty", rel)
		}
		return m, nil, fmt.Errorf("%s is not a valid marker: the file %w", rel, errEmptyMarker)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return marker{}, nil, fmt.Errorf("%s is not a valid marker: %w", rel, err)
	}
	if want, err := marshalMarker(m); err != nil || !bytes.Equal(want, b) {
		return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
	}
	if m.Tool != markerTool {
		return marker{}, nil, fmt.Errorf("%s is not a marker written by this tool", rel)
	}
	switch m.Version {
	case legacyMarkerVersion:
		if m.Installation != "" {
			return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
		if !own.AdoptLegacy {
			return marker{}, nil, fmt.Errorf("%s %w", rel, errLegacyMarker)
		}
	case markerVersion:
		if !ValidInstallationID(m.Installation) {
			return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
		if m.Installation != own.ID {
			return marker{}, nil, fmt.Errorf("%s is %w", rel, errForeignInstallation)
		}
	default:
		return marker{}, nil, fmt.Errorf("%s is not a marker written by this tool", rel)
	}
	switch m.Kind {
	case "root":
		if m.Hat != "" || m.Class != "" {
			return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
	case "profile":
		if m.Hat == "" || (m.Class != "durable" && m.Class != "throwaway") {
			return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
	default:
		return marker{}, nil, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
	}
	return m, b, nil
}

func marshalMarker(m marker) ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// writeMarker creates rel exclusively. It never touches an existing entry: when the
// create fails nothing was made, and a failed write removes only the file this call
// created (removeCreatedFile: by the identity of the open file, never by the name).
func writeMarker(rh *os.Root, rel string, m marker, own Owner) error {
	_, err := writeMarkerFI(rh, rel, m, own)
	return err
}

// writeMarkerFI is writeMarker that also returns the file it created (its Stat).
func writeMarkerFI(rh *os.Root, rel string, m marker, own Owner) (fs.FileInfo, error) {
	if err := own.check(); err != nil {
		return nil, err
	}
	m.Tool = markerTool
	m.Version = markerVersion
	m.Installation = own.ID
	b, err := marshalMarker(m)
	if err != nil {
		return nil, err
	}
	f, err := rh.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		removeCreatedFile(rh, rel, fi)
		return nil, err
	}
	if err := f.Close(); err != nil {
		removeCreatedFile(rh, rel, fi)
		return nil, err
	}
	return fi, nil
}

// removeCreatedFile removes rel of rh only if it is still the file fi (the one this
// code created): see RemoveFileIfSame. A failure is not reported to the caller
// (it is already returning the error that led here); the leftover is a file this code
// created, at worst, and never something else.
func removeCreatedFile(rh *os.Root, rel string, fi fs.FileInfo) error {
	dir, name := path.Split(rel)
	h := rh
	if dir != "" {
		sub, err := rh.OpenRoot(path.Clean(dir))
		if err != nil {
			return err
		}
		defer sub.Close()
		h = sub
	}
	return RemoveFileIfSame(h, name, fi)
}

// adoptBeforePublish is a test seam called under the adoption lock, after the
// temporary file exists and before it is published.
var adoptBeforePublish = func(string) {}

// adoptMarker replaces a version 1 marker by the version 2 marker of the same kind,
// hat and class carrying own's id: the new file is written exclusively under a unique
// name beside it and renamed over it. want carries the kind, hat and class the caller
// asked for; the marker found must match it, so a marker changed after the caller's
// own checks is refused. Adoptions of the same marker are serialized by a lock on the
// marker's directory, the marker is read once under the lock, and the bytes at the
// path are compared with those bytes again immediately before publishing, so a
// marker replaced by a writer that ignores the lock is never overwritten. Only a
// temporary file this call created is ever removed. Called only on a marker the
// caller opened with AdoptLegacy.
func adoptMarker(rh *os.Root, rel string, want marker, own Owner) error {
	cur, err := readMarker(rh, rel, own)
	if err != nil {
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	if err := sameKindHatClass(cur, want); err != nil {
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	if cur.Version != legacyMarkerVersion {
		return nil
	}
	unlock, err := lockAdoption(rh, filepath.Dir(rel))
	if err != nil {
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	defer unlock()
	cur, read, err := readMarkerBytes(rh, rel, own)
	if err != nil {
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	if err := sameKindHatClass(cur, want); err != nil {
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	if cur.Version != legacyMarkerVersion {
		return nil
	}
	var tmp string
	var tmpFI fs.FileInfo
	for i := 0; ; i++ {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return fmt.Errorf("adopt marker %s: %w", rel, err)
		}
		tmp = rel + ".adopt-" + hex.EncodeToString(rnd[:])
		var err error
		tmpFI, err = writeMarkerFI(rh, tmp, marker{Kind: want.Kind, Hat: want.Hat, Class: want.Class}, own)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || i >= 5 {
			return fmt.Errorf("adopt marker %s: %w", rel, err)
		}
	}
	adoptBeforePublish(tmp)
	if _, now, err := readMarkerBytes(rh, rel, own); err != nil || !bytes.Equal(now, read) {
		removeCreatedFile(rh, tmp, tmpFI)
		return fmt.Errorf("adopt marker %s: the marker changed while it was being adopted", rel)
	}
	// Publish only the file that was written: if the temporary name now refers to
	// something else, nothing is renamed and nothing is removed.
	if cur, err := rh.Lstat(tmp); err != nil || !os.SameFile(tmpFI, cur) {
		return fmt.Errorf("adopt marker %s: the temporary marker was replaced; nothing published", rel)
	}
	if err := rh.Rename(tmp, rel); err != nil {
		removeCreatedFile(rh, tmp, tmpFI)
		return fmt.Errorf("adopt marker %s: %w", rel, err)
	}
	return nil
}

func sameKindHatClass(cur, want marker) error {
	if cur.Kind != want.Kind || cur.Hat != want.Hat || cur.Class != want.Class {
		return errors.New("the marker does not match the folder being adopted, or changed while it was being adopted")
	}
	return nil
}

type entryLister interface {
	Readdirnames(n int) ([]string, error)
}

// hasEntries reports whether the directory has any entry at all (hidden files such as
// .DS_Store count). Only io.EOF means empty: any other error is returned, so an
// unreadable directory is never mistaken for an empty one.
func hasEntries(d entryLister) (bool, error) {
	names, err := d.Readdirnames(1)
	if err == nil {
		return len(names) > 0, nil
	}
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return false, err
}

// ManagedRootState reports whether root is absent, an empty directory, a directory
// carrying a valid root marker of installation own, or a non-empty directory without
// one (a marker of another installation, or a version 1 marker without adoption,
// counts as no marker). Any error reading the directory is returned as an error,
// never reported as empty.
func ManagedRootState(root string, own Owner) (string, error) {
	fi, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return RootAbsent, nil
		}
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s exists and is not a directory", root)
	}
	rh, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer rh.Close()
	for try := 0; ; try++ {
		m, merr := readMarker(rh, RootMarkerName, own)
		if merr == nil && m.Kind == "root" {
			return RootMarked, nil
		}
		has, oerr, rerr := folderHasEntries(rh, ".")
		if oerr != nil {
			return "", oerr
		}
		if rerr != nil {
			return "", fmt.Errorf("cannot read %s: %w", root, rerr)
		}
		if !has {
			return RootEmpty, nil
		}
		if errors.Is(merr, fs.ErrNotExist) && try < markerAppearTries && markerAppeared(rh, RootMarkerName) {
			continue
		}
		return RootUnmarked, nil
	}
}

var errNotOurs = "exists but was not created by this tool"

// checkManagedRoot is the one validation used by launch, plan and status: root must
// pass ValidateManagedRoot against every home and must not be a non-empty directory
// without this tool's marker. It reports the root's state and never writes.
func checkManagedRoot(root string, homes []string, own Owner) (string, error) {
	if len(homes) == 0 {
		return "", errors.New("cannot determine the home directory to check the profiles root against")
	}
	if err := own.check(); err != nil {
		return "", err
	}
	if err := validateManagedRoot(root, homes); err != nil {
		return "", err
	}
	st, err := ManagedRootState(root, own)
	if err != nil {
		return "", err
	}
	if st == RootEmpty {
		if lib := vendorFolderProblem(root, homes); lib != "" {
			return st, fmt.Errorf("profiles root %q is an existing empty folder directly inside %s, where other applications keep their data; it has no ownership marker so it will not be adopted. Choose a new dedicated subdirectory (for example %s/blackbird/hats/profiles)", root, lib, lib)
		}
	}
	if st == RootUnmarked {
		return st, fmt.Errorf("profiles root %q is not empty and has no ownership marker: it %s%s; it will not be used or deleted from%s", root, errNotOurs, RootMarkerReason(root, own), rootAdvice(root, own))
	}
	return st, nil
}

// RootMarkerReason says why a present root marker was not accepted: another
// installation's, or a version 1 one. "" when there is none or it is otherwise invalid.
func RootMarkerReason(root string, own Owner) string {
	rh, err := os.OpenRoot(root)
	if err != nil {
		return ""
	}
	defer rh.Close()
	_, err = readMarker(rh, RootMarkerName, own)
	switch {
	case errors.Is(err, errForeignInstallation):
		return " (its marker belongs to another installation; if this folder is yours from an earlier configuration, set installation_id in the configuration to the id in its root marker)"
	case errors.Is(err, errLegacyMarker):
		return " (its marker is a version 1 marker, installation unknown; adoption is explicit: run blackbird hats launch --adopt-legacy-markers once to accept it)"
	}
	return ""
}

// rootAdvice is the closing advice of a refusal: "Choose a new or empty directory"
// only when no marker reason already tells the user how to get their own folder back.
func rootAdvice(root string, own Owner) string {
	if RootMarkerReason(root, own) != "" {
		return ""
	}
	return ". Choose a new or empty directory"
}

// libraryDataDirs (relative to home): per-user locations whose direct children belong
// to other applications.
var libraryDataDirs = []string{
	"Library/Application Support", "Library/Caches", "Library/Preferences", "Library/Logs",
	"Library/Application Scripts", "Library/Saved Application State", "Library/WebKit",
	"Library/HTTPStorages", "Library/Cookies",
}

// vendorFolderProblem returns the location when the existing directory root is a
// direct child of one of libraryDataDirs (by identity), else "".
func vendorFolderProblem(root string, homes []string) string {
	rr, err := resolve(root)
	if err != nil {
		return ""
	}
	pfi, err := os.Stat(filepath.Dir(rr))
	if err != nil {
		return ""
	}
	for _, h := range homes {
		hr := resolvedHome(h)
		for _, sub := range libraryDataDirs {
			if lfi, err := os.Stat(filepath.Join(hr, sub)); err == nil && os.SameFile(pfi, lfi) {
				return "~/" + sub
			}
		}
	}
	return ""
}

// CheckManagedRoot runs exactly the checks launch runs on a profiles root, without
// writing anything. It returns the root's state (absent, empty, marked, unmarked)
// and an error when launch would refuse the root.
func CheckManagedRoot(root string, own Owner) (string, error) {
	return checkManagedRoot(root, managedHomes(), own)
}

// ProfileOwnership reports, with the checks launch applies, whether <root>/<hat's
// directory> is absent, empty (would be adopted) or carries this installation's
// ownership marker for the hat and class ("owned"). An error means launch would
// refuse it.
func ProfileOwnership(root, hat, class string, own Owner) (string, error) {
	rh, err := openManagedRoot(root, managedHomes(), false, own)
	if err != nil {
		return "", err
	}
	defer rh.Close()
	st, err := profileState(rh, hat, class)
	if err != nil {
		return "", err
	}
	if st == profOwned && class == "throwaway" {
		// Launch scans a throwaway profile for a nested root or profile before it
		// deletes it; report the same refusal.
		dir := ManagedProfileDirName(hat)
		if nested, err := nestedMarker(rh, dir); err != nil {
			return "", fmt.Errorf("profile directory for hat %q could not be scanned for a nested profiles root; not deleting: %w", hat, err)
		} else if nested != "" {
			return "", fmt.Errorf("profile directory for hat %q contains another profiles root or profile (%s); not deleting it. Move that directory out of the profile", hat, nested)
		}
	}
	return st, nil
}

// rootMarkerExistRefuses is a test seam (false in production). Set to true it brings back
// the 0.1 behaviour, where a root marker that another command made between the check and
// the create was a refusal; the race test uses it as its control.
var rootMarkerExistRefuses = false

// beforeRootMarkerCreate is a test seam (nil in production): it runs in openManagedRoot
// after the root was checked and before its marker is created.
var beforeRootMarkerCreate func()

// openManagedRoot validates root by identity and ownership and returns a handle on
// it. With create, an absent or empty root is created/adopted and given its marker.
func openManagedRoot(root string, homes []string, create bool, own Owner) (*managedRoot, error) {
	st, err := checkManagedRoot(root, homes, own)
	if err != nil {
		return nil, err
	}
	switch st {
	case RootAbsent, RootEmpty:
		if !create {
			return nil, fmt.Errorf("profiles root %q has no ownership marker (state: %s)", root, st)
		}
		if err := os.MkdirAll(root, 0o700); err != nil {
			return nil, fmt.Errorf("create profiles root: %w", err)
		}
	}
	rr, err := resolve(root)
	if err != nil {
		return nil, err
	}
	rh, err := os.OpenRoot(rr)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			rh.Close()
		}
	}()
	// Re-check by identity and ancestry through the handle we will actually use.
	fi, err := rh.Stat(".")
	if err != nil {
		return nil, err
	}
	if p := rootInfoProblem(fi, rr, homes); p != "" {
		return nil, fmt.Errorf("profiles root %q %s", root, p)
	}
	if p := protectedProblem(rr, fi, homes); p != "" {
		return nil, fmt.Errorf("profiles root %q %s", root, p)
	}
	if p := nestingProblem(rr); p != "" {
		return nil, fmt.Errorf("profiles root %q %s", root, p)
	}
	if st != RootMarked {
		if beforeRootMarkerCreate != nil {
			beforeRootMarkerCreate()
		}
		if err := writeMarker(rh, RootMarkerName, marker{Kind: "root"}, own); err != nil {
			// Another command of this tool can create the root and its marker between the
			// check above and this create (two launches, or a launch and an apply, started
			// together on a Mac with no profiles root). The marker that is there is then
			// judged like any other below: it must be this installation's root marker.
			if !errors.Is(err, fs.ErrExist) || rootMarkerExistRefuses {
				return nil, fmt.Errorf("write root marker: %w", err)
			}
		}
	}
	m, err := readMarker(rh, RootMarkerName, own)
	if err != nil || m.Kind != "root" {
		return nil, fmt.Errorf("profiles root %q has no valid ownership marker", root)
	}
	if create {
		if err := adoptMarker(rh, RootMarkerName, marker{Kind: "root"}, own); err != nil {
			return nil, err
		}
	}
	ok = true
	return &managedRoot{Root: rh, own: own}, nil
}

// profileLocation checks that profileDir is the direct child <root>/hat-<hat>, by identity.
func profileLocation(rh *managedRoot, profileDir, hat string) error {
	if !PlainGroupName(hat) {
		return fmt.Errorf("hat name %q cannot be used as a directory name", hat)
	}
	dirName := ManagedProfileDirName(hat)
	if !filepath.IsAbs(profileDir) || filepath.Base(profileDir) != dirName {
		return fmt.Errorf("profile directory %q must be <profiles root>/%s", profileDir, dirName)
	}
	pr, err := resolve(filepath.Dir(profileDir))
	if err != nil {
		return err
	}
	pfi, err := os.Stat(pr)
	if err != nil {
		return err
	}
	rfi, err := rh.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(pfi, rfi) {
		return fmt.Errorf("profile directory %q is not directly inside the profiles root", profileDir)
	}
	return nil
}

const (
	profAbsent = "absent"
	profEmpty  = "empty"
	profOwned  = "owned"
)

// profileState inspects <root>/hat-<hat>. An error means the directory must not be
// deleted or used (symlink, not a directory, no/foreign marker, other class, or any
// read error).
func profileState(rh *managedRoot, hat, class string) (string, error) {
	if class != "durable" && class != "throwaway" {
		return "", fmt.Errorf("hat %q: class must be durable or throwaway", hat)
	}
	dir := ManagedProfileDirName(hat)
	fi, err := rh.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return profAbsent, nil
		}
		return "", err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return "", fmt.Errorf("profile directory for hat %q is a symbolic link or not a directory; it %s", hat, errNotOurs)
	}
	m, err := readMarker(rh.Root, dir+"/"+ProfileMarkerName, rh.own)
	for try := 0; err != nil; try++ {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("profile directory for hat %q has an unusable ownership marker: %w", hat, err)
		}
		has, oerr, rerr := folderHasEntries(rh.Root, dir)
		if oerr != nil {
			return "", oerr
		}
		if rerr != nil {
			return "", fmt.Errorf("profile directory for hat %q cannot be read: %w", hat, rerr)
		}
		if has && try < markerAppearTries && markerAppeared(rh.Root, dir+"/"+ProfileMarkerName) {
			m, err = readMarker(rh.Root, dir+"/"+ProfileMarkerName, rh.own)
			continue
		}
		if has {
			return "", fmt.Errorf("profile directory for hat %q %s (no ownership marker); it will not be deleted or used. Move it aside or rename the hat", hat, errNotOurs)
		}
		return profEmpty, nil
	}
	if m.Kind != "profile" || m.Hat != hat {
		return "", fmt.Errorf("profile directory for hat %q carries a marker for a different hat; it will not be deleted or used", hat)
	}
	if m.Class != class {
		return "", fmt.Errorf("profile directory for hat %q was created as %q but the configuration says %q; this tool will not delete or convert it. Move it aside or restore the class", hat, m.Class, class)
	}
	return profOwned, nil
}

// profileStateIn is profileState for a folder already open as ph: the marker and the
// emptiness are read through the handle, so the verdict is about the folder the
// caller holds, whatever the name refers to meanwhile.
func profileStateIn(ph *os.Root, own Owner, hat, class string) (string, error) {
	if class != "durable" && class != "throwaway" {
		return "", fmt.Errorf("hat %q: class must be durable or throwaway", hat)
	}
	m, err := readMarker(ph, ProfileMarkerName, own)
	for try := 0; err != nil; try++ {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("profile directory for hat %q has an unusable ownership marker: %w", hat, err)
		}
		has, oerr, rerr := folderHasEntries(ph, ".")
		if oerr != nil {
			return "", oerr
		}
		if rerr != nil {
			return "", fmt.Errorf("profile directory for hat %q cannot be read: %w", hat, rerr)
		}
		if has && try < markerAppearTries && markerAppeared(ph, ProfileMarkerName) {
			m, err = readMarker(ph, ProfileMarkerName, own)
			continue
		}
		if has {
			return "", fmt.Errorf("profile directory for hat %q %s (no ownership marker); it will not be deleted or used. Move it aside or rename the hat", hat, errNotOurs)
		}
		return profEmpty, nil
	}
	if m.Kind != "profile" || m.Hat != hat {
		return "", fmt.Errorf("profile directory for hat %q carries a marker for a different hat; it will not be deleted or used", hat)
	}
	if m.Class != class {
		return "", fmt.Errorf("profile directory for hat %q was created as %q but the configuration says %q; this tool will not delete or convert it. Move it aside or restore the class", hat, m.Class, class)
	}
	return profOwned, nil
}

// nestedMarkerIn is nestedMarker for a folder open as ph; the profile's own marker
// at its top is skipped.
func nestedMarkerIn(ph *os.Root) (string, error) {
	found := ""
	err := fs.WalkDir(ph.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == ProfileMarkerName {
			return nil
		}
		n := d.Name()
		if strings.EqualFold(n, RootMarkerName) || strings.EqualFold(n, ProfileMarkerName) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

// nestedMarker walks the profile directory (through the root handle, never following
// symlinks) and returns the first root marker, or profile marker other than the
// profile's own, found at any depth. A walk error is returned: unknown is not clean.
func nestedMarker(rh *managedRoot, dir string) (string, error) {
	found := ""
	own := dir + "/" + ProfileMarkerName
	err := fs.WalkDir(rh.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == own {
			return nil
		}
		n := d.Name()
		if strings.EqualFold(n, RootMarkerName) || strings.EqualFold(n, ProfileMarkerName) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

// tombstonePrefix starts the name a verified profile folder is renamed to just before
// it is deleted (see removeOwnedProfile). It cannot be a folder of a group: those
// names start with ProfileDirPrefix, which this does not. The rest of the name is 128
// random bits, so neither a configuration nor a hat name can choose or predict it.
const tombstonePrefix = ".hats-del-"

// Test seams (nil in production): removeSeamAfterCheck runs after the last identity
// check and before the folder is renamed to its tombstone; removeSeamAfterRename runs
// after the rename and before the tombstone is opened; removeSeamAfterOpen runs after
// it is opened and before its name is compared with the checked folder;
// removeSeamBeforeEmpty runs after every check and before the contents are removed;
// removeSeamBeforeFinal runs after the contents are removed and before the emptied
// tombstone is compared and removed; removeSeamAfterFinal runs after that comparison
// and before the removal (in the first round only); removeSeamEachRound runs at the
// same place in every round, with the round's number. removeTombRand replaces the
// random source of the tombstone name.
var (
	removeSeamAfterCheck  func()
	removeSeamAfterRename func(tomb string)
	removeSeamAfterOpen   func(tomb string)
	removeSeamBeforeEmpty func(tomb string)
	removeSeamBeforeFinal func(tomb string)
	removeSeamAfterFinal  func(tomb string)
	removeSeamEachRound   func(name string, attempt int)
	removeTombRand        func([]byte) (int, error)
)

// removeOwnedProfile deletes <root>/hat-<hat> after re-verifying identity and marker,
// and after checking that no other root or profile is nested inside it, through the
// root handle (it cannot leave the root).
//
// It deletes the folder it checked, not whatever the name refers to at the moment of
// deletion: the folder is first renamed, through the root handle, to a unique
// tombstone name in the same root. The tombstone is then opened and must be the
// folder of the first Lstat (same file) and still pass the marker and nesting checks;
// only then are its contents removed through that open handle and the empty tombstone
// itself. If it is anything else (a folder renamed into the name after the checks), it
// is renamed back, never over something that appeared at the old name (then it is
// left where it is, named in the error), and the deletion is refused.
//
// The contents are removed through a handle on the verified inode, so a swap of the
// tombstone's name after the open cannot redirect that removal. The emptied tombstone
// is then compared once more with the checked folder (same file) and removed with
// removeDirAt, which can remove only an empty directory (never a file or a link). If
// the comparison fails nothing is removed and the call fails.
//
// Windows left in by-identity deletion, stated as they are:
//   - The last step removes the emptied tombstone by name, which is the one place a
//     name is trusted. Between the comparison and the unlinkat (one Lstat and one system
//     call) a process of the same user can put an EMPTY directory at the tombstone name
//     (it can list the root and read the name; the 128 random bits prevent collisions,
//     not this process), and that empty directory is removed; nothing else can be (not a
//     file, not a link, not a directory holding anything). If instead it moves the
//     verified folder away in that window, the verified folder is looked for in the
//     root (same identity and same modification time) and removed at its new name, and
//     if that fails the call returns an error naming where the empty folder is: success
//     is reported only when the verified folder is gone, or has left the root (all its
//     data was removed through the handle first). Inode numbers ARE reused on Linux
//     (measured: every time on ext4/overlay), so a folder created in the instant after the
//     verified one was removed can carry its number; the modification time is the only
//     discriminator there: it is taken for the verified folder only if the time is also
//     the same to the file system's clock resolution (a coarse clock could match), and
//     it is then removed only if empty. APFS did not reuse numbers in the same test.
//   - Data moved INTO the verified folder after the last nesting check is deleted with
//     it, as in any recursive delete.
//   - A run killed after the rename leaves the tombstone (".hats-del-<random>"). The
//     marker is removed last, and sweepTombstones (called by the purge entry points)
//     finishes such a tombstone when it still carries this installation's throwaway
//     profile marker, or is empty. A tombstone with content and no marker is left. The
//     sweep also takes a tombstone-named folder that a same-user process made from a
//     byte copy of this installation's throwaway marker; that process could delete the
//     data itself.
//   - Put-back after a refusal (restoreTombstone) never replaces: the rename is
//     renameatx_np(RENAME_EXCL) / renameat2(RENAME_NOREPLACE); a name taken in the
//     meantime leaves the folder at its tombstone name, which the error names. On a
//     platform without that call the folder stays at the tombstone name.
func removeOwnedProfile(rh *managedRoot, hat, oldDir string, held ...func(string) (bool, string)) error {
	dir := ManagedProfileDirName(hat)
	before, err := rh.Lstat(dir)
	if err != nil {
		return err
	}
	if _, err := profileState(rh, hat, "throwaway"); err != nil {
		return err
	}
	if nested, err := nestedMarker(rh, dir); err != nil {
		return fmt.Errorf("profile directory for hat %q could not be scanned for a nested profiles root; not deleting: %w", hat, err)
	} else if nested != "" {
		return fmt.Errorf("profile directory for hat %q contains another profiles root or profile (%s); not deleting it. Move that directory out of the profile", hat, nested)
	}
	after, err := rh.Lstat(dir)
	if err != nil || !os.SameFile(before, after) {
		return fmt.Errorf("profile directory for hat %q changed during the check; not deleting", hat)
	}
	desc := fmt.Sprintf("profile directory for hat %q", hat)
	return removeCheckedDir(rh.Root, desc, dir, before, func(ph *os.Root) error {
		if _, err := profileStateIn(ph, rh.own, hat, "throwaway"); err != nil {
			return err
		}
		if nested, err := nestedMarkerIn(ph); err != nil || nested != "" {
			return errors.New("could not be scanned clean of nested markers")
		}
		// The folder is set aside under its tombstone name: a browser that started
		// after the first check shows now, by the lock in the folder or by the table.
		return heldAfterRename(oldDir, ph, firstHeld(held))
	})
}

// firstHeld is the guard a caller passed, or nil (heldAfterRename then uses the seam).
func firstHeld(h []func(string) (bool, string)) func(string) (bool, string) {
	if len(h) > 0 {
		return h[0]
	}
	return nil
}

// removeCheckedDir deletes the folder dir of parent that the caller checked (before is
// its Lstat from the check). It renames dir, through parent, to a unique tombstone name,
// opens the tombstone, requires it to be the folder of before (same file) and to pass
// verify run on the open handle, and only then empties and removes it (emptyAndRemove).
// If it is anything else it is renamed back (never over something at the old name)
// and the deletion is refused. desc names the folder in messages. It is the one
// by-identity delete for every hat folder: managed profiles and legacy ones.
func removeCheckedDir(parent *os.Root, desc, dir string, before fs.FileInfo, verify func(ph *os.Root) error) error {
	var rnd [16]byte
	rread := rand.Read
	if removeTombRand != nil {
		rread = removeTombRand
	}
	if _, err := rread(rnd[:]); err != nil {
		return fmt.Errorf("%s: no tombstone name: %w", desc, err)
	}
	tomb := tombstonePrefix + hex.EncodeToString(rnd[:])
	if removeSeamAfterCheck != nil {
		removeSeamAfterCheck()
	}
	if _, err := parent.Lstat(tomb); err == nil {
		return fmt.Errorf("%s: tombstone name already exists; not deleting", desc)
	}
	if err := parent.Rename(dir, tomb); err != nil {
		return fmt.Errorf("%s could not be set aside for deletion; not deleting: %w", desc, err)
	}
	if removeSeamAfterRename != nil {
		removeSeamAfterRename(tomb)
	}
	ph, err := parent.OpenRoot(tomb)
	if err != nil {
		return restoreTombstone(parent, desc, dir, tomb, fmt.Errorf("could not be opened: %w", err))
	}
	defer ph.Close()
	if removeSeamAfterOpen != nil {
		removeSeamAfterOpen(tomb)
	}
	hi, err := ph.Stat(".")
	ti, terr := parent.Lstat(tomb)
	if err != nil || terr != nil || !os.SameFile(before, hi) || !os.SameFile(before, ti) {
		return restoreTombstone(parent, desc, dir, tomb, errors.New("is not the folder that was checked"))
	}
	if err := verify(ph); err != nil {
		return restoreTombstone(parent, desc, dir, tomb, err)
	}
	return emptyAndRemove(parent, desc, tomb, before, ph)
}

// emptyAndRemove empties the verified folder ph (open on the tombstone tomb of parent)
// through that handle and removes the emptied folder. The marker goes last, so a run
// killed part way leaves a tombstone that sweepTombstones can still recognise.
//
// The last step is by name, which is the one place a name is trusted: the name is
// compared with the verified folder (same file) and then removed with removeDirAt,
// which removes an empty directory and nothing else. If the verified folder is no
// longer at the name (moved in the window), the root is searched for it and the removal
// repeated at its new name, a few times; if it cannot be removed the call FAILS and
// names where it is, so success is only reported when the verified folder is gone.
func emptyAndRemove(parent *os.Root, desc, tomb string, verified fs.FileInfo, ph *os.Root) error {
	if removeSeamBeforeEmpty != nil {
		removeSeamBeforeEmpty(tomb)
	}
	entries, err := fs.ReadDir(ph.FS(), ".")
	if err != nil {
		return fmt.Errorf("%s was set aside as %q but could not be read: %w", desc, tomb, err)
	}
	for _, last := range []bool{false, true} {
		for _, e := range entries {
			if (e.Name() == ProfileMarkerName) != last {
				continue
			}
			if err := ph.RemoveAll(e.Name()); err != nil {
				return fmt.Errorf("%s was set aside as %q but could not be emptied: %w", desc, tomb, err)
			}
		}
	}
	if removeSeamBeforeFinal != nil {
		removeSeamBeforeFinal(tomb)
	}
	// The emptied folder's own modification time, read through the handle. findSame
	// requires it to match as well as the identity, so a folder that was created in the
	// instant after the verified one was removed and was given its freed inode number
	// (file systems that reuse them) is not mistaken for it.
	var refMod time.Time
	if fi, err := ph.Stat("."); err == nil {
		refMod = fi.ModTime()
	}
	name := tomb
	for attempt := 0; attempt < 3; attempt++ {
		now, lerr := parent.Lstat(name)
		if lerr == nil {
			if !os.SameFile(verified, now) {
				// The name holds something else: nothing is removed there. The verified
				// folder may have been moved; look for it.
				if n, ok, serr := findSame(parent, verified, refMod); serr != nil {
					return fmt.Errorf("%s was emptied but its set-aside folder %q is no longer the folder that was checked, and the root could not be searched for it: %v; nothing more was removed", desc, name, serr)
				} else if ok {
					name = n
					continue
				}
				return fmt.Errorf("%s was emptied but its set-aside folder %q is no longer the folder that was checked; nothing more was removed", desc, name)
			}
			if removeSeamAfterFinal != nil && attempt == 0 {
				removeSeamAfterFinal(name)
			}
			if removeSeamEachRound != nil {
				removeSeamEachRound(name, attempt)
			}
			if err := removeDirAt(parent, name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%s was emptied but its set-aside folder %q could not be removed: %w", desc, name, err)
			}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return fmt.Errorf("%s was emptied but its set-aside folder %q could not be examined: %w", desc, name, lerr)
		}
		n, ok, serr := findSame(parent, verified, refMod)
		if serr != nil {
			return fmt.Errorf("%s: its set-aside folder %q was removed, but the root could not be searched to confirm the verified folder is gone: %w", desc, name, serr)
		}
		if !ok {
			return nil
		}
		name = n
	}
	return fmt.Errorf("%s was emptied but its set-aside folder is still on disk as %q (it was moved while being removed); it holds nothing", desc, name)
}

// findSame searches parent's own entries for the directory that is the file want and,
// when mod is not zero, has that modification time. A listing or Lstat error other than
// the entry vanishing is returned.
func findSame(parent *os.Root, want fs.FileInfo, mod time.Time) (string, bool, error) {
	entries, err := fs.ReadDir(parent.FS(), ".")
	if err != nil {
		return "", false, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		fi, err := parent.Lstat(e.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if os.SameFile(want, fi) && (mod.IsZero() || fi.ModTime().Equal(mod)) {
			return e.Name(), true, nil
		}
	}
	return "", false, nil
}

// restoreTombstone puts a folder that failed verification back under its old name and
// returns the refusal (wrapping why). The rename never goes over something that appeared at the old
// name: if the name is taken, or the rename fails, the folder stays at the tombstone
// name and the error says so (non-zero either way).
func restoreTombstone(parent *os.Root, desc, dir, tomb string, why error) error {
	if _, err := parent.Lstat(dir); err == nil {
		return keptAside{fmt.Errorf("%s changed during the check (%w); not deleting. Its name is taken again, so the folder moved aside stays as %q", desc, why, tomb)}
	}
	// Non-replacing: a name taken between the Lstat above and this call is not replaced.
	if err := renameNoReplace(parent, tomb, dir); err != nil {
		return keptAside{fmt.Errorf("%s changed during the check (%w); not deleting. It could not be put back (%v) and stays as %q", desc, why, err, tomb)}
	}
	return fmt.Errorf("%s changed during the check (%w); not deleting", desc, why)
}

// keptAside marks the refusal of a folder that could not be put back and stays under
// its tombstone name; the text is the wrapped error's.
type keptAside struct{ err error }

func (k keptAside) Error() string { return k.err.Error() }
func (k keptAside) Unwrap() error { return k.err }

// isTombName reports whether name is exactly a tombstone name: the prefix and 32
// lower-case hex digits.
func isTombName(name string) bool {
	h, ok := strings.CutPrefix(name, tombstonePrefix)
	if !ok || len(h) != 32 {
		return false
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// sweepTombstones finishes the deletions that a killed run left: it removes a
// tombstone folder of the root only when it is a real directory (no link), opened and
// confirmed by identity, carries this installation's throwaway profile marker and
// holds no nested marker, or when it is already empty (removeDirAt takes an empty
// directory only). A tombstone with content and no marker, with another
// installation's marker, a durable one or a nested marker is left alone and counted in
// skipped. It never goes by a path: every step is through the root handle.
// Best effort: the results are returned for the caller to log (reportSweep), never as a
// failure of a purge.
func sweepTombstones(rh *managedRoot) (removed, skipped []string, errs []error) {
	entries, err := fs.ReadDir(rh.FS(), ".")
	if err != nil {
		return nil, nil, []error{err}
	}
	table, tableErr, tableRead := "", error(nil), false
	for _, e := range entries {
		name := e.Name()
		if !isTombName(name) {
			continue
		}
		li, err := rh.Lstat(name)
		if err != nil || !li.IsDir() || li.Mode()&fs.ModeSymlink != 0 {
			skipped = append(skipped, name)
			continue
		}
		ph, err := rh.OpenRoot(name)
		if err != nil {
			skipped = append(skipped, name)
			continue
		}
		hi, err := ph.Stat(".")
		if err != nil || !os.SameFile(li, hi) {
			ph.Close()
			skipped = append(skipped, name)
			continue
		}
		ok := false
		if m, merr := readMarker(ph, ProfileMarkerName, rh.own); merr == nil {
			nested, nerr := nestedMarkerIn(ph)
			ok = m.Kind == "profile" && m.Class == "throwaway" && nerr == nil && nested == ""
		} else if errors.Is(merr, fs.ErrNotExist) {
			d, oerr := ph.Open(".")
			if oerr == nil {
				has, herr := hasEntries(d)
				d.Close()
				ok = herr == nil && !has
			}
		}
		if ok {
			// A folder set aside while a browser started in it (a refusal that could not put
			// it back, or a run killed after the rename) is not finished: a live lock, a
			// process table that names it, or a table that cannot be read, keeps it.
			if h, _ := lockHeldIn(ph); h {
				ok = false
			} else {
				if !tableRead {
					table, tableErr = psCommandLines()
					tableRead = true
				}
				if tableErr != nil || strings.Contains(table, name) {
					ok = false
				}
			}
		}
		if !ok {
			ph.Close()
			skipped = append(skipped, name)
			continue
		}
		if err := emptyAndRemove(rh.Root, "tombstone", name, li, ph); err != nil {
			errs = append(errs, err)
		} else {
			removed = append(removed, name)
		}
		ph.Close()
	}
	return removed, skipped, errs
}

// ensureProfileOwned creates <root>/hat-<hat> at 0700 with its marker, or adopts an
// empty directory. An existing non-empty unmarked directory is an error.
func ensureProfileOwned(rh *managedRoot, hat, class string) error {
	st, err := profileState(rh, hat, class)
	if err != nil {
		return err
	}
	dir := ManagedProfileDirName(hat)
	switch st {
	case profAbsent:
		if err := rh.Mkdir(dir, 0o700); err != nil {
			return fmt.Errorf("create profile dir for hat %q: %w", hat, err)
		}
		fallthrough
	case profEmpty:
		if err := writeMarker(rh.Root, dir+"/"+ProfileMarkerName, marker{Kind: "profile", Hat: hat, Class: class}, rh.own); err != nil {
			return fmt.Errorf("write profile marker for hat %q: %w", hat, err)
		}
	case profOwned:
		rel := dir + "/" + ProfileMarkerName
		if err := adoptMarker(rh.Root, rel, marker{Kind: "profile", Hat: hat, Class: class}, rh.own); err != nil {
			return err
		}
	}
	return nil
}

// purgeManaged deletes the throwaway profile dir (= <root>/hat-<hat>) only if every
// ownership and containment check passes, the markers carrying installation own.
// Reports whether anything was removed. A nonexistent or empty directory is a no-op.
func purgeManaged(dir, root, hat string, own Owner) (bool, error) {
	return purgeManagedLog(dir, root, hat, own, nil)
}

// purgeManagedLog is purgeManaged; report (nil: none) receives the result of the
// tombstone sweep that follows a purge that met nothing wrong.
func purgeManagedLog(dir, root, hat string, own Owner, report sweepReport, held ...func(string) (bool, string)) (removedOut bool, errOut error) {
	// Deletion never adopts. (Under the adoption flag, launch opens its root with
	// adoption and deletes a version 1 throwaway profile without rewriting its marker.)
	own.AdoptLegacy = false
	if dir == "" {
		return false, nil
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if !safeToPurgeInFolder(dir, root, "") {
		return false, fmt.Errorf("refusing to delete %q: it is not a directory directly inside the profiles root %q, or the root is not acceptable", dir, root)
	}
	homes := managedHomes()
	rh, err := openManagedRoot(root, homes, false, own)
	if err != nil {
		return false, err
	}
	defer rh.Close()
	defer func() {
		// Only after a purge that met nothing wrong: finish what a killed run left.
		// Best effort; a purge that was refused or failed does not sweep.
		if errOut == nil {
			report.run(rh)
		}
	}()
	if err := profileLocation(rh, dir, hat); err != nil {
		return false, err
	}
	st, err := profileState(rh, hat, "throwaway")
	if err != nil {
		return false, err
	}
	if st != profOwned {
		return false, nil
	}
	if err := removeOwnedProfile(rh, hat, dir, held...); err != nil {
		return false, err
	}
	return true, nil
}

// sweepReport receives the outcome of sweepTombstones; nil is allowed.
type sweepReport func(removed, skipped []string, errs []error)

// run sweeps rh and reports the outcome (to nothing when r is nil: the sweep still runs).
func (r sweepReport) run(rh *managedRoot) {
	removed, skipped, errs := sweepTombstones(rh)
	if r != nil {
		r(removed, skipped, errs)
	}
}

// logSweep is the sweepReport that writes the outcome to log under cfg's event names:
// removed tombstones at info, refused tombstones and errors at warn. Names only.
func logSweep(cfg Config, log Logger) sweepReport {
	return func(removed, skipped []string, errs []error) {
		if len(removed) > 0 {
			log.Info(cfg.event("sweep.removed"), map[string]any{"tombstones": removed})
		}
		if len(skipped) > 0 {
			log.Warn(cfg.event("sweep.skipped"), map[string]any{"tombstones": skipped})
		}
		for _, e := range errs {
			log.Warn(cfg.event("sweep.error"), map[string]any{"detail": e.Error()})
		}
	}
}
