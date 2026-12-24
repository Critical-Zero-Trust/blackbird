package browser

// Deleting by identity: the legacy (no managed root) purge deletes the folder it checked.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// removeLegacyProfile removes the profile folder dir of a configuration that has no
// managed root, replacing os.RemoveAll(dir) after a path check. The order is: open the
// parent folder, Lstat the leaf (before), run guard (the path-based safety check of the
// caller), Lstat again and require the same file; then removeCheckedDir moves the folder
// to a tombstone, confirms it is the folder of before and that it holds no ownership
// marker at its top or below, and deletes it through the open handle. A folder swapped
// in after the Lstat is never deleted: the call refuses. A link or file at the name is
// removed itself (as os.RemoveAll does), never its target, and only if it is still the
// entry that was checked. A missing folder is not an error.
//
// Residual (stated limit): the path guard (safeToPurgeFolder) judges a path. After it
// the call requires that the path still resolves to the opened parent and to the same
// entry (path Stat against the handle's, path Lstat against before). That proves where
// the path points AFTER the guard, not where it pointed WHILE the guard resolved it:
//   - a single flip of the parent, an ancestor or the leaf is refused;
//   - an A-B-A flip (a process moves the path to a clean target, the guard approves
//     it, the path is moved back before the comparisons) is NOT detected, and the folder
//     the handle holds is deleted if it passes the handle checks (no ownership marker at
//     its top or below). The guard's rules "under the legacy folder" and "no marker
//     above" are not re-judged on the handle. A guard followed by RemoveAll(path) has
//     the same window.
//
// What is closed: the delete never goes to a folder other than the one the handle
// holds, which is the folder compared at the tombstone. See removeCheckedDir and
// emptyAndRemove for the window that remains at the tombstone name.
func removeLegacyProfile(dir string, guard func() error, held ...func(string) (bool, string)) error {
	// Split the text as written, never with filepath.Dir/Base/Clean: those fold "x/.."
	// lexically, which names a different folder than the operating system does when x
	// is a link. The parent is opened as the system resolves it, as os.RemoveAll did.
	trimmed := strings.TrimRight(dir, string(filepath.Separator))
	i := strings.LastIndexByte(trimmed, filepath.Separator)
	if trimmed == "" || i < 0 {
		return fmt.Errorf("profile folder %q is not an absolute path; not deleting", dir)
	}
	parentPath, leaf := trimmed[:i], trimmed[i+1:]
	if parentPath == "" {
		parentPath = string(filepath.Separator)
	}
	if leaf == "" || leaf == "." || leaf == ".." {
		return fmt.Errorf("profile folder %q does not end in a folder name; not deleting", dir)
	}
	parent, err := os.OpenRoot(parentPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer parent.Close()
	before, err := parent.Lstat(leaf)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if guard != nil {
		if err := guard(); err != nil {
			return err
		}
	}
	// Tie what the guard approved (by path) to what the handle holds: the path must
	// still resolve to the opened parent and to the same entry. An ancestor flipped
	// between the open and the guard makes the guard judge another folder than the
	// handle deletes; that is refused here.
	if ps, perr := os.Stat(parentPath); perr != nil {
		return fmt.Errorf("profile folder %q: its parent changed during the check; not deleting", dir)
	} else if hs, herr := parent.Stat("."); herr != nil || !os.SameFile(ps, hs) {
		return fmt.Errorf("profile folder %q: its parent changed during the check; not deleting", dir)
	}
	if pl, perr := os.Lstat(trimmed); perr != nil || !os.SameFile(before, pl) {
		return fmt.Errorf("profile folder %q changed during the check; not deleting", dir)
	}
	after, err := parent.Lstat(leaf)
	if err != nil || !os.SameFile(before, after) {
		return fmt.Errorf("profile folder %q changed during the check; not deleting", dir)
	}
	if !before.IsDir() {
		return RemoveFileIfSame(parent, leaf, before)
	}
	desc := fmt.Sprintf("profile folder %q", dir)
	return removeCheckedDir(parent, desc, leaf, before, func(ph *os.Root) error {
		for _, n := range []string{RootMarkerName, ProfileMarkerName} {
			if _, err := ph.Lstat(n); err == nil {
				return fmt.Errorf("it holds an ownership marker (%s)", n)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if nested, err := nestedMarkerIn(ph); err != nil || nested != "" {
			return errors.New("could not be scanned clean of ownership markers")
		}
		return heldAfterRename(dir, ph, firstHeld(held))
	})
}
