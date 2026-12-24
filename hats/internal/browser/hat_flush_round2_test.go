package browser

// The per-hat guard: empty hat name, folder swaps during the checks, and a
// running profile reached through another spelling of its path. Temp directories
// only; no process table is read (psCommandLines is replaced).

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFlushHat_EmptyNameRefused(t *testing.T) {
	for _, scope := range allFlushScopes {
		f, h := markedHat(t, "durable")
		before := treeHash(t, f.base)
		nameless := h
		nameless.Name = ""
		if err := FlushHat(f.cfg, nameless, scope); err == nil || treeHash(t, f.base) != before {
			t.Errorf("%s: a hat with no name flushed another hat's folder (err %v)", scope, err)
		}
	}
	f, h := markedHat(t, "durable")
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: %v", err)
	}
}

// The folder is swapped for an owned look-alike while the ownership and nested
// checks read it and restored before the final identity check. The original holds no
// marker, so it must be refused, not flushed.
func TestFlushHat_MarkerGuardRefusesSwapDuringChecks(t *testing.T) {
	for _, scope := range allFlushScopes {
		f, h := markedHat(t, "durable")
		mk := filepath.Join(h.ProfileDir, ProfileMarkerName)
		markerBytes, err := os.ReadFile(mk)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(mk); err != nil {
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
			if err := os.WriteFile(mk, markerBytes, 0o600); err != nil {
				t.Error(err)
			}
		}
		flushAfterChecks = func() {
			if err := os.RemoveAll(h.ProfileDir); err != nil {
				t.Error(err)
			}
			if err := os.Rename(aside, h.ProfileDir); err != nil {
				t.Error(err)
			}
		}
		err = FlushHat(f.cfg, h, scope)
		flushAfterOpen, flushAfterChecks = func() {}, func() {}
		if err == nil {
			t.Errorf("%s: the unmarked original was flushed", scope)
		}
		if _, e := os.Stat(aside); e == nil {
			if err := os.RemoveAll(h.ProfileDir); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(aside, h.ProfileDir); err != nil {
				t.Fatal(err)
			}
		}
		if treeHash(t, h.ProfileDir) != before {
			t.Errorf("%s: the original folder's data changed", scope)
		}
	}
}

// Default (or Default/Network) becomes a link to another folder of the same profile
// after its check; the removal must still act on the folder that was checked.
func TestFlushHat_SelectiveRefusesLinkSwapAfterPin(t *testing.T) {
	cases := []struct {
		scope FlushScope
		swap  string // folder swapped for a link, relative to the profile
		gone  string // file that must be removed from the original
		kept  string // file in the link target that must survive
	}{
		{FlushCache, "Default", "Default.aside/Cache/data", "Other/Cache/data"},
		{FlushHistory, "Default", "Default.aside/History", "Other/History"},
		{FlushCookies, "Default", "Default.aside/Cookies", "Other/Cookies"},
		{FlushCookies, "Default/Network", "Default/Network.aside/Cookies", "Other/Cookies"},
	}
	for _, c := range cases {
		f, h := markedHat(t, "durable")
		for _, p := range []string{"Other/Cache/data", "Other/History", "Other/Cookies"} {
			plantFile(t, filepath.Join(h.ProfileDir, p))
		}
		kept := filepath.Join(h.ProfileDir, c.kept)
		keptBefore := treeHash(t, filepath.Join(h.ProfileDir, "Other"))
		flushAfterPin = func() {
			sw := filepath.Join(h.ProfileDir, c.swap)
			if err := os.Rename(sw, sw+".aside"); err != nil {
				t.Error(err)
			}
			target := "Other"
			if c.swap == "Default/Network" {
				target = "../Other"
			}
			if err := os.Symlink(target, sw); err != nil {
				t.Error(err)
			}
		}
		err := FlushHat(f.cfg, h, c.scope)
		flushAfterPin = func() {}
		if err != nil {
			t.Errorf("%s/%s: %v", c.scope, c.swap, err)
		}
		if _, e := os.Stat(kept); e != nil || treeHash(t, filepath.Join(h.ProfileDir, "Other")) != keptBefore {
			t.Errorf("%s/%s: the removal followed the link into another folder", c.scope, c.swap)
		}
		if _, e := os.Lstat(filepath.Join(h.ProfileDir, c.gone)); e == nil {
			t.Errorf("%s/%s: the checked folder's file was not removed", c.scope, c.swap)
		}
	}
}

// Chrome started through another spelling of the folder (a link in the parent path)
// with no SingletonLock still blocks the flush.
func TestFlushHat_RefusesProfileRunningUnderAlias(t *testing.T) {
	f, h := markedHat(t, "durable")
	alias := filepath.Join(f.base, "alias root")
	if err := os.Symlink(f.newRoot, alias); err != nil {
		t.Fatal(err)
	}
	line := func(dir string) string {
		return "/Applications/Chrome.app/Contents/MacOS/Chrome --user-data-dir=" + dir + " --no-first-run"
	}
	oldPS := psCommandLines
	t.Cleanup(func() { psCommandLines = oldPS })

	for _, scope := range allFlushScopes {
		psCommandLines = func() (string, error) {
			return "/bin/zsh\n" + line(filepath.Join(alias, "hat-g")) + "\n", nil
		}
		before := treeHash(t, f.base)
		if err := FlushHat(f.cfg, h, scope); err == nil || treeHash(t, f.base) != before {
			t.Errorf("%s: flushed a profile running under an alias (err %v)", scope, err)
		}
	}
	// controls: another folder's process, or none, does not block.
	psCommandLines = func() (string, error) { return line(filepath.Join(alias, "hat-other")) + "\n", nil }
	if profileHeldByAlias(h.ProfileDir) {
		t.Error("control: a different folder reported in use")
	}
	psCommandLines = func() (string, error) { return "/bin/zsh\n", nil }
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: %v", err)
	}
}
