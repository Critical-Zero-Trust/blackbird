package browser

// Deleting by identity: remove a file by the identity that was checked, not by the name it had
// when it was checked. Standard library only; every step goes through an open
// *os.Root, which refuses a path that leaves the directory it was opened on.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// fileTombPrefix starts the name a file is moved to before it is removed. The rest is 128
// random bits.
const fileTombPrefix = ".del-"

// Seams (nil in production), called with the tombstone name: FileRemoveAfterRename runs after the
// entry was moved and before it is compared; FileRemoveBeforeRemove runs after the comparison and
// before the removal.
var (
	FileRemoveAfterRename  func(tomb string)
	FileRemoveBeforeRemove func(tomb string)
)

// RemoveFileIfSame removes the non-directory entry name of dir, but only if it is the
// file described by want (os.SameFile). The entry is first moved, through dir, to a
// unique tombstone name by a rename that never replaces (renameNoReplace); the tombstone
// is then compared with want and only if it is the same file is it removed. If it is
// anything else it is put back by the same non-replacing rename: if the name was taken
// in the meantime the put-back fails and the item stays at the tombstone name, named in
// the error. Nothing at the original name is ever replaced or removed. Where the
// platform or the volume has no non-replacing rename (no darwin or linux amd64/arm64,
// or a volume that answers ENOTSUP, EINVAL or ENOSYS to it) the call fails before
// anything is moved: removal of markers, the install record and file leaves FAILS CLOSED
// there, it never falls back to a plain rename. A directory is
// never removed by this function.
//
// Residual window, stated: the tombstone sits in the same folder as the entry, so any
// process of the same user can list the folder and learn its name (the randomness
// prevents collisions, not this attacker). Between the comparison of the tombstone and
// its removal such a process can replace the tombstone with an empty directory or a
// file (with content), and that is removed. Nothing at the original name is ever
// removed or replaced.
func RemoveFileIfSame(dir *os.Root, name string, want fs.FileInfo) error {
	cur, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if cur.IsDir() || !os.SameFile(want, cur) {
		return fmt.Errorf("%s is no longer the file that was checked; not removed", name)
	}
	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tomb := fileTombPrefix + hex.EncodeToString(rnd[:])
	if err := renameNoReplace(dir, name, tomb); err != nil {
		return fmt.Errorf("%s could not be set aside; not removed: %w", name, err)
	}
	if FileRemoveAfterRename != nil {
		FileRemoveAfterRename(tomb)
	}
	got, err := dir.Lstat(tomb)
	if err != nil || got.IsDir() || !os.SameFile(want, got) {
		return putBack(dir, name, tomb)
	}
	if FileRemoveBeforeRemove != nil {
		FileRemoveBeforeRemove(tomb)
	}
	if err := dir.Remove(tomb); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// putBack returns what was moved aside to name WITHOUT replacing anything: a name that
// is taken (a file created there since) is left alone and the moved item stays at the
// tombstone name.
func putBack(dir *os.Root, name, tomb string) error {
	if err := renameNoReplace(dir, tomb, name); err != nil {
		return fmt.Errorf("%s changed while it was being removed; not removed. It could not be put back without replacing something (%v) and stays as %q", name, err, tomb)
	}
	return fmt.Errorf("%s changed while it was being removed; not removed", name)
}
