package browser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences of the by-identity delete of a throwaway profile folder. Each case puts the
// folder, its parent or the folder's contents into the state that causes the refusal, and
// reads the whole sentence. The seams are the ones the product carries for this.

const tombDesc = `profile directory for hat "g"`

func needNotRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not stop root")
	}
}

func TestRemoveOwnedSentences(t *testing.T) {
	// the random source fails: no name for the set-aside folder
	t.Run("no tombstone name", func(t *testing.T) {
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{rand: func([]byte) (int, error) { return 0, errors.New("no randomness") }})
		_, err := f.purge()
		if err == nil || err.Error() != tombDesc+": no tombstone name: no randomness" {
			t.Errorf("got %v", err)
		}
		mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "the folder's data")
	})

	// the profiles root is read-only: the folder cannot be set aside
	t.Run("cannot be set aside", func(t *testing.T) {
		needNotRoot(t)
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{afterCheck: func() { os.Chmod(f.root, 0o500) }})
		t.Cleanup(func() { os.Chmod(f.root, 0o700) })
		_, err := f.purge()
		if err == nil || !strings.HasPrefix(err.Error(), tombDesc+" could not be set aside for deletion; not deleting: ") {
			t.Errorf("got %v", err)
		}
		os.Chmod(f.root, 0o700)
		mustExist(t, filepath.Join(f.g, "Default", "Cookies"), "the folder's data")
	})

	// the set-aside folder is replaced by a file, so it cannot be opened as a folder
	t.Run("cannot be opened", func(t *testing.T) {
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{afterRename: func(tomb string) {
			tp := filepath.Join(f.root, tomb)
			os.Rename(tp, f.aside)
			os.WriteFile(tp, []byte("x"), 0o600)
		}})
		_, err := f.purge()
		if err == nil || !strings.Contains(err.Error(), tombDesc+" changed during the check (could not be opened: ") || !strings.HasSuffix(err.Error(), "); not deleting") {
			t.Errorf("got %v", err)
		}
	})

	// a folder inside the profile cannot be emptied
	t.Run("cannot be emptied", func(t *testing.T) {
		needNotRoot(t)
		f := newTombFixture(t)
		ro := filepath.Join(f.g, "Default", "ro")
		must(t, os.MkdirAll(ro, 0o700))
		must(t, os.WriteFile(filepath.Join(ro, "x"), []byte("x"), 0o600))
		must(t, os.Chmod(ro, 0o500))
		t.Cleanup(func() {
			filepath.Walk(f.root, func(p string, fi os.FileInfo, err error) error { os.Chmod(p, 0o700); return nil })
		})
		_, err := f.purge()
		if err == nil || !strings.Contains(err.Error(), tombDesc+` was set aside as "`+tombstonePrefix) || !strings.Contains(err.Error(), `" but could not be emptied: `) {
			t.Errorf("got %v", err)
		}
	})

	// the set-aside folder is swapped for another and the root cannot be listed to look for it
	t.Run("emptied but moved, root unreadable", func(t *testing.T) {
		needNotRoot(t)
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{beforeFinal: func(tomb string) {
			tp := filepath.Join(f.root, tomb)
			os.Rename(tp, f.aside)
			os.Mkdir(tp, 0o700)
			os.Chmod(f.root, 0o300)
		}})
		t.Cleanup(func() { os.Chmod(f.root, 0o700) })
		_, err := f.purge()
		os.Chmod(f.root, 0o700)
		if err == nil || !strings.Contains(err.Error(), tombDesc+` was emptied but its set-aside folder "`+tombstonePrefix) ||
			!strings.Contains(err.Error(), `" is no longer the folder that was checked, and the root could not be searched for it: `) ||
			!strings.HasSuffix(err.Error(), "; nothing more was removed") {
			t.Errorf("got %v", err)
		}
	})

	// the folder cannot be put back, because the root turned read-only after it was swapped
	t.Run("cannot be put back", func(t *testing.T) {
		needNotRoot(t)
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{afterRename: func(tomb string) {
			tp := filepath.Join(f.root, tomb)
			os.Rename(tp, f.aside)
			os.Rename(f.other, tp)
			os.Chmod(f.root, 0o500)
		}})
		t.Cleanup(func() { os.Chmod(f.root, 0o700) })
		_, err := f.purge()
		os.Chmod(f.root, 0o700)
		if err == nil || !strings.Contains(err.Error(), tombDesc+" changed during the check (is not the folder that was checked); not deleting. It could not be put back (") ||
			!strings.Contains(err.Error(), `) and stays as "`+tombstonePrefix) {
			t.Errorf("got %v", err)
		}
	})

	// the name is taken again after the folder was set aside: the folder stays where it is
	t.Run("name taken again", func(t *testing.T) {
		f := newTombFixture(t)
		setAllSeams(t, r1Seams{
			afterCheck: func() { os.Rename(f.g, f.aside); os.Rename(f.other, f.g) },
			afterRename: func(string) {
				os.Mkdir(f.g, 0o700)
			},
		})
		_, err := f.purge()
		if err == nil || !strings.Contains(err.Error(), tombDesc+" changed during the check (is not the folder that was checked); not deleting. Its name is taken again, so the folder moved aside stays as \""+tombstonePrefix) {
			t.Errorf("got %v", err)
		}
	})

	// control: with nothing wrong the folder is deleted and no sentence is returned
	f := newTombFixture(t)
	if removed, err := f.purge(); err != nil || !removed {
		t.Errorf("control: %v %v", removed, err)
	}
}
