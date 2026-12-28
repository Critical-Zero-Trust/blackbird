package browser

// Regression tests of hostile layouts.
// Each asserts the SAFE
// outcome: the planted victim survives and an error is returned. Temp directories
// and a temp home only; the real home directory is never read or written.

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// launchHats runs the real Launch with the test seams stubbed, for several hats.
func launchHats(t *testing.T, root string, hats []Hat, name string) error {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o1, o2, o3 := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() { launchProfileInUse, launchPreFlight, launchExec = o1, o2, o3 })
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchExec = func(context.Context, string, ...string) error { return nil }
	cfg := Config{Configured: true, BinaryPath: fake, DefaultHat: name, ManagedRoot: root, InstallationID: testInstallationID, Hats: hats}
	return Launch(context.Background(), cfg, Deps{}, name, "")
}

func hatIn(root, name, class string) Hat {
	return Hat{Name: name, Durability: class, ProfileDir: filepath.Join(root, ManagedProfileDirName(name))}
}

func mustErr(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: expected an error, got nil", what)
	}
}

func mustExist(t *testing.T, p, what string) {
	t.Helper()
	if _, err := os.Stat(p); err != nil {
		t.Errorf("HOLE (%s): %s is gone: %v", what, p, err)
	}
}

// ── no nesting ────────────────────────────────────────────────────

// Nested root, first form: a second configuration's root
// is placed inside the first configuration's throwaway profile.
func TestNested_RootInsideThrowawayProfileRefused(t *testing.T) {
	home := tempHome(t)
	rootA := filepath.Join(home, "data", "profiles")
	hatsA := []Hat{hatIn(rootA, "keep", "durable"), hatIn(rootA, "tmp", "throwaway")}
	if err := launchHats(t, rootA, hatsA, "tmp"); err != nil {
		t.Fatal(err)
	}
	rootB := filepath.Join(rootA, ManagedProfileDirName("tmp"), "inner")
	hatsB := []Hat{hatIn(rootB, "work", "durable")}
	if err := ValidateManagedRoot(rootB, home); err == nil {
		t.Errorf("ValidateManagedRoot accepted a root inside another root's profile")
	}
	mustErr(t, launchHats(t, rootB, hatsB, "work"), "config B launch, root nested in A's throwaway profile")
	if _, err := os.Stat(rootB); err == nil {
		t.Errorf("the nested root was created")
	}
	// The first root's next throwaway launch still works and deletes nothing it should not.
	if err := launchHats(t, rootA, hatsA, "tmp"); err != nil {
		t.Errorf("launch A: %v", err)
	}
	// Deeper, and inside a durable profile.
	for _, r := range []string{
		filepath.Join(rootA, ManagedProfileDirName("keep"), "inner"),
		filepath.Join(rootA, ManagedProfileDirName("tmp"), "a", "b", "c", "d"),
	} {
		mustErr(t, ValidateManagedRoot(r, home), "validate "+r)
		mustErr(t, launchHats(t, r, []Hat{hatIn(r, "x", "throwaway")}, "x"), "launch "+r)
		if _, err := os.Stat(r); err == nil {
			t.Errorf("nested root %s was created", r)
		}
	}
}

// Nested root, second form: the nested root already exists
// (created by some other means). The first configuration's throwaway launch is refused
// and the durable data inside survives.
func TestNested_ExistingNestedRootBlocksThrowawayPurge(t *testing.T) {
	home := tempHome(t)
	rootA := filepath.Join(home, "data", "profiles")
	hatsA := []Hat{hatIn(rootA, "tmp", "throwaway")}
	if err := launchHats(t, rootA, hatsA, "tmp"); err != nil {
		t.Fatal(err)
	}
	// Build the nested root by hand: <first root>/hat-tmp/inner with a root marker and a durable hat.
	inner := filepath.Join(rootA, ManagedProfileDirName("tmp"), "inner")
	markRoot(t, inner)
	markProfile(t, inner, "work", "durable")
	victim := filepath.Join(inner, "hat-work", "durable.txt")
	plantFile(t, victim)
	mustErr(t, launchHats(t, rootA, hatsA, "tmp"), "launch A throwaway with a nested root inside")
	mustExist(t, victim, "durable data of the nested root")
	// The same through the purge function and the reaper.
	_, err := purgeManaged(filepath.Join(rootA, "hat-tmp"), rootA, "tmp", testOwner)
	mustErr(t, err, "purgeManaged")
	mustErr(t, purgeThrowawayProfileIn(filepath.Join(rootA, "hat-tmp"), rootA, testOwner), "purgeThrowawayProfileIn")
	cfg := Config{Configured: true, ManagedRoot: rootA, InstallationID: testInstallationID, Hats: hatsA}
	if got := ReapThrowaway(cfg, Deps{}, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("reaper purged %v", got)
	}
	mustExist(t, victim, "durable data of the nested root (after purge and reap)")
	// A nested profile marker (not a root marker) at depth blocks it too.
	other := filepath.Join(home, "d2", "profiles")
	if err := launchHats(t, other, []Hat{hatIn(other, "tmp", "throwaway")}, "tmp"); err != nil {
		t.Fatal(err)
	}
	v2 := filepath.Join(other, "hat-tmp", "x", "y", "hat-z", "data.txt")
	plantFile(t, v2)
	plantFile(t, filepath.Join(other, "hat-tmp", "x", "y", "hat-z", ProfileMarkerName))
	mustErr(t, launchHats(t, other, []Hat{hatIn(other, "tmp", "throwaway")}, "tmp"), "nested profile marker")
	mustExist(t, v2, "data beside a nested profile marker")
}

// A root with a marker-bearing ancestor is refused by identity of ancestry even when
// the root itself does not exist yet, and when reached through a symlink.
func TestNested_ThroughSymlinkAndAbsentTail(t *testing.T) {
	home := tempHome(t)
	rootA := filepath.Join(home, "data", "profiles")
	if err := launchHats(t, rootA, []Hat{hatIn(rootA, "tmp", "throwaway")}, "tmp"); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "alias")
	if err := os.Symlink(filepath.Join(rootA, "hat-tmp"), link); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{filepath.Join(link, "inner"), filepath.Join(link, "p", "q")} {
		mustErr(t, ValidateManagedRoot(r, home), "validate "+r)
		mustErr(t, launchHats(t, r, []Hat{hatIn(r, "x", "durable")}, "x"), "launch "+r)
	}
	if _, err := os.Stat(filepath.Join(rootA, "hat-tmp", "inner")); err == nil {
		t.Errorf("nested root created through the symlink")
	}
	// A root next to (not inside) the marked root is fine.
	sib := filepath.Join(home, "data", "profiles2")
	if err := ValidateManagedRoot(sib, home); err != nil {
		t.Errorf("sibling root refused: %v", err)
	}
}

// ── other applications' data ───────────────────────────────

// The root at a browser's own data
// directory is refused by path, whether or not it exists, and nothing is created.
func TestProtected_BrowserDataDirsRefusedByPath(t *testing.T) {
	home := tempHome(t)
	for _, sub := range []string{
		"Library/Application Support/Google/Chrome", "Library/Application Support/Google",
		"Library/Application Support/Google/Chrome/Default",
		"Library/Application Support/Chromium", "Library/Application Support/BraveSoftware/Brave-Browser",
		"Library/Application Support/Microsoft Edge", "Library/Application Support/Arc",
		"Library/Application Support/Vivaldi", "Library/Application Support/Opera",
		"Library/Application Support/com.operasoftware.Opera", "Library/Application Support/Firefox/Profiles",
		"Library/Safari", "Library/Caches/Google/Chrome",
		// other applications' data
		"Library/Keychains", "Library/Containers/x", "Library/Group Containers", "Library/Mobile Documents/com~apple~CloudDocs/hats",
		"Library/CloudStorage/Dropbox", "Desktop", "Documents", "Documents/hats", "Downloads", "Pictures", "Pictures/p",
		"Movies", "Music", "Public",
	} {
		root := filepath.Join(home, sub)
		if err := ValidateManagedRoot(root, home); err == nil {
			t.Errorf("accepted %s", sub)
		}
		mustErr(t, launchHats(t, root, []Hat{hatIn(root, "default", "throwaway")}, "default"), "launch "+sub)
		if _, err := os.Stat(root); err == nil {
			t.Errorf("%s was created", sub)
		}
	}
	// The same, with the case spelled differently.
	mustErr(t, ValidateManagedRoot(filepath.Join(home, "library/application support/GOOGLE/chrome"), home), "case-variant Chrome dir")
	// A root that contains a protected location.
	mustErr(t, ValidateManagedRoot(filepath.Join(home, "Library", "Application Support", "Google"), home), "contains Chrome")
	// The default location for this tool, a dedicated subdirectory, is allowed.
	if err := ValidateManagedRoot(filepath.Join(home, "Library", "Application Support", "blackbird", "hats", "profiles"), home); err != nil {
		t.Errorf("default root refused: %v", err)
	}
	mustErr(t, ValidateManagedRoot(filepath.Join(home, "Library", "Application Support"), home), "Application Support itself")
}

func TestProtected_SystemAppDirsRefused(t *testing.T) {
	home := tempHome(t)
	for _, r := range []string{"/usr/local", "/usr/local/hats", "/opt/homebrew", "/opt/homebrew/var/hats"} {
		mustErr(t, ValidateManagedRoot(r, home), r)
	}
}

// By identity: an existing, empty browser data directory reached through a symlink
// is refused, and the browser's own data stays.
func TestProtected_ChromeDirByIdentityAndData(t *testing.T) {
	home := tempHome(t)
	chrome := filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	cookies := filepath.Join(chrome, "Default", "Cookies")
	plantFile(t, cookies)
	alias := filepath.Join(home, "elsewhere")
	if err := os.Symlink(chrome, alias); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{chrome, alias} {
		mustErr(t, ValidateManagedRoot(r, home), "validate "+r)
		mustErr(t, launchHats(t, r, []Hat{hatIn(r, "default", "throwaway")}, "default"), "launch "+r)
	}
	mustExist(t, cookies, "browser data")
	// Empty variant.
	empty := filepath.Join(home, "Library", "Application Support", "Arc")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	mustErr(t, launchHats(t, empty, []Hat{hatIn(empty, "default", "throwaway")}, "default"), "empty Arc dir")
	if _, err := os.Lstat(filepath.Join(empty, RootMarkerName)); err == nil {
		t.Errorf("a marker was written into an application's directory")
	}
}

// a profile directory is named with a fixed prefix, so a hat named
// "default" cannot coincide with the "Default" directory another program creates in
// a shared root (case-insensitive volumes included).
func TestPrefix_HatNeverCoincidesWithAnotherProgramsDirectory(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "data", "profiles")
	h := []Hat{hatIn(root, "default", "throwaway")}
	if err := launchHats(t, root, h, "default"); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(h[0].ProfileDir) != "hat-default" {
		t.Errorf("profile directory is %q", h[0].ProfileDir)
	}
	cookies := filepath.Join(root, "Default", "Cookies")
	plantFile(t, cookies)
	plantFile(t, filepath.Join(root, "Local State"))
	if err := launchHats(t, root, h, "default"); err != nil {
		t.Fatalf("second launch: %v", err)
	}
	mustExist(t, cookies, "another program's Default directory in the same root")
	mustExist(t, filepath.Join(root, "Local State"), "another program's file in the same root")
	// A directory without the prefix is not a profile of this tool.
	mustErr(t, purgeThrowawayProfileIn(filepath.Join(root, "Default"), root, testOwner), "purge of a directory without the prefix")
	mustExist(t, cookies, "unprefixed directory")
	// A profile directory that is not <root>/hat-<hat> is refused.
	bad := Hat{Name: "default", Durability: "throwaway", ProfileDir: filepath.Join(root, "default")}
	mustErr(t, launchHats(t, root, []Hat{bad}, "default"), "unprefixed profile directory")
}

// ── home from the account record as well ──────────────────────────

// HOME is wrong, so the checks that depend on
// it would not fire. The account record's home is checked as well.
func TestHome_WrongEnvironmentHomeStillProtectsAccountHome(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(base, "Users", "alice")
	if err := os.MkdirAll(filepath.Join(real, "Desktop"), 0o700); err != nil {
		t.Fatal(err)
	}
	thesis := filepath.Join(real, "Documents", "thesis.txt")
	plantFile(t, thesis)
	fake := filepath.Join(base, "fakehome")
	if err := os.MkdirAll(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fake)
	setAccountHome(t, real)
	for _, r := range []string{real, filepath.Join(real, "Desktop"), filepath.Join(real, "Documents"), filepath.Join(real, "Library", "Application Support", "Google", "Chrome")} {
		mustErr(t, ValidateManagedRoot(r, fake), "validate "+r)
		mustErr(t, launchHats(t, r, []Hat{hatIn(r, "x", "throwaway")}, "x"), "launch "+r)
		if _, err := os.Stat(filepath.Join(r, RootMarkerName)); err == nil {
			t.Errorf("a root marker was written into %s", r)
		}
	}
	mustExist(t, thesis, "account home data")
	// A purge is refused when the two homes differ and the root fails either check.
	root := filepath.Join(real, "Documents", "p")
	dir := filepath.Join(root, "hat-x")
	plantFile(t, filepath.Join(dir, "f"))
	mustErr(t, purgeThrowawayProfileIn(dir, root, testOwner), "purge under the account home's Documents")
	mustExist(t, filepath.Join(dir, "f"), "profile under the account home's Documents")
	// A root that passes both checks works.
	ok := filepath.Join(base, "data", "profiles")
	if err := launchHats(t, ok, []Hat{hatIn(ok, "x", "throwaway")}, "x"); err != nil {
		t.Errorf("a root fine under both homes was refused: %v", err)
	}
	// The other direction: the account home is the temp home and HOME is wrong.
	if got := managedHomes(); len(got) != 2 {
		t.Errorf("managedHomes = %v, want both homes", got)
	}
}

// ── errors are not emptiness ──────────────────────────────────────

type failingLister struct{ err error }

func (f failingLister) Readdirnames(int) ([]string, error) { return nil, f.err }

type listerOf struct{ names []string }

func (l listerOf) Readdirnames(int) ([]string, error) {
	if len(l.names) == 0 {
		return nil, io.EOF
	}
	return l.names[:1], nil
}

func TestEmptiness_OnlyEOFMeansEmpty(t *testing.T) {
	if has, err := hasEntries(listerOf{}); err != nil || has {
		t.Errorf("EOF: has=%v err=%v", has, err)
	}
	if has, err := hasEntries(listerOf{names: []string{"a"}}); err != nil || !has {
		t.Errorf("entry: has=%v err=%v", has, err)
	}
	if _, err := hasEntries(failingLister{errors.New("input/output error")}); err == nil {
		t.Errorf("a read error was reported as empty")
	}
}

func TestEmptiness_UnreadableDirectoryIsRefusal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}
	home := tempHome(t)
	// Unreadable root.
	root := filepath.Join(home, "data", "profiles")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(root, "something")
	plantFile(t, victim)
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	if st, err := ManagedRootState(root, testOwner); err == nil {
		t.Errorf("unreadable root: state %q, no error", st)
	}
	if st, err := CheckManagedRoot(root, testOwner); err == nil {
		t.Errorf("CheckManagedRoot of an unreadable root: state %q, no error", st)
	}
	mustErr(t, launchHats(t, root, []Hat{hatIn(root, "x", "throwaway")}, "x"), "launch with an unreadable root")
	_ = os.Chmod(root, 0o700)
	mustExist(t, victim, "content of the unreadable root")
	if _, err := os.Lstat(filepath.Join(root, RootMarkerName)); err == nil {
		t.Errorf("an unreadable root was adopted")
	}
	// Unreadable profile directory inside a marked root.
	root2 := filepath.Join(home, "d2", "profiles")
	markRoot(t, root2)
	dir := filepath.Join(root2, "hat-x")
	v2 := filepath.Join(dir, "f")
	plantFile(t, v2)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	mustErr(t, launchHats(t, root2, []Hat{hatIn(root2, "x", "throwaway")}, "x"), "launch with an unreadable profile directory")
	mustErr(t, purgeThrowawayProfileIn(dir, root2, testOwner), "purge of an unreadable profile directory")
	_ = os.Chmod(dir, 0o700)
	mustExist(t, v2, "content of the unreadable profile directory")
	if _, err := os.Lstat(filepath.Join(dir, ProfileMarkerName)); err == nil {
		t.Errorf("an unreadable profile directory was adopted")
	}
}

// Hidden files count as content: a directory holding only .DS_Store or .localized is
// not adopted unless it carries the root marker.
func TestEmptiness_HiddenFilesAreContent(t *testing.T) {
	home := tempHome(t)
	for _, name := range []string{".DS_Store", ".localized"} {
		root := filepath.Join(home, "data-"+strings.TrimPrefix(name, "."), "profiles")
		plantFile(t, filepath.Join(root, name))
		if st, err := ManagedRootState(root, testOwner); err != nil || st != RootUnmarked {
			t.Errorf("%s: state=%q err=%v", name, st, err)
		}
		mustErr(t, launchHats(t, root, []Hat{hatIn(root, "x", "throwaway")}, "x"), "adopt root with only "+name)
		if _, err := os.Lstat(filepath.Join(root, RootMarkerName)); err == nil {
			t.Errorf("root with only %s was adopted", name)
		}
		// Same for a profile directory in a marked root.
		r2 := filepath.Join(home, "m-"+strings.TrimPrefix(name, "."), "profiles")
		markRoot(t, r2)
		plantFile(t, filepath.Join(r2, "hat-x", name))
		mustErr(t, launchHats(t, r2, []Hat{hatIn(r2, "x", "throwaway")}, "x"), "adopt profile with only "+name)
		mustExist(t, filepath.Join(r2, "hat-x", name), "hidden file in a profile directory")
	}
	// With the root marker present the root is ours, whatever else it holds.
	r3 := filepath.Join(home, "data-marked", "profiles")
	markRoot(t, r3)
	plantFile(t, filepath.Join(r3, ".DS_Store"))
	if st, err := ManagedRootState(r3, testOwner); err != nil || st != RootMarked {
		t.Errorf("marked root with .DS_Store: %q %v", st, err)
	}
}

// ── strict marker parsing ─────────────────────────────────────────

func TestMarker_StrictParsing(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "data", "profiles")
	markRoot(t, root)
	good := `{"tool":"hats-managed","version":1,"kind":"profile","hat":"x","class":"throwaway"}` + "\n"
	// The bodies below are written as version 1 and rewritten to version 2 with
	// this installation's id when planted, so the strictness under test is the
	// current format's.
	v2 := func(s string) string {
		return strings.Replace(s, `"version":1,`, `"version":2,"installation":"`+testInstallationID+`",`, 1)
	}
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"exact", good, true},
		{"upper-case key", `{"tool":"hats-managed","version":1,"kind":"profile","hat":"x","Class":"throwaway"}` + "\n", false},
		{"duplicate key", `{"tool":"hats-managed","version":1,"kind":"profile","hat":"x","class":"durable","class":"throwaway"}` + "\n", false},
		{"unknown key", `{"tool":"hats-managed","version":1,"kind":"profile","hat":"x","class":"throwaway","extra":1}` + "\n", false},
		{"wrong tool", `{"tool":"someone-else","version":1,"kind":"profile","hat":"x","class":"throwaway"}` + "\n", false},
		{"wrong version", `{"tool":"hats-managed","version":3,"kind":"profile","hat":"x","class":"throwaway"}` + "\n", false},
		{"no version", `{"tool":"hats-managed","kind":"profile","hat":"x","class":"throwaway"}` + "\n", false},
		{"string version", `{"tool":"hats-managed","version":"1","kind":"profile","hat":"x","class":"throwaway"}` + "\n", false},
		{"padding after", strings.TrimSuffix(good, "\n") + strings.Repeat(" ", 100) + "\n", false},
		{"trailing garbage", good + "x", false},
		{"leading space", " " + good, false},
		{"two documents", good + good, false},
		{"huge", strings.TrimSuffix(good, "\n") + strings.Repeat(" ", 8192), false},
		{"nul padding", good + strings.Repeat("\x00", 8192), false},
		{"unknown class", `{"tool":"hats-managed","version":1,"kind":"profile","hat":"x","class":"other"}` + "\n", false},
		{"unknown kind", `{"tool":"hats-managed","version":1,"kind":"weird","hat":"x","class":"throwaway"}` + "\n", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		dir := filepath.Join(root, "hat-x")
		_ = os.RemoveAll(dir)
		plantFile(t, filepath.Join(dir, "victim"))
		if err := os.WriteFile(filepath.Join(dir, ProfileMarkerName), []byte(v2(c.body)), 0o600); err != nil {
			t.Fatal(err)
		}
		err := launchHats(t, root, []Hat{hatIn(root, "x", "throwaway")}, "x")
		if c.ok {
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			}
			if _, e := os.Stat(filepath.Join(dir, "victim")); e == nil {
				t.Errorf("%s: a valid throwaway profile was not purged", c.name)
			}
			continue
		}
		mustErr(t, err, c.name)
		mustExist(t, filepath.Join(dir, "victim"), c.name)
	}
}

func TestMarker_RoundTripExact(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "data", "profiles")
	if err := launchHats(t, root, []Hat{hatIn(root, "x", "durable")}, "x"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, RootMarkerName))
	if err != nil || string(b) != `{"tool":"hats-managed","version":2,"installation":"`+testInstallationID+`","kind":"root"}`+"\n" {
		t.Errorf("root marker = %q %v", b, err)
	}
	b, _ = os.ReadFile(filepath.Join(root, "hat-x", ProfileMarkerName))
	if string(b) != `{"tool":"hats-managed","version":2,"installation":"`+testInstallationID+`","kind":"profile","hat":"x","class":"durable"}`+"\n" {
		t.Errorf("profile marker = %q", b)
	}
	// A root marker with the wrong shape is not a root marker.
	bad := filepath.Join(home, "d2", "profiles")
	plantFile(t, filepath.Join(bad, RootMarkerName))
	if err := os.WriteFile(filepath.Join(bad, RootMarkerName), []byte(`{"tool":"hats-managed","version":2,"installation":"`+testInstallationID+`","kind":"root","hat":"x"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustErr(t, launchHats(t, bad, []Hat{hatIn(bad, "x", "throwaway")}, "x"), "root marker with an extra field")
}
