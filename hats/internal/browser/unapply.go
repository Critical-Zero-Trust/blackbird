package browser

// unapply.go — the removal side of `blackbird hats apply`. It is deletion code.
//
// The install record is a list of CANDIDATES, never proof. Every candidate is checked
// again, now, with the checks launch uses (CheckManagedRoot's validation, openManagedRoot,
// readMarker, profileStateIn, nestedMarkerIn) and removed only through an open handle
// on the profiles root or on the folder itself. What this file may delete is exactly:
//
//   - a marker file this installation wrote (valid, version 2, this installation's id,
//     the kind and hat its position says) in a folder that holds nothing else;
//   - a folder the record says apply made, once it holds nothing at all (removed by
//     unlinkat with AT_REMOVEDIR on the parent's handle: the kernel removes an empty
//     directory and nothing else, never a file, a link or a folder with content);
//   - the profiles root, if the record says apply made it and it holds nothing else.
//
// Nothing else is ever deleted: not a folder with any other content, not a folder
// whose marker is another installation's, a version 1 marker or invalid, not an entry
// that is not directly <root>/hat-<name> (or the root), not a link.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// UnapplyJournal keeps the install record in step with the removals. Drop removes the
// given paths from the record and is called only AFTER a path was removed or found
// gone, so a run killed at any point leaves a record that still lists everything that
// may still be there; the next run finds what is gone and drops it. A folder is
// removed only while it holds this installation's marker as its only content, so a
// kill between the removal of the marker and of the (then empty) folder leaves an
// empty folder that the next run reports and does not remove (see docs/reference/behaviour.md in the hats folder).
type UnapplyJournal interface {
	Drop(paths ...string) error
}

// UnapplyLeft is one candidate that was not removed. Refused is true when a check
// failed (a candidate the run does not trust); false when the folder is the user's
// (it holds other content) or was not made by apply.
type UnapplyLeft struct {
	Path    string
	Reason  string
	Refused bool
}

// UnapplyResult says what Unapply did (or, in a dry run, would do).
type UnapplyResult struct {
	Removed []string // markers and folders removed (would be removed, in a dry run)
	Gone    []string // candidates that were already absent
	Left    []UnapplyLeft
}

// Failed reports whether any candidate was refused (a check failed or a removal failed).
func (r UnapplyResult) Failed() bool {
	for _, l := range r.Left {
		if l.Refused {
			return true
		}
	}
	return false
}

// unapplyAfterCheck is a test seam called with the path of a marker or folder after
// every check on it passed and immediately before the removing call: the instant in
// which another program can swap that path.
var unapplyAfterCheck = func(string) {}

// unapplyAfterExamine and unapplyAfterRead are test seams for the two later instants in
// which a marker can be swapped: after the marker was examined and before it is opened
// (the first), and after its bytes were read and before it is examined again (the second).
var unapplyAfterExamine = func(string) {}
var unapplyAfterRead = func(string) {}

// Unapply removes what the candidate lists name, under the rules in the file comment.
// root is the configured profiles root; folders and markers are the record's entries.
// With dry set nothing is written or removed and the result says what would happen.
// The journal may be nil only in a dry run.
func Unapply(root string, folders, markers []string, own Owner, dry bool, j UnapplyJournal) UnapplyResult {
	own.AdoptLegacy = false // deletion never adopts
	var res UnapplyResult
	root = filepath.Clean(root)
	u := &unapplier{root: root, own: own, dry: dry, j: j, res: &res}
	u.run(folders, markers)
	return res
}

type unapplier struct {
	root string
	own  Owner
	dry  bool
	j    UnapplyJournal
	res  *UnapplyResult
}

func (u *unapplier) left(path, reason string, refused bool) {
	u.res.Left = append(u.res.Left, UnapplyLeft{Path: path, Reason: reason, Refused: refused})
}

// leftDir names the folder and, when the record lists it, its marker too: both
// entries were candidates and neither was removed.
func (u *unapplier) leftDir(d *hatDir, reason string, refused bool) {
	u.left(d.path, reason, refused)
	if d.markerListed {
		u.left(d.markerPath(), reason, refused)
	}
}

func (u *unapplier) removed(path string) { u.res.Removed = append(u.res.Removed, path) }

func (u *unapplier) drop(paths ...string) error {
	if u.dry || u.j == nil {
		return nil
	}
	return u.j.Drop(paths...)
}

// hatDir is what the candidate lists say about one folder.
type hatDir struct {
	path         string
	name         string // "" for the root
	folderListed bool
	markerListed bool
}

func (d hatDir) markerPath() string {
	if d.name == "" {
		return filepath.Join(d.path, RootMarkerName)
	}
	return filepath.Join(d.path, ProfileMarkerName)
}

// classify turns the lists into per-folder facts. An entry that is not exactly the
// root, <root>/hat-<name>, the root marker, or <root>/hat-<name>/<profile marker> is
// refused and takes no part in anything.
func (u *unapplier) classify(folders, markers []string) (rootD *hatDir, hats []*hatDir) {
	byPath := map[string]*hatDir{}
	get := func(p string) *hatDir {
		d := byPath[p]
		if d == nil {
			d = &hatDir{path: p}
			if p != u.root {
				d.name = strings.TrimPrefix(filepath.Base(p), ProfileDirPrefix)
			}
			byPath[p] = d
		}
		return d
	}
	validHat := func(p string) bool {
		b := filepath.Base(p)
		return filepath.Dir(p) == u.root && strings.HasPrefix(b, ProfileDirPrefix) && len(b) > len(ProfileDirPrefix) && !strings.ContainsAny(b, "\x00")
	}
	clean := func(p string) bool {
		return p != "" && !strings.ContainsRune(p, 0) && filepath.IsAbs(p) && filepath.Clean(p) == p
	}
	for _, p := range folders {
		switch {
		case !clean(p):
			u.left(p, "not an absolute, clean path; not removed", true)
		case p == u.root || validHat(p):
			get(p).folderListed = true
		default:
			u.left(p, "not the profiles root and not a hat folder directly inside it; not removed", true)
		}
	}
	for _, p := range markers {
		if !clean(p) {
			u.left(p, "not an absolute, clean path; not removed", true)
			continue
		}
		dir := filepath.Dir(p)
		switch {
		case dir == u.root && filepath.Base(p) == RootMarkerName:
			get(u.root).markerListed = true
		case validHat(dir) && filepath.Base(p) == ProfileMarkerName:
			get(dir).markerListed = true
		default:
			u.left(p, "not an ownership marker at a place apply writes one; not removed", true)
		}
	}
	for p, d := range byPath {
		if p == u.root {
			rootD = d
		} else {
			hats = append(hats, d)
		}
	}
	sort.Slice(hats, func(i, j int) bool { return hats[i].path < hats[j].path })
	return rootD, hats
}

func (u *unapplier) refuseAll(rootD *hatDir, hats []*hatDir, why string) {
	all := hats
	if rootD != nil {
		all = append([]*hatDir{rootD}, hats...)
	}
	for _, d := range all {
		u.left(d.path, why, true)
	}
}

func (u *unapplier) goneAll(rootD *hatDir, hats []*hatDir) {
	all := hats
	if rootD != nil {
		all = append([]*hatDir{rootD}, hats...)
	}
	for _, d := range all {
		var ps []string
		if d.folderListed {
			ps = append(ps, d.path)
		}
		if d.markerListed {
			ps = append(ps, d.markerPath())
		}
		if err := u.drop(ps...); err != nil {
			u.left(d.path, "already absent, but the install record could not be updated: "+err.Error(), true)
			continue
		}
		u.res.Gone = append(u.res.Gone, ps...)
	}
}

func (u *unapplier) run(folders, markers []string) {
	rootD, hats := u.classify(folders, markers)
	if rootD == nil && len(hats) == 0 {
		return
	}
	// The root itself must be a real folder, not a link (by Lstat), before anything.
	if fi, err := os.Lstat(u.root); err == nil && (fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir()) {
		u.refuseAll(rootD, hats, "the profiles root is a link or not a folder; nothing in it is touched")
		return
	}
	homes := managedHomes()
	// The checks launch applies to a root. An empty root is reported by launch's check
	// with an error only when it sits where other applications keep data (adoption
	// rule); for removing an EMPTY folder the record says apply made, that is no reason
	// to refuse, and every other error still is.
	st, err := checkManagedRoot(u.root, homes, u.own)
	if err != nil && st != RootEmpty {
		u.refuseAll(rootD, hats, "the profiles root fails launch's checks: "+err.Error())
		return
	}
	switch st {
	case RootAbsent:
		u.goneAll(rootD, hats)
		return
	case RootEmpty:
		u.emptyRoot(rootD, hats)
		return
	}
	rh, err := openManagedRoot(u.root, homes, false, u.own)
	if err != nil {
		u.refuseAll(rootD, hats, "the profiles root cannot be opened as this installation's: "+err.Error())
		return
	}
	defer rh.Close()
	for _, d := range hats {
		if !u.hat(rh, d) {
			return // the record could not be kept in step: stop before removing more
		}
	}
	if rootD != nil {
		u.rootStep(rh, rootD)
	}
}

// emptyRoot handles a profiles root that exists, is empty and has no marker: nothing
// is in it, so every hat entry is gone, and the folder itself is never removed (an
// unmarked folder is not shown to be the one apply made).
func (u *unapplier) emptyRoot(rootD *hatDir, hats []*hatDir) {
	u.goneAll(nil, hats)
	if rootD == nil {
		return
	}
	if rootD.markerListed {
		if err := u.drop(rootD.markerPath()); err != nil {
			u.left(rootD.path, "the install record could not be updated: "+err.Error(), true)
			return
		}
		u.res.Gone = append(u.res.Gone, rootD.markerPath())
	}
	if rootD.folderListed {
		u.left(rootD.path, "is empty and has no ownership marker (possibly left by an interrupted uninstall); an unmarked folder is never removed by uninstall: run `blackbird hats apply`, which marks it again, and then `blackbird hats uninstall` finishes it", true)
	}
}

// hat handles <root>/hat-<name>. It returns false when the record could not be kept
// in step and the run must stop.
func (u *unapplier) hat(rh *managedRoot, d *hatDir) bool {
	dir := ManagedProfileDirName(d.name)
	if filepath.Join(u.root, dir) != d.path {
		u.left(d.path, "not a hat folder directly inside the profiles root; not removed", true)
		return true
	}
	fi, err := rh.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			u.goneEntries(d)
			return true
		}
		u.leftDir(d, "cannot be examined: "+err.Error(), true)
		return true
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		u.leftDir(d, "is a link or not a folder; never followed, not removed", true)
		return true
	}
	ph, err := rh.OpenRoot(dir)
	if err != nil {
		u.leftDir(d, "cannot be opened: "+err.Error(), true)
		return true
	}
	defer ph.Close()
	if err := sameProfileFolder(rh, ph, dir); err != nil {
		u.left(d.path, "changed while it was being opened; not removed", true)
		return true
	}
	names, err := listNames(ph)
	if err != nil {
		u.left(d.path, "cannot be read: "+err.Error(), true)
		return true
	}
	hasMarker := false
	for _, n := range names {
		if n == ProfileMarkerName {
			hasMarker = true
		}
	}
	if !hasMarker {
		return u.hatWithoutMarker(rh, ph, d, dir, names)
	}
	// A marker: it must be a valid one of THIS installation for exactly this hat, by
	// the same reader and the same state check launch uses, read through the handle.
	m, mb, err := readMarkerBytes(ph, ProfileMarkerName, u.own)
	if err != nil {
		u.left(d.markerPath(), "the marker is not this installation's valid marker ("+err.Error()+"); folder and marker left untouched", true)
		return true
	}
	if m.Kind != "profile" || m.Hat != d.name {
		u.left(d.markerPath(), "the marker is for a different kind or hat; folder and marker left untouched", true)
		return true
	}
	if st, err := profileStateIn(ph, u.own, d.name, m.Class); err != nil || st != profOwned {
		if err == nil {
			err = fmt.Errorf("state %q", st)
		}
		u.left(d.path, "launch's check refuses it: "+err.Error(), true)
		return true
	}
	// Profile data first: a folder that holds anything besides its marker is kept as it
	// is, without walking it (the walk would refuse a profile for a nested marker or
	// an unreadable cache folder, and the user's data is not this tool's to judge).
	if len(names) != 1 {
		u.left(d.path, fmt.Sprintf("holds %d other entries besides its marker (your profile data); folder and marker kept", len(names)-1), false)
		return true
	}
	if nested, err := nestedMarkerIn(ph); err != nil || nested != "" {
		if err == nil {
			err = fmt.Errorf("it contains another ownership marker (%s)", nested)
		}
		u.left(d.path, "could not be cleared of nested markers: "+err.Error(), true)
		return true
	}
	// Every check passed. Remove the marker, then the (now empty) folder.
	mp := d.markerPath()
	if u.dry {
		u.removed(mp)
		if d.folderListed {
			u.removed(d.path)
		} else {
			u.left(d.path, "folder was not made by apply (it existed before); kept", false)
		}
		return true
	}
	if err := u.removeMarker(rh, ph, dir, ProfileMarkerName, mp, mb); err != nil {
		u.left(d.path, err.Error(), true)
		return true
	}
	// The marker is gone. Data may have arrived since the emptiness check (a browser
	// writing into the profile): then the marker goes back, exactly as apply writes
	// it, and the folder is kept as it was.
	if names, err := listNames(ph); err != nil || len(names) != 0 {
		u.restoreMarker(ph, m, d, "received other content while uninstall ran")
		return true
	}
	if !d.folderListed {
		u.removed(mp)
		if err := u.drop(mp); err != nil {
			u.left(d.path, "the marker was removed but the install record could not be updated: "+err.Error(), true)
			return false
		}
		u.left(d.path, "folder was not made by apply (it existed before); kept", false)
		return true
	}
	return u.removeHatDir(rh, ph, d, dir, m, mp)
}

// restoreMarker writes the marker back with the exclusive create apply uses, after a
// run found the folder no longer empty once the marker was gone.
func (u *unapplier) restoreMarker(h *os.Root, m marker, d *hatDir, why string) {
	if err := writeMarker(h, filepath.Base(d.markerPath()), m, u.own); err != nil {
		u.left(d.path, why+", and its marker could not be put back ("+err.Error()+"); the folder is kept without its marker, `blackbird hats apply` cannot mark a folder that holds data", true)
		return
	}
	u.left(d.path, why+"; its marker was put back and the folder is kept", false)
}

// hatWithoutMarker: no marker in the folder. With other content it is not ours to touch.
// Empty, it is either a folder apply did not make, or one whose marker an interrupted
// run (or the user) removed; an empty folder with no marker is never removed here,
// because nothing then shows that it is the folder apply made.
func (u *unapplier) hatWithoutMarker(rh *managedRoot, ph *os.Root, d *hatDir, dir string, names []string) bool {
	if len(names) > 0 {
		u.left(d.path, "has no ownership marker and holds other content; never removed", true)
		return true
	}
	if d.markerListed {
		// The marker apply wrote is gone: drop the entry.
		if u.dry {
			u.res.Gone = append(u.res.Gone, d.markerPath())
		} else {
			if err := u.drop(d.markerPath()); err != nil {
				u.left(d.path, "the install record could not be updated: "+err.Error(), true)
				return false
			}
			u.res.Gone = append(u.res.Gone, d.markerPath())
		}
	}
	if d.folderListed {
		u.left(d.path, "is empty and has no ownership marker (possibly left by an interrupted uninstall); an unmarked folder is never removed by uninstall: run `blackbird hats apply`, which marks it again, and then `blackbird hats uninstall` finishes it", true)
	} else if d.markerListed {
		u.left(d.path, "folder was not made by apply (it existed before); kept", false)
	}
	return true
}

// removeHatDir removes the empty hat folder by unlinkat(AT_REMOVEDIR) on the root
// handle after checking that the handle on it is still what the name refers to and
// that it is still empty. The call can remove an empty directory and nothing else: a
// file or a link swapped in at the name gets ENOTDIR and survives, a folder that
// received content gets ENOTEMPTY and survives (its marker is then put back).
func (u *unapplier) removeHatDir(rh *managedRoot, ph *os.Root, d *hatDir, dir string, m marker, mp string) bool {
	if err := sameProfileFolder(rh, ph, dir); err != nil {
		u.left(d.path, "changed before it could be removed; not removed", true)
		return true
	}
	if names, err := listNames(ph); err != nil || len(names) != 0 {
		u.restoreMarker(ph, m, d, "received other content while uninstall ran")
		return true
	}
	unapplyAfterCheck(d.path)
	if err := removeDirAt(rh.Root, dir); err != nil {
		if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
			u.restoreMarker(ph, m, d, "received other content while uninstall ran")
			return true
		}
		// The marker was removed from the folder this run checked; the name now
		// refers to something else (or the call failed): it is left exactly as found.
		u.removed(mp)
		if derr := u.drop(mp); derr != nil {
			u.left(d.path, "the marker was removed but the install record could not be updated: "+derr.Error(), true)
			return false
		}
		u.left(d.path, "was replaced or could not be removed (kept as found): "+err.Error(), true)
		return true
	}
	u.removed(mp)
	if err := u.drop(mp); err != nil {
		u.left(d.path, "the marker was removed but the install record could not be updated: "+err.Error(), true)
		return false
	}
	u.removed(d.path)
	if err := u.drop(d.path); err != nil {
		u.left(d.path, "the folder was removed but the install record could not be updated: "+err.Error(), true)
		return false
	}
	return true
}

// goneEntries drops the record's entries for a folder that is no longer there.
func (u *unapplier) goneEntries(d *hatDir) {
	var ps []string
	if d.folderListed {
		ps = append(ps, d.path)
	}
	if d.markerListed {
		ps = append(ps, d.markerPath())
	}
	if err := u.drop(ps...); err != nil {
		u.left(d.path, "already absent, but the install record could not be updated: "+err.Error(), true)
		return
	}
	u.res.Gone = append(u.res.Gone, ps...)
}

// removeMarker unlinks the marker through the handle on its folder, after reading it
// once more and requiring the same bytes and the same file as the validated read.
func (u *unapplier) removeMarker(rh *managedRoot, ph *os.Root, dir, name, display string, want []byte) error {
	if dir != "" {
		if err := sameProfileFolder(rh, ph, dir); err != nil {
			return errors.New("the folder changed before its marker could be removed; nothing removed")
		}
	}
	unapplyAfterCheck(display)
	before, err := ph.Lstat(name)
	if err != nil {
		return fmt.Errorf("the marker cannot be examined: %w", err)
	}
	if !before.Mode().IsRegular() {
		return errors.New("the marker is no longer a regular file; not removed")
	}
	unapplyAfterExamine(display)
	f, err := ph.OpenFile(name, os.O_RDONLY|policyOpenFlags, 0)
	if err != nil {
		return fmt.Errorf("the marker cannot be opened: %w", err)
	}
	if hi, herr := f.Stat(); herr != nil || !os.SameFile(before, hi) {
		f.Close()
		return errors.New("the marker is no longer the file that was examined; not removed")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxMarkerBytes+1))
	f.Close()
	if err != nil || string(b) != string(want) {
		return errors.New("the marker changed after it was validated; not removed")
	}
	unapplyAfterRead(display)
	after, err := ph.Lstat(name)
	if err != nil || !os.SameFile(before, after) {
		return errors.New("the marker was replaced after it was validated; not removed")
	}
	// By identity: the entry is moved aside, compared with the file checked above and
	// only then removed; anything else at the name is put back, never deleted.
	if err := RemoveFileIfSame(ph, name, before); err != nil {
		return fmt.Errorf("the marker could not be removed: %w", err)
	}
	return nil
}

// rootStep removes the root marker and, if the record lists the folder, the folder,
// once every hat folder has been dealt with and nothing but the marker is left.
func (u *unapplier) rootStep(rh *managedRoot, d *hatDir) {
	names, err := listNames(rh.Root)
	if err != nil {
		u.left(d.path, "cannot be read: "+err.Error(), true)
		return
	}
	m, mb, err := readMarkerBytes(rh.Root, RootMarkerName, u.own)
	if err != nil || m.Kind != "root" {
		if err == nil {
			err = errors.New("not a root marker")
		}
		u.left(d.markerPath(), "the marker is not this installation's valid root marker ("+err.Error()+"); left untouched", true)
		return
	}
	if !d.markerListed && !d.folderListed {
		return
	}
	if u.dry {
		// Nothing was removed in a dry run: count as gone what the run would remove.
		would := map[string]bool{}
		for _, p := range u.res.Removed {
			would[p] = true
		}
		var rest []string
		for _, n := range names {
			if !would[filepath.Join(u.root, n)] {
				rest = append(rest, n)
			}
		}
		names = rest
	}
	if len(names) != 1 {
		u.left(d.path, fmt.Sprintf("holds %d other entries besides its marker (%s); root and marker kept", len(names)-1, otherNames(names, RootMarkerName)), false)
		return
	}
	mp := d.markerPath()
	if u.dry {
		u.removed(mp)
		if d.folderListed {
			u.removed(d.path)
		} else {
			u.left(d.path, "profiles root was not made by apply (it existed before); kept", false)
		}
		return
	}
	if err := u.removeMarker(rh, rh.Root, "", RootMarkerName, mp, mb); err != nil {
		u.left(d.path, err.Error(), true)
		return
	}
	// The root's marker is gone; if anything arrived meanwhile it goes back.
	if rest, err := listNames(rh.Root); err != nil || len(rest) != 0 {
		u.restoreMarker(rh.Root, m, d, "received other content while uninstall ran")
		return
	}
	if !d.folderListed {
		u.removed(mp)
		if err := u.drop(mp); err != nil {
			u.left(d.path, "the marker was removed but the install record could not be updated: "+err.Error(), true)
			return
		}
		u.left(d.path, "profiles root was not made by apply (it existed before); kept", false)
		return
	}
	u.removeRootDir(rh, d, m, mp)
}

// otherNames lists up to three of the names that are not skip, for a message.
func otherNames(names []string, skip string) string {
	var o []string
	for _, n := range names {
		if n != skip {
			o = append(o, n)
		}
	}
	sort.Strings(o)
	if len(o) > 3 {
		return strings.Join(o[:3], ", ") + ", ..."
	}
	return strings.Join(o, ", ")
}

// removeRootDir removes the empty profiles root by unlinkat(AT_REMOVEDIR) on a handle
// on its parent, after requiring the name there to be the very folder the root handle
// is open on. The call removes an empty directory and nothing else: a file or a link
// swapped in at the root's name (in the parent, outside the profiles root) gets
// ENOTDIR and survives.
func (u *unapplier) removeRootDir(rh *managedRoot, d *hatDir, m marker, mp string) {
	if u.dry {
		u.removed(d.path)
		return
	}
	pr, err := resolve(filepath.Dir(d.path))
	if err != nil {
		u.left(d.path, "its parent cannot be resolved: "+err.Error(), true)
		return
	}
	ph, err := os.OpenRoot(pr)
	if err != nil {
		u.left(d.path, "its parent cannot be opened: "+err.Error(), true)
		return
	}
	defer ph.Close()
	base := filepath.Base(d.path)
	li, err := ph.Lstat(base)
	if err != nil || !li.IsDir() || li.Mode()&fs.ModeSymlink != 0 {
		u.left(d.path, "is no longer a real folder at its path; not removed", true)
		return
	}
	hi, err := rh.Stat(".")
	if err != nil || !os.SameFile(li, hi) {
		u.left(d.path, "changed before it could be removed; not removed", true)
		return
	}
	if names, err := listNames(rh.Root); err != nil || len(names) != 0 {
		u.restoreMarker(rh.Root, m, d, "received other content while uninstall ran")
		return
	}
	unapplyAfterCheck(d.path)
	if err := removeDirAt(ph, base); err != nil {
		if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
			u.restoreMarker(rh.Root, m, d, "received other content while uninstall ran")
			return
		}
		u.removed(mp)
		if derr := u.drop(mp); derr != nil {
			u.left(d.path, "the marker was removed but the install record could not be updated: "+derr.Error(), true)
			return
		}
		u.left(d.path, "was replaced or could not be removed (kept as found): "+err.Error(), true)
		return
	}
	u.removed(mp)
	if err := u.drop(mp); err != nil {
		u.left(d.path, "the marker was removed but the install record could not be updated: "+err.Error(), true)
		return
	}
	u.removed(d.path)
	if err := u.drop(d.path); err != nil {
		u.left(d.path, "the folder was removed but the install record could not be updated: "+err.Error(), true)
	}
}

// listNames returns the names in the folder h is open on. An unreadable folder is an
// error, never "empty".
func listNames(h *os.Root) ([]string, error) {
	d, err := h.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	return names, nil
}
