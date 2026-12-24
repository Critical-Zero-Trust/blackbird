// Package hatsedit changes the hats configuration file in place and safely: it adds a
// hat, changes a hat's label or colour, sets the default hat and sets the start page,
// and keeps every other byte of the file (comments, layout, line endings). A change that
// cannot be made that way is refused, with the line numbers, and the file is untouched.
//
// Every change takes an exclusive lock on the configuration's folder, checks the
// revision the caller last saw, edits only the lines concerned, parses and validates the
// result and compares it field by field with the intended configuration, keeps the old
// bytes as <file>.previous, and replaces the file by renaming a synced temporary file.
package hatsedit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// Snapshot is a configuration as read, with the revision to hand back to the next change
// so that a change made from stale information is refused.
type Snapshot struct {
	File     *hatsconfig.File
	Revision string
	// Notice is a plain sentence for the user, or empty: a file an earlier, interrupted
	// edit left beside the configuration (nothing is ever deleted because of its name),
	// or a copy this edit had to keep under a name of its own.
	Notice string
}

// NewHat is a hat to add. DisplayName and ThemeColor may be empty (left out of the file).
type NewHat struct{ Name, Class, DisplayName, ThemeColor string }

// HatChange says what to change in a hat; a nil field is left alone. The class and the
// name of a hat cannot be changed.
type HatChange struct{ DisplayName, ThemeColor *string }

// Editor edits the configuration at Path. Home is the user's home directory (for the
// validation of profiles_root).
type Editor struct {
	Path, Home string
	// LockUntil, when not zero, is the latest moment an edit waits for the folder's
	// lock; zero means the usual wait (lockWait). A caller that has a deadline of its
	// own (the hats page) sets it so that one deadline covers every wait of a request.
	LockUntil time.Time
}

// PreviousSuffix is appended to the configuration's name for the copy kept before a change.
const PreviousSuffix = ".previous"

// Revision returns the revision of configuration bytes: their SHA-256, in hexadecimal.
func Revision(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// Read loads the configuration at path the way the loader does (it follows a symbolic
// link to the file, refuses anything but a regular file, and is strict about keys).
func Read(path string) (Snapshot, error) {
	target, err := resolve(path)
	if err != nil {
		return Snapshot{}, err
	}
	data, _, err := readConfig(target)
	if err != nil {
		return Snapshot{}, err
	}
	f, err := hatsconfig.Parse(data)
	if err != nil {
		return Snapshot{}, &Error{Kind: ErrNotLoadable, Msg: err.Error()}
	}
	return Snapshot{File: f, Revision: Revision(data)}, nil
}

// Add adds a hat at the end of the list. rev is the revision the caller last saw; an
// empty rev skips the check.
func (e *Editor) Add(rev string, h NewHat) (Snapshot, error) {
	if err := checkText("name", h.Name, 0); err != nil {
		return Snapshot{}, err
	}
	if err := checkText("display_name", h.DisplayName, MaxLabelRunes); err != nil {
		return Snapshot{}, err
	}
	if err := checkText("theme_color", h.ThemeColor, maxColorRunes); err != nil {
		return Snapshot{}, err
	}
	nh := hatsconfig.Hat{Name: h.Name, Class: h.Class, DisplayName: h.DisplayName, ThemeColor: h.ThemeColor}
	expect := func(f *hatsconfig.File) error {
		if findHat(f, h.Name) >= 0 {
			return errf(ErrExists, "a hat named %q is already in the configuration", h.Name)
		}
		if h.Class != hatsconfig.ClassDurable && h.Class != hatsconfig.ClassThrowaway {
			return errf(ErrInvalid, "class must be exactly %q or %q", hatsconfig.ClassDurable, hatsconfig.ClassThrowaway)
		}
		f.Hats = append(f.Hats, nh)
		return e.checkProfile(f, h)
	}
	return e.run(rev, focusLastHat, expect, stepAddHat(nh))
}

// Edit changes the label and/or colour of the hat called name.
func (e *Editor) Edit(rev, name string, c HatChange) (Snapshot, error) {
	if c.DisplayName != nil {
		if err := checkText("display_name", *c.DisplayName, MaxLabelRunes); err != nil {
			return Snapshot{}, err
		}
	}
	if c.ThemeColor != nil {
		if err := checkText("theme_color", *c.ThemeColor, maxColorRunes); err != nil {
			return Snapshot{}, err
		}
	}
	expect := func(f *hatsconfig.File) error {
		i := findHat(f, name)
		if i < 0 {
			return errf(ErrUnknownHat, "no hat named %q", name)
		}
		if c.DisplayName != nil {
			f.Hats[i].DisplayName = *c.DisplayName
		}
		if c.ThemeColor != nil {
			f.Hats[i].ThemeColor = *c.ThemeColor
		}
		return nil
	}
	var steps []step
	if c.DisplayName != nil {
		steps = append(steps, stepSetHatField(name, "display_name", *c.DisplayName, false))
	}
	if c.ThemeColor != nil {
		steps = append(steps, stepSetHatField(name, "theme_color", *c.ThemeColor, true))
	}
	return e.run(rev, focusHat(name), expect, steps...)
}

// SetDefault makes the hat called name the default hat.
func (e *Editor) SetDefault(rev, name string) (Snapshot, error) {
	if err := checkText("name", name, 0); err != nil {
		return Snapshot{}, err
	}
	expect := func(f *hatsconfig.File) error {
		if findHat(f, name) < 0 {
			return errf(ErrUnknownHat, "no hat named %q", name)
		}
		f.DefaultHat = name
		return nil
	}
	return e.run(rev, focusKey("default_hat"), expect, stepSetTop("default_hat", name, "default_hat"))
}

// SetStartPage sets start_page to "browser" or "hats".
func (e *Editor) SetStartPage(rev, value string) (Snapshot, error) {
	expect := func(f *hatsconfig.File) error {
		if value != hatsconfig.StartPageBrowser && value != hatsconfig.StartPageHats {
			return errf(ErrInvalid, "start_page must be %q or %q", hatsconfig.StartPageBrowser, hatsconfig.StartPageHats)
		}
		f.StartPage = value
		return nil
	}
	return e.run(rev, focusKey("default_hat"), expect, stepSetTop("start_page", value, "default_hat"))
}

// checkProfile refuses a new hat whose profile folder is already in the profiles root
// and cannot be used by a hat of this class (another class's marker, another hat's or
// installation's marker, content without a marker). It is read-only, and it does
// nothing when the profiles root is absent, empty or not marked yet.
func (e *Editor) checkProfile(f *hatsconfig.File, h NewHat) error {
	root := f.RootDir(e.Home)
	own := f.Owner(false)
	st, err := browser.CheckManagedRoot(root, own)
	if err != nil || st != browser.RootMarked {
		return nil
	}
	if _, err := browser.ProfileOwnership(root, h.Name, h.Class, own); err != nil {
		return &Error{Kind: ErrConflict, Msg: err.Error()}
	}
	return nil
}

// focusFn names the line to blame when an edit cannot be made safely at its place.
type focusFn func(root *yaml.Node) int

func focusKey(key string) focusFn {
	return func(root *yaml.Node) int {
		if k, _ := mapGet(root, key); k != nil {
			return k.Line
		}
		return 1
	}
}

func focusHat(name string) focusFn {
	return func(root *yaml.Node) int {
		if _, hv := mapGet(root, "hats"); hv != nil {
			for _, h := range hv.Content {
				if _, nv := mapGet(h, "name"); nv != nil && nv.Value == name {
					return h.Line
				}
			}
		}
		return focusKey("hats")(root)
	}
}

func focusLastHat(root *yaml.Node) int {
	if _, hv := mapGet(root, "hats"); hv != nil && len(hv.Content) > 0 {
		return hv.Content[len(hv.Content)-1].Line
	}
	return focusKey("hats")(root)
}

// Test seams (nil in production).
var (
	hookAfterLock     func()
	hookBeforeReplace func()
	hookAfterSwap     func(displaced string)
)

func (e *Editor) lockDeadline() time.Time {
	if !e.LockUntil.IsZero() {
		return e.LockUntil
	}
	return time.Now().Add(lockWait)
}

func (e *Editor) run(rev string, focus focusFn, expect func(*hatsconfig.File) error, steps ...step) (Snapshot, error) {
	var target string
	var unlock func()
	// The link is resolved again once the lock is held: if it was re-pointed during
	// the wait, the lock of the abandoned file's folder is let go and the new one taken.
	for attempt := 0; ; attempt++ {
		t, err := resolve(e.Path)
		if err != nil {
			return Snapshot{}, err
		}
		u, err := lockDirUntil(filepath.Dir(t), e.lockDeadline())
		if err != nil {
			return Snapshot{}, err
		}
		if hookAfterLock != nil {
			hookAfterLock()
		}
		t2, err := resolve(e.Path)
		if err == nil && t2 == t {
			target, unlock = t, u
			break
		}
		u()
		if err != nil {
			return Snapshot{}, err
		}
		if attempt >= 3 {
			return Snapshot{}, errf(ErrLocked, "the configuration path keeps changing; try again")
		}
	}
	defer unlock()
	notice := leftovers(target)
	data, fi, err := readConfig(target)
	if err != nil {
		return Snapshot{}, err
	}
	if rev != "" && rev != Revision(data) {
		return Snapshot{}, errf(ErrStale, "re-read the configuration and try again")
	}
	if fi.Mode().Perm()&0o200 == 0 {
		return Snapshot{}, errf(ErrUnsafe, "the configuration file is read-only (mode %v); make it writable first, or edit it yourself", fi.Mode().Perm())
	}
	if n := linkCount(fi); n > 1 {
		return Snapshot{}, errf(ErrUnsafe, "the configuration file has %d names (hard links); replacing it would leave the others with the old content, so it is not edited; remove the extra links first", n)
	}
	if ownerIsForeign(fi) {
		return Snapshot{}, errf(ErrUnsafe, "the configuration file belongs to another account; replacing it would change its owner, so it is not edited")
	}
	if fl := lockedFlags(fi); fl != 0 {
		return Snapshot{}, errf(ErrUnsafe, "the configuration file is locked (file flags %#x, for example chflags uchg); unlock it first, or edit it yourself", fl)
	}
	acl, deny, _ := fileACL(target)
	if deny {
		return Snapshot{}, errf(ErrUnsafe, "the configuration file has an access list with a deny entry, which can make it impossible to replace; it is not edited")
	}
	unsafeHere := func(err error) error {
		if !errors.Is(err, ErrMismatch) {
			return err
		}
		line := 1
		if d, _, perr := parseDoc(stripBOM(data)); perr == nil && focus != nil {
			line = focus(d.root)
		}
		return &Error{Kind: ErrUnsafe, Msg: "the change cannot be made safely at this place (" + err.Error() + ")", Lines: []int{line}}
	}
	out, want, err := transform(data, e.Home, expect, steps...)
	if err != nil {
		return Snapshot{}, unsafeHere(err)
	}
	if string(out) != string(data) {
		verify := func(path string) error {
			got, err := hatsconfig.Load(path)
			if err != nil {
				return &Error{Kind: ErrMismatch, Msg: err.Error()}
			}
			if !reflect.DeepEqual(got, want) {
				return errf(ErrMismatch, "the loader reads the new file differently from the intended configuration")
			}
			return nil
		}
		n, err := writeAtomic(target, data, out, fi, acl, verify)
		if err != nil {
			return Snapshot{}, unsafeHere(err)
		}
		if n != "" {
			notice = strings.TrimSpace(notice + " " + n)
		}
	}
	f, err := hatsconfig.Parse(out)
	if err != nil {
		return Snapshot{}, &Error{Kind: ErrMismatch, Msg: err.Error()}
	}
	return Snapshot{File: f, Revision: Revision(out), Notice: notice}, nil
}

// resolve follows symbolic links to the file, as the loader does, so the write lands on
// the target and the link survives.
func resolve(path string) (string, error) {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

// readConfig reads the file the way hatsconfig.Load does: a regular file of at most
// MaxConfigBytes, opened without blocking.
func readConfig(path string) ([]byte, os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errf(ErrNotLoadable, "%s is not a regular file", path)
	}
	if fi.Size() > hatsconfig.MaxConfigBytes {
		return nil, nil, errf(ErrNotLoadable, "%s is larger than %d bytes", path, hatsconfig.MaxConfigBytes)
	}
	fh, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, nil, errf(ErrNotLoadable, "%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(fh, hatsconfig.MaxConfigBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > hatsconfig.MaxConfigBytes {
		return nil, nil, errf(ErrNotLoadable, "%s is larger than %d bytes", path, hatsconfig.MaxConfigBytes)
	}
	return data, st, nil
}

// Leftovers returns the paths of files beside the configuration at path whose names are
// the ones an interrupted edit, or an edit that had to keep a version aside, gives. It
// only looks: nothing is removed. A file of the user's own may carry such a name too, so
// the list says "may be", never "is". At most the first 20 are returned.
func Leftovers(path string) []string {
	target, err := resolve(path)
	if err != nil {
		target = path
	}
	return leftoverPaths(target, 20)
}

func leftoverPaths(target string, max int) []string {
	dir, base := filepath.Split(target)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []string
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(n, base+".tmp-") || strings.HasPrefix(n, base+PreviousSuffix+".tmp-") || strings.HasPrefix(n, base+".other-save-") || strings.HasPrefix(n, base+".displaced-") {
			found = append(found, filepath.Join(dir, n))
			if len(found) >= max {
				break
			}
		}
	}
	return found
}

// leftovers reports, in one sentence, files beside the configuration that may have been
// left by an earlier edit (a temporary file of an interrupted edit, a version kept under
// a name of its own). It only looks: nothing is ever removed because of its name, and a
// file of the user's own with such a name is not called an interrupted edit.
func leftovers(target string) string {
	found := leftoverPaths(target, 6)
	if len(found) == 0 {
		return ""
	}
	if len(found) > 5 {
		found = append(found[:5], "...")
	}
	return "Files beside the configuration may be left by an interrupted edit, and one of them can hold another program's save of it: compare each with the configuration before you delete it. They were not touched: " + strings.Join(found, ", ") + "."
}

// Seams for the fault tests; production values.
var (
	renameFile = os.Rename
	writeAll   = func(f *os.File, b []byte) error { _, err := f.Write(b); return err }
	// syncFile makes the bytes durable (on macOS Go asks for a full flush, which is slow).
	syncFile       = func(f *os.File) error { return f.Sync() }
	swapFiles      = swapPaths
	cloneFiles     = cloneFile
	ownerIsForeign = foreignOwner
)

// writeAtomic replaces target (whose bytes, read under the lock, are old, and whose
// stat was oi) with new, keeping the old bytes as target+".previous" (0600, no access
// list). It returns a notice if it had to keep something under a name of its own.
//
// The new bytes go to a synced temporary file beside the target that is a clone of the
// target (so mode, group, ACL and extended attributes stay); a private copy of the old
// bytes is staged too. verify loads the new file through the real loader. Just before
// the replace the live file is looked at again (it must still be a regular file, not a
// link, with the bytes that were read); if another program saved meanwhile, nothing is
// written (ErrStale). The replace is an atomic swap where the file system has one: the
// displaced file is then read and compared with old, and if it differs the swap is
// undone (or, if that is impossible, the displaced bytes are kept in a named file and
// the error says where). Only files this call created are ever removed, and only while
// the name still holds the same device and inode.
//
// Limit, by nature of replacing a file: a program that had the old file open before the
// replace and writes through that open handle afterwards writes into the old file, which
// by then is unlinked (its bytes are in .previous), so that write is lost. No editor of
// this kind can prevent it; editors that save by writing a new file and renaming do not do it.
func writeAtomic(target string, old, new []byte, oi os.FileInfo, acl bool, verify func(string) error) (string, error) {
	dir := filepath.Dir(target)
	tmp, err := stageNew(target, new, oi, acl)
	if err != nil {
		return "", err
	}
	if err := verify(tmp.name); err != nil {
		tmp.discard()
		return "", err
	}
	prev, err := stagePlain(dir, filepath.Base(target)+PreviousSuffix+".tmp-*", old, 0o600)
	if err != nil {
		tmp.discard()
		return "", err
	}
	if hookBeforeReplace != nil {
		hookBeforeReplace()
	}
	stale := func() error {
		tmp.discard()
		prev.discard()
		return errf(ErrStale, "another program saved the configuration while this change was being prepared; nothing was written, re-read it and try again")
	}
	if li, err := os.Lstat(target); err != nil || !li.Mode().IsRegular() {
		return "", stale()
	}
	if cur, _, err := readConfig(target); err != nil || string(cur) != string(old) {
		return "", stale()
	}
	err = swapFiles(tmp.name, target)
	switch {
	case err == nil:
	case errors.Is(err, errSwapUnsupported):
		return "", replacePlain(target, tmp, prev)
	default:
		tmp.discard()
		prev.discard()
		return "", fmt.Errorf("replace the configuration: %w", err)
	}
	// tmp.name now holds what was live.
	if hookAfterSwap != nil {
		hookAfterSwap(tmp.name)
	}
	li, lerr := os.Lstat(tmp.name)
	disp, rerr := readLimited(tmp.name, len(old))
	if lerr != nil || !li.Mode().IsRegular() || rerr != nil || string(disp) != string(old) {
		prev.discard()
		return "", undoSwap(target, tmp, new)
	}
	notice := ""
	if err := renameFile(prev.name, target+PreviousSuffix); err != nil {
		// The old bytes must not vanish: the displaced file stays, under a name.
		prev.discard()
		named := namedCopy(target, tmp.name, ".displaced-")
		notice = fmt.Sprintf("the previous version could not be kept as %s%s (%v); it is in %s", filepath.Base(target), PreviousSuffix, err, named)
	} else if li, err := os.Lstat(tmp.name); err == nil && os.SameFile(li, oi) {
		os.Remove(tmp.name) // the original file itself, its bytes now in .previous
	} else {
		named := namedCopy(target, tmp.name, ".displaced-")
		notice = "the file that was replaced is not the one that was read; it is in " + named
	}
	syncDir(dir)
	return notice, nil
}

func readLimited(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(n)+1))
}

// undoSwap puts back what the swap displaced because it was not the bytes this edit was
// based on (another program saved at the last instant).
func undoSwap(target string, tmp staged, new []byte) error {
	if err := swapFiles(tmp.name, target); err != nil {
		named := namedCopy(target, tmp.name, ".other-save-")
		return errf(ErrStale, "another program saved the configuration at the last instant and this change could not be undone cleanly: its version is in %s; the configuration file now holds this change, or is missing, so check it", named)
	}
	// tmp.name has this edit's file again; if it is not exactly that, someone wrote to
	// it in the meantime: keep it rather than delete it.
	if got, err := readLimited(tmp.name, len(new)); err != nil || string(got) != string(new) {
		named := namedCopy(target, tmp.name, ".other-save-")
		return errf(ErrStale, "another program saved the configuration at the last instant; its version was restored, and a version saved during the undo is in %s", named)
	}
	tmp.discard()
	return errf(ErrStale, "another program saved the configuration at the last instant; its version was restored and nothing of this change was kept; re-read it and try again")
}

// namedCopy renames path to a name beside target that says what it is, and returns the
// name (or path itself if the rename fails: the file is then still where it was).
func namedCopy(target, path, kind string) string {
	name := fmt.Sprintf("%s%s%s", target, kind, randomHex())
	if err := os.Rename(path, name); err != nil {
		return path
	}
	return name
}

// replacePlain is the replace for a file system with no atomic swap: the previous copy
// is placed first (a failure there stops the edit before anything is replaced), the
// check was just done, then a plain rename.
func replacePlain(target string, tmp, prev staged) error {
	if err := renameFile(prev.name, target+PreviousSuffix); err != nil {
		prev.discard()
		tmp.discard()
		return fmt.Errorf("keep the previous version: %w", err)
	}
	if err := renameFile(tmp.name, target); err != nil {
		tmp.discard()
		return fmt.Errorf("replace the configuration: %w", err)
	}
	syncDir(filepath.Dir(target))
	return nil
}

type staged struct {
	name string
	fi   os.FileInfo
}

// discard removes the temporary file, but only if the name still holds the file this
// call created.
func (s staged) discard() {
	if li, err := os.Lstat(s.name); err == nil && os.SameFile(li, s.fi) {
		os.Remove(s.name)
	}
}

func randomHex() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprint(os.Getpid())
	}
	return hex.EncodeToString(b[:])
}

// stageNew writes the new bytes to a temporary file beside target that carries target's
// mode, owner, group, ACL and extended attributes: a clone of target where the system
// has one. Without cloning it is a new file given the mode and group, and the file is
// refused if it has an access list or the group cannot be kept.
func stageNew(target string, data []byte, oi os.FileInfo, acl bool) (staged, error) {
	dir := filepath.Dir(target)
	name := filepath.Join(dir, filepath.Base(target)+".tmp-"+randomHex())
	err := cloneFiles(target, name)
	if err == nil {
		li, err := os.Lstat(name)
		if err != nil {
			return staged{}, err
		}
		s := staged{name: name, fi: li}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0)
		if err != nil {
			s.discard()
			return staged{}, err
		}
		bad := func(e error) (staged, error) {
			f.Close()
			s.discard()
			return staged{}, e
		}
		if !copyGroup(f, oi) {
			return bad(errf(ErrUnsafe, "the file's group cannot be kept on the new file, so the file is not replaced; edit it by hand"))
		}
		if err := writeAll(f, data); err != nil {
			return bad(err)
		}
		if err := syncFile(f); err != nil {
			return bad(err)
		}
		if err := f.Close(); err != nil {
			s.discard()
			return staged{}, err
		}
		return s, nil
	}
	if !errors.Is(err, errCloneUnavailable) {
		return staged{}, err
	}
	if acl {
		return staged{}, errf(ErrUnsafe, "the configuration file has an access list and this file system cannot copy it, so the file is not replaced; edit it by hand")
	}
	return stagePlain(dir, filepath.Base(target)+".tmp-*", data, oi.Mode().Perm(), func(f *os.File) error {
		if !copyGroup(f, oi) {
			return errf(ErrUnsafe, "the file's group cannot be kept on the new file, so the file is not replaced; edit it by hand")
		}
		return nil
	})
}

// stagePlain creates a temporary file with the given mode, writes and syncs data.
func stagePlain(dir, pattern string, data []byte, mode os.FileMode, pre ...func(*os.File) error) (staged, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return staged{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return staged{}, err
	}
	s := staged{name: f.Name(), fi: fi}
	fail := func(e error) (staged, error) {
		f.Close()
		s.discard()
		return staged{}, e
	}
	for _, p := range pre {
		if err := p(f); err != nil {
			return fail(err)
		}
	}
	if err := writeAll(f, data); err != nil {
		return fail(err)
	}
	if err := syncFile(f); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		s.discard()
		return staged{}, err
	}
	return s, nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		syncFile(d)
		d.Close()
	}
}
