package browser

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ManagedHat names one hat whose profile folder EnsureManaged prepares.
type ManagedHat struct {
	Name  string
	Class string
}

// EnsureResult says what PlanManaged would do or what EnsureManaged did, by absolute
// path. In the result of EnsureManaged, Folders and Markers hold only what this call's
// own creating call made (a Mkdir that did not return "exists", an exclusive create of
// a marker that succeeded); anything that already existed, or appeared while the call
// ran, is in Kept (an existing empty folder is Kept, its marker is in Markers when this
// call wrote it).
type EnsureResult struct {
	Folders []string
	Markers []string
	Kept    []string
}

// ApplyJournal is told what this call made. Record is called once for the root (its
// folder and its marker) and once for each hat (its folder and its marker), right
// after the creating calls returned, with only the paths this call's own creating
// call made. When it returns an error the call stops and the error names what was
// made and is not recorded. Nothing is ever attributed to apply on a later run.
type ApplyJournal interface {
	Record(folders, markers []string) error
}

// applyAfterPlan is a test seam called once EnsureManagedJournaled has finished its
// checks and before it creates anything: the window in which another program (a
// concurrent launch, say) can create what the plan expected to create itself.
var applyAfterPlan = func() {}

// applyBeforeCreate is a test seam called with the path each step is about to create,
// just before the creating call: the instant in which another program can create that
// very path (for a marker: after the folder it goes into was opened and checked).
var applyBeforeCreate = func(string) {}

// applyBeforeRootHandle is a test seam called with the root's path just before
// writeRootMarker opens the root: the instant in which the path can be swapped after
// the checks by path.
var applyBeforeRootHandle = func(string) {}

// applyAfterMkdir is a test seam called with the path of a folder this call's own Mkdir
// just made (the root, a hat folder), before anything opens or checks it: the instant
// in which another program can swap that path.
var applyAfterMkdir = func(string) {}

// applyBeforeMadeLstat is a test seam called with the root's path between this call's
// Mkdir of it and the Lstat that takes the made folder's identity: the instant nothing
// ties to the Mkdir (see EnsureManagedJournaled).
var applyBeforeMadeLstat = func(string) {}

// applyKeptMade is a test seam called with the root's path when this call kept a root
// its own Mkdir made because another command of this installation marked it.
var applyKeptMade = func(string) {}

// applyAfterMarker is a test seam called with the marker's path right after this
// call's exclusive create of it succeeded, before the identity re-check.
var applyAfterMarker = func(string) {}

// planManaged decides, with the checks launch applies and without writing, what
// creating the root and the hats' folders would change. pre[i] is the state of hat i.
// It creates no parent folder: when the root is absent its parent must exist.
func planManaged(root string, hats []ManagedHat, own Owner) (EnsureResult, []string, error) {
	var res EnsureResult
	root = filepath.Clean(root)
	st, err := CheckManagedRoot(root, own)
	if err != nil {
		return res, nil, err
	}
	pre := make([]string, len(hats))
	switch st {
	case RootAbsent:
		parent := filepath.Dir(root)
		if fi, err := os.Stat(parent); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return res, nil, fmt.Errorf("profiles root %q: its parent folder %q does not exist; create it first (apply writes nothing outside the profiles root and the configuration folder)", root, parent)
			}
			return res, nil, err
		} else if !fi.IsDir() {
			return res, nil, fmt.Errorf("profiles root %q: its parent %q is not a folder", root, parent)
		}
		res.Folders = append(res.Folders, root)
		res.Markers = append(res.Markers, filepath.Join(root, RootMarkerName))
		for i := range pre {
			pre[i] = profAbsent
		}
	case RootEmpty:
		res.Kept = append(res.Kept, root)
		res.Markers = append(res.Markers, filepath.Join(root, RootMarkerName))
		for i := range pre {
			pre[i] = profAbsent
		}
	default:
		res.Kept = append(res.Kept, root)
		for i, h := range hats {
			ps, err := ProfileOwnership(root, h.Name, h.Class, own)
			if err != nil {
				return EnsureResult{}, nil, err
			}
			pre[i] = ps
		}
	}
	for i, h := range hats {
		dir := filepath.Join(root, ManagedProfileDirName(h.Name))
		switch pre[i] {
		case profAbsent:
			res.Folders = append(res.Folders, dir)
			res.Markers = append(res.Markers, filepath.Join(dir, ProfileMarkerName))
		case profEmpty:
			res.Kept = append(res.Kept, dir)
			res.Markers = append(res.Markers, filepath.Join(dir, ProfileMarkerName))
		default:
			res.Kept = append(res.Kept, dir)
		}
	}
	return res, pre, nil
}

// PlanManaged reports what EnsureManaged would create for root and hats, writing
// nothing. An error means EnsureManaged would refuse and write nothing. Like
// EnsureManaged it never adopts: Owner.AdoptLegacy is ignored.
func PlanManaged(root string, hats []ManagedHat, own Owner) (EnsureResult, error) {
	own.AdoptLegacy = false
	res, _, err := planManaged(root, hats, own)
	return res, err
}

// EnsureManaged is EnsureManagedJournaled without a journal.
func EnsureManaged(root string, hats []ManagedHat, own Owner) (EnsureResult, error) {
	return EnsureManagedJournaled(root, hats, own, nil)
}

// EnsureManagedJournaled creates the profiles root with its ownership marker and, for
// each hat, <root>/hat-<name> with its marker, using the same checks and guard as
// launch. It refuses (and writes nothing) every root and profile folder launch
// refuses, never adopts a non-empty folder without a marker or a version 1 marker
// (Owner.AdoptLegacy is ignored), creates no parent of the root, and never deletes or
// moves anything. Everything is checked before the first write. The result lists only
// what this call's own creating calls made (see EnsureResult); if a step fails, the
// result lists what was made before the failure.
//
// A folder this call made is opened, and the marker is written through that handle
// after the handle is checked to be the folder at the path and empty; the handle is
// checked again after the marker is written. j.Record is called, once for the folder
// and its marker, only after every one of those checks passed: any error after the
// Mkdir leaves the folder out of the record, and the error says a folder at that path
// was created by this run and is not recorded. The window that remains is the instant
// between the Mkdir and the open: a program that replaced the new folder with an empty
// folder of its own in that instant cannot be told from it.
//
// A root this call made whose marker another command of this installation wrote (a
// launch started at the same moment) is kept and not recorded, and the run goes on. The
// folder is compared with what an Lstat right after the Mkdir saw; nothing ties that
// Lstat to the Mkdir, so a folder carrying this installation's root marker (with or
// without other content) swapped in during the instant between the two is also kept, not
// recorded, and the hat folders are made inside it, as for a marked root that existed
// before the run. A marker of another installation there is refused.
func EnsureManagedJournaled(root string, hats []ManagedHat, own Owner, j ApplyJournal) (EnsureResult, error) {
	own.AdoptLegacy = false
	root = filepath.Clean(root)
	if _, _, err := planManaged(root, hats, own); err != nil {
		return EnsureResult{}, err
	}
	applyAfterPlan()
	var done EnsureResult
	homes := managedHomes()
	// note adds what was made to the result and tells the journal, once.
	note := func(folders, markers []string) error {
		done.Folders = append(done.Folders, folders...)
		done.Markers = append(done.Markers, markers...)
		if j == nil || len(folders)+len(markers) == 0 {
			return nil
		}
		if err := j.Record(folders, markers); err != nil {
			return fmt.Errorf("the install record could not be updated; made and NOT recorded: %s: %w", strings.Join(append(append([]string{}, folders...), markers...), ", "), err)
		}
		return nil
	}

	// The root folder: only this call's own Mkdir counts. The parent must exist.
	rootMade := false
	var madeInfo os.FileInfo // the folder this call's Mkdir made, looked at at once
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		applyBeforeCreate(root)
		if err := os.Mkdir(root, 0o700); err != nil {
			if !errors.Is(err, fs.ErrExist) {
				return done, fmt.Errorf("create profiles root: %w", err)
			}
		} else {
			rootMade = true
			applyBeforeMadeLstat(root)
			madeInfo, _ = os.Lstat(root)
			applyAfterMkdir(root)
		}
	}
	if !rootMade {
		done.Kept = append(done.Kept, root)
	}

	// The root marker, written through a handle on the folder, so that only this
	// call's exclusive create is recorded. Folder and marker are recorded together.
	var folders, markers []string
	if rootMade {
		folders = append(folders, root)
	}
	st, err := checkManagedRoot(root, homes, own)
	if err != nil {
		return done, notRecorded(err, folders, nil)
	}
	if st == RootAbsent {
		return done, notRecorded(errors.New("profiles root vanished while it was being created"), folders, nil)
	}
	// markedByOther handles a root this call's Mkdir made whose marker another command
	// wrote (a launch started at the same moment, say). The root is never recorded: a made
	// folder goes into the record only with this call's own marker. When the folder is still
	// the very folder the Mkdir made, the marker is judged below like any other (it must be
	// this installation's root marker) and the run goes on with the root kept, exactly as if
	// the other command had made it first. A different folder at the path is refused.
	// Until that marker has passed, an error still names the folder as made and not recorded.
	keptMade := false
	markedByOther := func() error {
		if applyMadeMarkedRefuses || madeInfo == nil {
			return errMadeNotOurs
		}
		if fi, err := os.Lstat(root); err != nil || !os.SameFile(fi, madeInfo) {
			return errMadeNotOurs
		}
		keptMade = true
		return nil
	}
	if rootMade && st != RootEmpty {
		if err := markedByOther(); err != nil {
			return done, notRecorded(err, folders, nil)
		}
	}
	if st == RootEmpty {
		made, err := writeRootMarker(root, homes, own)
		if made {
			markers = append(markers, filepath.Join(root, RootMarkerName))
		}
		if err == nil && rootMade && !made {
			err = markedByOther()
		}
		if err != nil {
			return done, notRecorded(err, folders, markers)
		}
	}
	// The root is already made and marked: never create it here.
	rh, err := openManagedRoot(root, homes, false, own)
	if err != nil {
		return done, notRecorded(err, folders, markers)
	}
	defer rh.Close()
	if keptMade {
		// The marker is this installation's and another command wrote it: the root is kept,
		// provided the handle is still on the very folder the Mkdir made.
		if hi, err := rh.Stat("."); err != nil || !os.SameFile(hi, madeInfo) {
			return done, notRecorded(errMadeNotOurs, folders, markers)
		}
		folders = nil
		done.Kept = append(done.Kept, root)
		applyKeptMade(root)
	}
	// Every check on the root has passed: only now is it recorded.
	if err := note(folders, markers); err != nil {
		return done, err
	}

	for _, h := range hats {
		if err := ensureHat(rh, root, h, own, note, &done); err != nil {
			return done, err
		}
	}
	return done, nil
}

// errMoved says the folder this call made is no longer what its path names; nothing
// about that path is recorded.
var errMoved = errors.New("the folder this run made is no longer at its path (another program moved or replaced it); nothing about it was recorded")

// applyMadeMarkedRefuses is a test seam (false in production). Set to true it brings back
// the 0.1 behaviour, where a root this call made and another command of this installation
// marked was a refusal; the apply-beside-launch race test uses it as its control.
var applyMadeMarkedRefuses = false

// errMadeNotOurs says a folder this run's Mkdir made turned out to carry a marker this run did
// not create (or the root was not empty for this run's own exclusive marker create): the
// only way into the record for a made folder is this run's own marker, so it is not recorded.
var errMadeNotOurs = errors.New("the folder at this path already carries a marker this run did not write, so it is not the folder this run made")

// notRecorded returns cause with the paths this call made and did not record: a path
// is recorded only after every check that follows its creation passed, so every error
// after a Mkdir lands here and nothing is recorded. When the folder moved, its marker is
// not at the path any more and is not named.
func notRecorded(cause error, folders, markers []string) error {
	if len(folders)+len(markers) == 0 {
		return cause
	}
	if errors.Is(cause, errMoved) {
		return fmt.Errorf("%w; made and NOT recorded: the folder moved, so any marker this run wrote went with it and is not named (folders this run made: %s)", cause, strings.Join(folders, ", "))
	}
	return fmt.Errorf("%w; a folder at that path was created by this run; made and NOT recorded: %s", cause, strings.Join(append(append([]string{}, folders...), markers...), ", "))
}

// sameFolder requires name (looked at without following a link) to be a real folder
// and the very folder h is open on.
func sameFolder(h *os.Root, name string) error {
	li, err := os.Lstat(name)
	if err != nil {
		return errMoved
	}
	hi, err := h.Stat(".")
	if err != nil {
		return err
	}
	if !li.IsDir() || li.Mode()&fs.ModeSymlink != 0 || !os.SameFile(li, hi) {
		return errMoved
	}
	return nil
}

// writeRootMarker writes the root marker through a handle on the root folder after
// the identity, protection and nesting checks and an emptiness check made through
// that handle. It reports whether this call's exclusive create made the marker.
func writeRootMarker(root string, homes []string, own Owner) (bool, error) {
	applyBeforeRootHandle(root)
	rr, err := resolve(root)
	if err != nil {
		return false, err
	}
	rh, err := os.OpenRoot(rr)
	if err != nil {
		return false, err
	}
	defer rh.Close()
	fi, err := rh.Stat(".")
	if err != nil {
		return false, err
	}
	if p := rootInfoProblem(fi, rr, homes); p != "" {
		return false, fmt.Errorf("profiles root %q %s", root, p)
	}
	if p := protectedProblem(rr, fi, homes); p != "" {
		return false, fmt.Errorf("profiles root %q %s", root, p)
	}
	if p := nestingProblem(rr); p != "" {
		return false, fmt.Errorf("profiles root %q %s", root, p)
	}
	// The folder was empty when checked by path; check again through the handle.
	d, err := rh.Open(".")
	if err != nil {
		return false, err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return false, err
	}
	if len(names) > 0 {
		for _, n := range names {
			if n == RootMarkerName {
				return false, nil // written by someone else meanwhile; openManagedRoot validates it
			}
		}
		return false, fmt.Errorf("profiles root %q is no longer empty and has no ownership marker; nothing more was written", root)
	}
	applyBeforeCreate(filepath.Join(root, RootMarkerName))
	if err := sameFolder(rh, root); err != nil {
		return false, err
	}
	if err := writeMarker(rh, RootMarkerName, marker{Kind: "root"}, own); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("write root marker: %w", err)
	}
	applyAfterMarker(filepath.Join(root, RootMarkerName))
	if err := sameFolder(rh, root); err != nil {
		return true, err
	}
	return true, nil
}

// ensureHat prepares <root>/hat-<name>: the folder only through this call's own
// Mkdir, the marker only through this call's own exclusive create, written through a
// handle on the folder. Folder and marker are recorded together, once.
func ensureHat(rh *managedRoot, root string, h ManagedHat, own Owner, note func(f, m []string) error, done *EnsureResult) error {
	dir := ManagedProfileDirName(h.Name)
	dpath := filepath.Join(root, dir)
	madeDir := false
	defer func() {
		if !madeDir {
			done.Kept = append(done.Kept, dpath)
		}
	}()
	for attempt := 0; ; attempt++ {
		if attempt > 2 {
			return fmt.Errorf("profile folder for hat %q kept changing while it was being prepared", h.Name)
		}
		st, err := profileState(rh, h.Name, h.Class)
		if err != nil {
			return err
		}
		switch st {
		case profAbsent:
			applyBeforeCreate(dpath)
			if err := rh.Mkdir(dir, 0o700); err != nil {
				if errors.Is(err, fs.ErrExist) {
					continue // appeared meanwhile: judge it again
				}
				return fmt.Errorf("create profile dir for hat %q: %w", h.Name, err)
			}
			madeDir = true
			applyAfterMkdir(dpath)
		case profEmpty:
		case profOwned:
			return adoptMarker(rh.Root, dir+"/"+ProfileMarkerName, marker{Kind: "profile", Hat: h.Name, Class: h.Class}, rh.own)
		default:
			return fmt.Errorf("profile folder for hat %q is in state %q", h.Name, st)
		}
		markerMade, err := writeHatMarker(rh, dir, dpath, h, madeDir)
		var folders, markers []string
		if madeDir {
			folders = append(folders, dpath)
		}
		if markerMade {
			markers = append(markers, filepath.Join(dpath, ProfileMarkerName))
		}
		if err == nil && madeDir && !markerMade {
			err = errMadeNotOurs
		}
		if err != nil {
			return notRecorded(err, folders, markers)
		}
		return note(folders, markers)
	}
}

// writeHatMarker opens the hat's folder as its own handle, requires the handle to be
// the folder at the name and (unless it already carries this installation's marker)
// empty, and writes the marker through it. It reports whether this call made it.
func writeHatMarker(rh *managedRoot, dir, dpath string, h ManagedHat, madeDir bool) (bool, error) {
	ph, err := rh.OpenRoot(dir)
	if err != nil {
		return false, fmt.Errorf("open profile folder for hat %q: %w", h.Name, err)
	}
	defer ph.Close()
	if st, err := profileStateIn(ph, rh.own, h.Name, h.Class); err != nil {
		return false, err
	} else if st != profEmpty {
		return false, nil // someone wrote this installation's marker: not ours
	}
	applyBeforeCreate(filepath.Join(dpath, ProfileMarkerName))
	if err := sameProfileFolder(rh, ph, dir); err != nil {
		return false, errMoved
	}
	if err := writeMarker(ph, ProfileMarkerName, marker{Kind: "profile", Hat: h.Name, Class: h.Class}, rh.own); err != nil {
		if errors.Is(err, fs.ErrExist) {
			// Someone else wrote a marker; it must be this installation's.
			if st, err := profileStateIn(ph, rh.own, h.Name, h.Class); err != nil || st != profOwned {
				if err == nil {
					err = fmt.Errorf("profile folder for hat %q is in state %q", h.Name, st)
				}
				return false, err
			}
			return false, nil
		}
		return false, fmt.Errorf("write profile marker for hat %q: %w", h.Name, err)
	}
	applyAfterMarker(filepath.Join(dpath, ProfileMarkerName))
	if err := sameProfileFolder(rh, ph, dir); err != nil {
		return true, errMoved
	}
	return true, nil
}
