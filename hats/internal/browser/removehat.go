package browser

// removehat.go — `blackbird hats remove <hat>`: delete one hat's profile data and
// nothing else (a way to forget one hat without touching the rest; for a throwaway hat,
// the data its last session left until the next launch). It is deletion code.
//
// Every refusal comes before anything is touched. The delete itself is the one
// by-identity path every hat folder uses (removeCheckedDir, written so that a folder swapped in after the check is never emptied): the folder
// that was checked is renamed to a tombstone, opened, compared with the checked
// folder and checked again through the open handle, and only then emptied through that
// handle (its marker last) and removed. A folder swapped in after the check is put
// back and survives. Nothing here removes anything by path (no os.RemoveAll).

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// RemoveHatResult says what RemoveHatData did (or, with dry set, would do).
type RemoveHatResult struct {
	Dir    string // <root>/hat-<name>
	Marker string // the folder's ownership marker
	Absent bool   // no folder and no leftover tombstone of this hat: nothing to remove
	// FolderAbsent is true when there was no hat folder (leftover tombstones may still have been found).
	FolderAbsent bool
	// Empty is true for a throwaway hat whose folder holds nothing but its marker: there is no data
	// in it to remove, and the folder is kept (leftover tombstones may still have been found).
	Empty bool
	// Tombstones are the names, in the profiles root, of this hat's own tombstones of its class (a
	// run killed after the rename left them): finished, or in a dry run the ones a real run would finish.
	Tombstones []string
}

// RemoveHatOptions are the seams of RemoveHatData; the zero value is production.
type RemoveHatOptions struct {
	// InUse reports whether a running browser holds the folder dir (open as ph). Nil
	// means the production check: Chrome's SingletonLock in the folder when it names a
	// running process, cannot be read or names another computer (removeLockHeld), the
	// process table's --user-data-dir text match, and the folder under another spelling.
	InUse func(dir string, ph *os.Root) bool
	// beforeOpen, when set, is called with the folder's path after the scans and before the folder
	// is opened and compared with the first look; unexported like the package's other seams, set
	// only by this package's tests.
	beforeOpen func(dir string)
	// AfterCheck, when set, is called with the folder's path after every check passed
	// and immediately before the delete; only tests set it.
	AfterCheck func(dir string)
}

func (o RemoveHatOptions) inUse(dir string, ph *os.Root) bool {
	if o.InUse != nil {
		return o.InUse(dir, ph)
	}
	if h, _ := removeLockHeld(ph); h {
		return true
	}
	return flushInUse(dir, ph)
}

// lockHostName is the name of this computer that a lock's host part is compared with.
// A package-level var so a test can set it; production is os.Hostname.
var lockHostName = os.Hostname

// removeLockHeld judges Chrome's SingletonLock in the folder open as ph for a removal.
// It is launch's check (lockState: held when the lock names a running process or cannot
// be read or understood; a lock whose process is gone says nothing), plus one rule of
// its own: a lock that names another computer is held, because its process id says
// nothing about a browser running there (a folder shared between computers). The host
// part is the text before the last "-", compared byte for byte with this computer's name;
// a name that cannot be read is held. A wrong "held" only refuses a removal.
func removeLockHeld(ph *os.Root) (bool, string) {
	fi, err := ph.Lstat("SingletonLock")
	if h, why := lockState(fi, err, func() (string, error) { return ph.Readlink("SingletonLock") }); h {
		return true, why
	}
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false, heldNot
	}
	target, err := ph.Readlink("SingletonLock")
	if err != nil {
		return true, heldLockOdd
	}
	i := strings.LastIndexByte(target, '-')
	if i < 0 {
		return true, heldLockOdd
	}
	me, err := lockHostName()
	if err != nil || me == "" {
		return true, "the lock file in the folder names a computer and this computer's name cannot be read, so a running browser cannot be ruled out"
	}
	if host := target[:i]; host != me {
		return true, "the lock file in the folder names another computer (" + strconv.Quote(host) + "), where a browser may be running"
	}
	return false, heldNot
}

// RemoveHatData deletes the profile data of the hat name of cfg, after re-checking it
// with the checks launch applies. A durable and a throwaway hat get the same checks and
// the same deletion (for a throwaway hat, the data its last session left until the next
// launch empties it). It refuses, before touching anything, an unknown hat, a hat whose
// folder is not directly inside the profiles root, has no marker or carries another
// installation's, another hat's or another class's marker, holds a nested root or
// profile marker, or is held by a running browser. A throwaway hat whose folder holds
// only its marker has nothing to remove (res.Empty; the folder is kept). The hat's entry
// in the configuration is not touched. With dry set nothing is changed. d.Log (nil-safe)
// receives one event, "remove" (or "remove.refused").
func RemoveHatData(cfg Config, name string, dry bool, d Deps, opt RemoveHatOptions) (res RemoveHatResult, err error) {
	log := safeLogger(d.Log)
	defer func() {
		switch {
		case err != nil:
			log.Warn(cfg.event("remove.refused"), map[string]any{"group": name, "detail": err.Error()})
		case !dry && !res.Absent && !(res.Empty && len(res.Tombstones) == 0):
			log.Info(cfg.event("remove"), map[string]any{"group": name, "profile_dir": res.Dir})
		}
	}()
	hat, found := cfg.Hat(name)
	if !found {
		return res, fmt.Errorf("hat %q is not configured", name)
	}
	class := hat.Durability
	if class != "durable" && class != "throwaway" {
		return res, fmt.Errorf("hat %q: class must be durable or throwaway", name)
	}
	root := cfg.guardRoot(hat)
	if root == "" {
		return res, fmt.Errorf("hat %q has no managed profiles root; refusing to remove anything", name)
	}
	own := cfg.owner(false) // deletion never adopts
	rh, err := openManagedRoot(root, managedHomes(), false, own)
	if err != nil {
		return res, err
	}
	defer rh.Close()
	profileDir := expandHome(hat.ProfileDir)
	if err := profileLocation(rh, profileDir, name); err != nil {
		return res, err
	}
	dir := ManagedProfileDirName(name)
	res.Dir = profileDir
	res.Marker = profileDir + "/" + ProfileMarkerName
	// This hat's own leftover tombstones (read-only look; they are finished only after every
	// refusal below has been passed).
	tombs, err := ownTombstones(rh, name, class, profileDir, opt)
	if err != nil {
		return res, err
	}
	res.Tombstones = tombs
	before, err := rh.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			res.FolderAbsent = true
			res.Absent = len(tombs) == 0
			if dry || len(tombs) == 0 {
				return res, nil
			}
			return res, finishOwnTombstones(rh, name, class, profileDir, opt)
		}
		return res, err
	}
	st, err := profileState(rh, name, class)
	if err != nil {
		return res, err
	}
	if st != profOwned {
		return res, fmt.Errorf("profile directory for hat %q has no ownership marker; it is not this tool's to remove", name)
	}
	if nested, err := nestedMarker(rh, dir); err != nil {
		return res, fmt.Errorf("profile directory for hat %q could not be scanned for a nested profiles root; not removing: %w", name, err)
	} else if nested != "" {
		return res, fmt.Errorf("profile directory for hat %q contains another profiles root or profile (%s); not removing it. Move that directory out of the profile", name, nested)
	}
	if opt.beforeOpen != nil {
		opt.beforeOpen(profileDir)
	}
	ph, err := rh.OpenRoot(dir)
	if err != nil {
		return res, fmt.Errorf("profile directory for hat %q cannot be opened: %w", name, err)
	}
	opened, serr := ph.Stat(".")
	after, lerr := rh.Lstat(dir)
	if serr != nil || lerr != nil || !os.SameFile(before, opened) || !os.SameFile(before, after) {
		ph.Close()
		return res, fmt.Errorf("profile directory for hat %q changed during the check; not removing", name)
	}
	busy := opt.inUse(profileDir, ph)
	locked, why := removeLockHeld(ph)
	var onlyMarker bool
	var rerr error
	if !busy && class == "throwaway" {
		onlyMarker, rerr = holdsOnlyMarker(ph)
	}
	ph.Close()
	if busy {
		if locked {
			return res, fmt.Errorf("the browser is running in hat %q, or a browser that crashed left its lock file %s (%s); quit the browser, or remove that lock file if no browser runs", name, filepath.Join(profileDir, "SingletonLock"), why)
		}
		return res, fmt.Errorf("the browser is running in hat %q (or the process table cannot be read); quit the browser first", name)
	}
	if rerr != nil {
		return res, fmt.Errorf("profile directory for hat %q cannot be listed: %w", name, rerr)
	}
	res.Empty = onlyMarker
	if dry {
		return res, nil
	}
	if err := finishOwnTombstones(rh, name, class, profileDir, opt); err != nil {
		return res, err
	}
	if res.Empty {
		return res, nil
	}
	if opt.AfterCheck != nil {
		opt.AfterCheck(profileDir)
	}
	desc := fmt.Sprintf("profile directory for hat %q", name)
	err = removeCheckedDir(rh.Root, desc, dir, before, func(ph *os.Root) error {
		if _, err := profileStateIn(ph, rh.own, name, class); err != nil {
			return err
		}
		if nested, err := nestedMarkerIn(ph); err != nil || nested != "" {
			return errors.New("could not be scanned clean of nested markers")
		}
		// The folder is checked again under its tombstone name, where only the
		// lock and the folder's identity can still show a running browser.
		if opt.inUse(profileDir, ph) {
			return errors.New("is held by a running browser")
		}
		return nil
	})
	return res, err
}

// holdsOnlyMarker reports whether the folder open as ph holds nothing but its ownership
// marker (a throwaway hat whose data is already gone).
func holdsOnlyMarker(ph *os.Root) (bool, error) {
	entries, err := fs.ReadDir(ph.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Name() != ProfileMarkerName {
			return false, nil
		}
	}
	return true, nil
}

// removeTombAfterLstat is a test seam (nil in production): called with a tombstone's name after it
// was looked at and before it is opened.
var removeTombAfterLstat func(tomb string)

// ownTombstone looks at the root's entry tomb and reports whether it is a leftover of this
// hat's folder of class class: a real directory (no link), opened and confirmed by identity,
// whose marker is this installation's profile marker for this hat and that class. Anything
// else is not this hat's to claim (another hat's or class's tombstone; an unmarked one is
// nobody's). The open handle is returned for the caller to close.
func ownTombstone(rh *managedRoot, hat, class, tomb string) (li fs.FileInfo, ph *os.Root, ours bool) {
	li, err := rh.Lstat(tomb)
	if err != nil || !li.IsDir() || li.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, false
	}
	if removeTombAfterLstat != nil {
		removeTombAfterLstat(tomb)
	}
	ph, err = rh.OpenRoot(tomb)
	if err != nil {
		return nil, nil, false
	}
	hi, err := ph.Stat(".")
	if err != nil || !os.SameFile(li, hi) {
		ph.Close()
		return nil, nil, false
	}
	m, err := readMarker(ph, ProfileMarkerName, rh.own)
	if err != nil || m.Kind != "profile" || m.Hat != hat || m.Class != class {
		ph.Close()
		return nil, nil, false
	}
	return li, ph, true
}

// ownTombstones lists, read-only, this hat's own tombstones of its class in the profiles root
// (a removal or purge killed after the rename leaves one, with the whole profile in it). One that
// cannot be finished (a nested marker, a running browser) is an error naming it, so a
// removal never says there is nothing to remove while this hat's data is still on disk.
func ownTombstones(rh *managedRoot, hat, class, profileDir string, opt RemoveHatOptions) ([]string, error) {
	entries, err := fs.ReadDir(rh.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("the profiles root cannot be read for leftover tombstones: %w", err)
	}
	var out []string
	for _, e := range entries {
		if !isTombName(e.Name()) {
			continue
		}
		_, ph, ours := ownTombstone(rh, hat, class, e.Name())
		if !ours {
			continue
		}
		nested, nerr := nestedMarkerIn(ph)
		busy := opt.inUse(profileDir, ph)
		ph.Close()
		root := filepath.Dir(profileDir)
		if nerr != nil || nested != "" {
			return nil, fmt.Errorf("a leftover tombstone of hat %q, %s, holds its data and another profiles root or profile marker or cannot be scanned; it was not removed. Move the nested directory out of it", hat, filepath.Join(root, e.Name()))
		}
		if busy {
			return nil, fmt.Errorf("a leftover tombstone of hat %q, %s, is held by a running browser; quit the browser first", hat, filepath.Join(root, e.Name()))
		}
		out = append(out, e.Name())
	}
	return out, nil
}

// finishOwnTombstones finishes this hat's leftover tombstones by identity, the way the
// purge finishes a throwaway one (emptyAndRemove on the verified handle, marker last).
func finishOwnTombstones(rh *managedRoot, hat, class, profileDir string, opt RemoveHatOptions) error {
	tombs, err := ownTombstones(rh, hat, class, profileDir, opt)
	if err != nil {
		return err
	}
	for _, t := range tombs {
		where := filepath.Join(filepath.Dir(profileDir), t)
		li, ph, ours := ownTombstone(rh, hat, class, t)
		if !ours {
			return fmt.Errorf("leftover tombstone %s of hat %q changed while it was being finished; not removed", where, hat)
		}
		// The checks and the delete go through this one handle (as the purge's sweep does): no
		// reopening by name between them.
		nested, nerr := nestedMarkerIn(ph)
		busy := opt.inUse(profileDir, ph)
		cur, lerr := rh.Lstat(t)
		switch {
		case nerr != nil || nested != "":
			ph.Close()
			return fmt.Errorf("a leftover tombstone of hat %q, %s, holds another profiles root or profile marker or cannot be scanned; it was not removed", hat, where)
		case busy:
			ph.Close()
			return fmt.Errorf("a leftover tombstone of hat %q, %s, is held by a running browser; quit the browser first", hat, where)
		case lerr != nil || !os.SameFile(li, cur):
			ph.Close()
			return fmt.Errorf("leftover tombstone %s of hat %q changed while it was being finished; not removed", where, hat)
		}
		err := emptyAndRemove(rh.Root, fmt.Sprintf("leftover tombstone of hat %q", hat), t, li, ph)
		ph.Close()
		if err != nil {
			return fmt.Errorf("%w (at %s)", err, where)
		}
	}
	return nil
}
