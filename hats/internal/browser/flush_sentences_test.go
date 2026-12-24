package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences of the flush refusals. Each is reached by an ordinary input: a scope that is
// not one of the five, a folder with no marker, a folder that is a link, a folder whose
// contents cannot be removed.

func TestFlushUnknownScopeSentence(t *testing.T) {
	const wrongScope = `unknown flush scope "bogus"; valid: full, cookies, logins, cache, history`
	f, h := markedHat(t, "durable")
	for name, err := range map[string]error{
		"FlushProfile":   f.cfg.FlushProfile(filepath.Join(f.legacy, "group-work"), "bogus"),
		"FlushHat":       FlushHat(f.cfg, h, "bogus"),
		"FlushProfileIn": FlushProfileIn(h.ProfileDir, f.newRoot, "bogus", testOwner),
	} {
		if err == nil || err.Error() != wrongScope {
			t.Errorf("%s: %v", name, err)
		}
	}
	// control: a real scope is not refused for its name
	if err := FlushHat(f.cfg, h, FlushCache); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestFlushRefusalSentencesOfTheMarkerPath(t *testing.T) {
	f, h := markedHat(t, "durable")
	// a hat whose folder is not there and is not <root>/hat-<name>
	elsewhere := h
	elsewhere.ProfileDir = filepath.Join(f.base, "elsewhere", "hat-g")
	err := FlushHat(f.cfg, elsewhere, FlushFull)
	want := "refusing to flush " + `"` + elsewhere.ProfileDir + `"` + ": it is not <profiles root>/hat-g for the root " + `"` + f.newRoot + `"`
	if err == nil || err.Error() != want {
		t.Errorf("absent elsewhere: %v\nwant %s", err, want)
	}
	// no profiles root given
	err = FlushProfileIn(h.ProfileDir, "", FlushFull, testOwner)
	if err == nil || err.Error() != "refusing to flush "+`"`+h.ProfileDir+`"`+": no profiles root given" {
		t.Errorf("no root: %v", err)
	}
	// a folder that is in the root but has no hat- name
	plain := filepath.Join(f.newRoot, "plain")
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	err = FlushProfileIn(plain, f.newRoot, FlushFull, testOwner)
	if err == nil || err.Error() != "refusing to flush "+`"`+plain+`"`+": not a hat-<hat> folder" {
		t.Errorf("not a hat folder: %v", err)
	}
	// a hat- folder that has no ownership marker
	bare := filepath.Join(f.newRoot, "hat-bare")
	if err := os.Mkdir(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	err = FlushProfileIn(bare, f.newRoot, FlushFull, testOwner)
	if err == nil || !strings.Contains(err.Error(), `refusing to flush profile directory for hat "bare": it has no ownership marker`) {
		t.Errorf("no marker: %v", err)
	}
	// a hat- folder that is a link to a folder
	target := filepath.Join(f.base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.newRoot, "hat-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	err = FlushProfileIn(link, f.newRoot, FlushFull, testOwner)
	if err == nil || err.Error() != "refusing to flush "+`"`+link+`"`+": it is not a directory directly inside the profiles root "+`"`+f.newRoot+`"`+", or the root is not acceptable" {
		t.Errorf("link: %v", err)
	}
	if _, e := os.Stat(target); e != nil {
		t.Errorf("the link target was touched: %v", e)
	}
	// control: the owned folder is flushed
	if err := FlushProfileIn(h.ProfileDir, f.newRoot, FlushFull, testOwner); err != nil {
		t.Errorf("control: %v", err)
	}
}

// A folder inside the profile that cannot be emptied stops a full flush and says which one.
func TestFlushFullRemoveFailureSentence(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	// legacy guard
	home := resolvedTemp(t)
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "legacy-browser", "g")
	plantChrome(t, dir)
	ro := filepath.Join(dir, "ro")
	must(t, os.MkdirAll(ro, 0o700))
	must(t, os.WriteFile(filepath.Join(ro, "f"), []byte("x"), 0o600))
	must(t, os.Chmod(ro, 0o500))
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	err := FlushProfile(dir, FlushFull)
	if err == nil || !strings.HasPrefix(err.Error(), "flush full: remove "+filepath.Join(dir, "ro")+": ") {
		t.Errorf("legacy: %v", err)
	}
	must(t, os.Chmod(ro, 0o700))
	if err := FlushProfile(dir, FlushFull); err != nil {
		t.Errorf("legacy control: %v", err)
	}

	// marker guard
	f, h := markedHat(t, "durable")
	ro2 := filepath.Join(h.ProfileDir, "ro")
	must(t, os.MkdirAll(ro2, 0o700))
	must(t, os.WriteFile(filepath.Join(ro2, "f"), []byte("x"), 0o600))
	must(t, os.Chmod(ro2, 0o500))
	t.Cleanup(func() { _ = os.Chmod(ro2, 0o700) })
	err = FlushHat(f.cfg, h, FlushFull)
	if err == nil || !strings.HasPrefix(err.Error(), "flush full: remove "+filepath.Join(h.ProfileDir, "ro")+": ") {
		t.Errorf("marker: %v", err)
	}
	must(t, os.Chmod(ro2, 0o700))
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("marker control: %v", err)
	}
}

// The folder is replaced by a link to itself between the checks and the removal: refused.
func TestFlushFolderTurnedIntoALinkSentence(t *testing.T) {
	f, h := markedHat(t, "durable")
	aside := h.ProfileDir + ".aside"
	flushAfterChecks = func() {
		if err := os.Rename(h.ProfileDir, aside); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(aside, h.ProfileDir); err != nil {
			t.Error(err)
		}
	}
	err := FlushHat(f.cfg, h, FlushFull)
	flushAfterChecks = func() {}
	want := "refusing to flush " + `"hat-g"` + ": it is a link or not a directory"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
	if _, e := os.Stat(filepath.Join(aside, ProfileMarkerName)); e != nil {
		t.Errorf("the folder behind the link was flushed: %v", e)
	}
}

// The folder turns unreadable between the checks and the removal (the marker path): the full
// flush says it cannot read the folder and removes nothing.
func TestFlushFullUnreadableFolderSentence(t *testing.T) {
	needNotRoot(t)
	f, h := markedHat(t, "durable")
	flushAfterChecks = func() { os.Chmod(h.ProfileDir, 0o300) }
	err := FlushHat(f.cfg, h, FlushFull)
	flushAfterChecks = func() {}
	os.Chmod(h.ProfileDir, 0o700)
	if err == nil || !strings.HasPrefix(err.Error(), "flush full: read dir "+h.ProfileDir+": ") {
		t.Errorf("got %v", err)
	}
	if _, e := os.Stat(filepath.Join(h.ProfileDir, "Default", "Preferences")); e != nil {
		t.Errorf("profile content was removed: %v", e)
	}
}
