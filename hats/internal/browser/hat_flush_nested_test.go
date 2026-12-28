package browser

// The per-hat guard: nested roots under a selective target, the lock
// judged through the pinned folder, a process followed by a URL, and the old
// FlushProfileIn entry point unchanged on a process table error. Temp directories
// only; the process table is replaced.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A marked root below a selective flush's target is refused for every scope; the
// nested installation's marker and data survive.
func TestFlushHat_SelectiveRefusesNestedMarker(t *testing.T) {
	noProcesses(t)
	targets := map[FlushScope]string{
		FlushCache: "Cache", FlushCookies: "Cookies", FlushLogins: "Login Data", FlushHistory: "History",
	}
	for scope, target := range targets {
		f, h := markedHat(t, "durable")
		tp := filepath.Join(h.ProfileDir, "Default", target)
		if err := os.RemoveAll(tp); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(tp, "inner")
		markRoot(t, nested)
		plantFile(t, filepath.Join(nested, "hat-x", "data"))
		before := treeHash(t, f.base)
		if err := FlushHat(f.cfg, h, scope); err == nil || treeHash(t, f.base) != before {
			t.Errorf("%s: flushed below a nested marked root (err %v)", scope, err)
		}
	}
}

// The owned folder (with its SingletonLock) is swapped for a lock-free one during the
// checks and restored after: the lock must be read from the held folder.
func TestFlushHat_LockReadThroughPinnedFolder(t *testing.T) {
	noProcesses(t)
	t.Cleanup(func() { flushAfterOpen = func() {}; flushAfterChecks = func() {} })
	for _, scope := range allFlushScopes {
		f, h := markedHat(t, "durable")
		if err := os.Symlink("host-1234", filepath.Join(h.ProfileDir, "SingletonLock")); err != nil {
			t.Fatal(err)
		}
		before := treeHash(t, h.ProfileDir)
		aside := h.ProfileDir + ".aside"
		flushAfterOpen = func() {
			if err := os.Rename(h.ProfileDir, aside); err != nil {
				t.Error(err)
			}
			if err := os.Mkdir(h.ProfileDir, 0o700); err != nil {
				t.Error(err)
			}
		}
		flushAfterChecks = func() {
			os.RemoveAll(h.ProfileDir)
			if err := os.Rename(aside, h.ProfileDir); err != nil {
				t.Error(err)
			}
		}
		err := FlushHat(f.cfg, h, scope)
		flushAfterOpen, flushAfterChecks = func() {}, func() {}
		if _, e := os.Lstat(aside); e == nil {
			os.RemoveAll(h.ProfileDir)
			os.Rename(aside, h.ProfileDir)
		}
		if err == nil || treeHash(t, h.ProfileDir) != before {
			t.Errorf("%s: flushed a folder holding a SingletonLock (err %v)", scope, err)
		}
	}
}

// The alias check compares the folder the handle holds: with the name swapped for
// another folder, a process on the held folder's alias still blocks.
func TestFlushHat_AliasPlusURLBlocks(t *testing.T) {
	f, h := markedHat(t, "durable")
	alias := filepath.Join(f.base, "alias root")
	if err := os.Symlink(f.newRoot, alias); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(alias, "hat-g")
	oldPS := psCommandLines
	t.Cleanup(func() { psCommandLines = oldPS })
	cases := []string{
		"/x/Chrome --user-data-dir=" + dir + " https://example.invalid/",
		"/x/Google Chrome --user-data-dir=" + dir + " https://example.invalid/ --no-first-run",
		"/x/Chrome --user-data-dir=\"" + dir + "\" https://example.invalid/",
		"/x/Chrome --user-data-dir=" + dir,
	}
	for _, c := range cases {
		psCommandLines = func() (string, error) { return c + "\n", nil }
		for _, scope := range allFlushScopes {
			before := treeHash(t, f.base)
			if err := FlushHat(f.cfg, h, scope); err == nil || treeHash(t, f.base) != before {
				t.Errorf("%q/%s: flushed a running profile (err %v)", c, scope, err)
			}
		}
	}
	psCommandLines = func() (string, error) {
		return "/x/Chrome --user-data-dir=" + filepath.Join(alias, "hat-other") + " https://example.invalid/\n", nil
	}
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: another folder's process blocked the flush: %v", err)
	}
}

// The old entry point keeps its behaviour: a process table error does not stop it; the
// marker flush (FlushHat) still refuses on one.
func TestFlushProfileIn_ProcessTableErrorUnchanged(t *testing.T) {
	f, h := markedHat(t, "durable")
	oldPS := psCommandLines
	t.Cleanup(func() { psCommandLines = oldPS })
	psCommandLines = func() (string, error) { return "", errors.New("ps failed") }
	if err := FlushHat(f.cfg, h, FlushFull); err == nil {
		t.Error("FlushHat flushed although the process table could not be read")
	}
	if err := FlushProfileIn(h.ProfileDir, f.newRoot, FlushFull, testOwner); err != nil {
		t.Errorf("FlushProfileIn changed: refused on a process table error: %v", err)
	}
}
