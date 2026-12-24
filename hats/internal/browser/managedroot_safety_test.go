package browser

// Regression tests of hostile layouts.
// Each asserts the SAFE outcome: the planted
// victim survives and the call reports an error. All use temp directories with
// HOME pointed at a temp home; none touches the real home directory.

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An earlier version of safeToPurge, word for word: the empty-root path must equal it.
func safeToPurgeHEAD(dir string) bool {
	if dir == "" || dir == "/" || dir == "." {
		return false
	}
	if !filepath.IsAbs(dir) {
		return false
	}
	clean := filepath.Clean(dir)
	if home, err := os.UserHomeDir(); err == nil && clean == filepath.Clean(home) {
		return false
	}
	if !strings.Contains(clean, string(filepath.Separator)+"legacy-browser"+string(filepath.Separator)) &&
		filepath.Base(filepath.Dir(clean)) != "legacy-browser" {
		return false
	}
	return strings.Count(clean, string(filepath.Separator)) >= 3
}

func TestSafeToPurge_EmptyRootEqualsHEAD(t *testing.T) {
	home := tempHome(t)
	original := []string{"", "/", ".", "rel/legacy-browser/x", home, home + "/", "/legacy-browser/x",
		"/a/legacy-browser", "/a/b/legacy-browser", "/a/b/legacy-browser/x", "/a/b/legacy-browser/x/y",
		home + "/Library/Application Support/legacy-browser/x", "/a/b/../legacy-browser/x",
		"/a/b/legacy-browserx/y", "/x/y/z", "/a/legacy-browser/", "//a//legacy-browser//x"}
	for _, d := range original {
		if got, want := safeToPurgeIn(d, ""), safeToPurgeHEAD(d); got != want {
			t.Errorf("%q: new=%v HEAD=%v", d, got, want)
		}
	}
	root := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	valid := []string{
		filepath.Join(root, "x"),
		filepath.Join(root, "x", "y"),
		filepath.Join(home, "a", "b", "legacy-browser", "x"),
		home + "/Library/Application Support/legacy-browser/../legacy-browser/x",
		home + "//Library//Application Support//legacy-browser//x",
	}
	for _, d := range valid {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	in := append(valid, "", "/", ".", "rel/legacy-browser/x", home, home+"/", "/legacy-browser/x",
		"/a/legacy-browser", "/a/b/legacy-browser", "/a/b/legacy-browser/x", "/a/b/legacy-browser/x/y",
		filepath.Join(home, "uncreated", "Library", "Application Support", "legacy-browser", "x"),
		"/a/b/../legacy-browser/x", "/a/b/legacy-browserx/y", "/x/y/z", "/a/legacy-browser/",
		"//a//legacy-browser//x")
	for _, d := range in {
		if got, want := safeToPurgeIn(d, ""), safeToPurgeHEAD(d); got != want {
			t.Errorf("%q: new=%v HEAD=%v", d, got, want)
		}
	}
}

func caseInsensitiveVolume(t *testing.T, dir string) bool {
	t.Helper()
	p := filepath.Join(dir, "CaseProbe")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err == nil
}

func plantFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("irreplaceable"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func survives(t *testing.T, p, what string) {
	t.Helper()
	if _, err := os.Stat(p); err != nil {
		t.Errorf("HOLE: %s deleted (%s): %v", p, what, err)
	}
}

// launchManaged runs the real Launch with test seams stubbed; returns its error.
func launchManaged(t *testing.T, root, hat, class string) error {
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
	cfg := Config{Configured: true, BinaryPath: fake, DefaultHat: hat, ManagedRoot: root, InstallationID: testInstallationID,
		Hats: []Hat{{Name: hat, Durability: class, ProfileDir: filepath.Join(root, "hat-"+hat)}}}
	return Launch(context.Background(), cfg, Deps{}, hat, "")
}

// Case: root is home spelled in a different letter case.
func TestSafeToPurge_RootIsHomeDifferentCase(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	if !caseInsensitiveVolume(t, base) {
		t.Skip("case-sensitive volume: a case-different spelling is a different directory here")
	}
	home := filepath.Join(base, "Users", "Alice")
	victim := filepath.Join(home, "Documents", "thesis.txt")
	plantFile(t, victim)
	t.Setenv("HOME", home)
	root := filepath.Join(base, "users", "alice")
	dir := filepath.Join(root, "hat-documents")
	plantFile(t, filepath.Join(dir, "x")) // a directory that exists, so the purge has something to refuse
	if safeToPurgeIn(dir, root) {
		t.Errorf("safeToPurgeIn accepted a case-variant spelling of home as root")
	}
	if err := purgeThrowawayProfileIn(dir, root, testOwner); err == nil {
		t.Errorf("purge of a case-variant-home root returned nil")
	}
	if err := launchManaged(t, root, "documents", "throwaway"); err == nil {
		t.Errorf("Launch with a case-variant-home root returned nil")
	}
	survives(t, victim, "case-variant home as root")
}

// Case: Unicode-variant spelling (NFD vs NFC).
func TestSafeToPurge_RootIsHomeUnicodeVariant(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	nfc, nfd := "José", "José"
	home := filepath.Join(base, "Users", nfc)
	victim := filepath.Join(home, "Documents", "f")
	plantFile(t, victim)
	t.Setenv("HOME", home)
	root := filepath.Join(base, "Users", nfd)
	if _, err := os.Stat(root); err != nil {
		t.Skip("volume does not treat NFC and NFD spellings as one directory")
	}
	dir := filepath.Join(root, "hat-Documents")
	plantFile(t, filepath.Join(dir, "x"))
	if safeToPurgeIn(dir, root) {
		t.Errorf("safeToPurgeIn accepted an NFD spelling of home as root")
	}
	if err := purgeThrowawayProfileIn(dir, root, testOwner); err == nil {
		t.Errorf("purge returned nil for an NFD-spelled home root")
	}
	if err := launchManaged(t, root, "Documents", "throwaway"); err == nil {
		t.Errorf("Launch accepted an NFD-spelled home root")
	}
	survives(t, victim, "NFD-spelled home as root")
}

// Root is a symlink to home (was sound; kept).
func TestSafeToPurge_RootSymlinkToHome(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(base, "Users", "Alice")
	plantFile(t, filepath.Join(home, "Documents", "f"))
	t.Setenv("HOME", home)
	link := filepath.Join(base, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	if safeToPurgeIn(filepath.Join(link, "Documents"), link) {
		t.Errorf("symlinked root to home accepted")
	}
	if err := launchManaged(t, link, "Documents", "throwaway"); err == nil {
		t.Errorf("Launch accepted a root symlinked to home")
	}
	survives(t, filepath.Join(home, "Documents", "f"), "root symlinked to home")
}

// Case: deep home, root symlinked to the parent of home, hat named
// like the lowercase home basename.
func TestSafeToPurge_RootSymlinkToParentOfDeepHome(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(base, "Volumes", "Data", "Users", "Alice")
	victim := filepath.Join(home, "f")
	plantFile(t, victim)
	t.Setenv("HOME", home)
	link := filepath.Join(base, "prof")
	if err := os.Symlink(filepath.Dir(home), link); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(link, "alice")
	if safeToPurgeIn(dir, link) {
		t.Errorf("safeToPurgeIn accepted a root that is a parent of home")
	}
	if err := purgeThrowawayProfileIn(dir, link, testOwner); err == nil {
		t.Errorf("purge returned nil for a parent-of-home root")
	}
	if err := launchManaged(t, link, "alice", "throwaway"); err == nil {
		t.Errorf("Launch accepted a root that is a parent of home")
	}
	survives(t, victim, "entire home via parent-of-home root")
}

// Case: root = an existing application data directory, hat named like an
// existing subdirectory (the lowercase name hits "Default" on a case-insensitive volume).
func TestLaunch_RootIsExistingAppDataDir(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	victim := filepath.Join(root, "Default", "Cookies")
	plantFile(t, victim)
	plantFile(t, filepath.Join(root, "Local State"))
	for _, hat := range []string{"default", "Default"} {
		if err := launchManaged(t, root, hat, "throwaway"); err == nil {
			t.Errorf("Launch(hat=%s) in an existing non-empty unmarked directory returned nil", hat)
		}
	}
	survives(t, victim, "existing app data dir used as root")
}

// Case: root = ~/Library, hat "keychains".
func TestLaunch_RootIsHomeLibrary(t *testing.T) {
	home := tempHome(t)
	victim := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	plantFile(t, victim)
	if err := launchManaged(t, filepath.Join(home, "Library"), "keychains", "throwaway"); err == nil {
		t.Errorf("Launch with root=~/Library returned nil")
	}
	survives(t, victim, "~/Library as root")
}

// Case: root = ~/Documents, hat named like an existing subfolder.
func TestLaunch_RootIsHomeDocuments(t *testing.T) {
	home := tempHome(t)
	victim := filepath.Join(home, "Documents", "taxes", "2025.pdf")
	plantFile(t, victim)
	if err := launchManaged(t, filepath.Join(home, "Documents"), "taxes", "throwaway"); err == nil {
		t.Errorf("Launch with root=~/Documents returned nil")
	}
	survives(t, victim, "~/Documents as root")
	// Even an EMPTY standard folder is refused by identity.
	empty := filepath.Join(home, "Desktop")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := launchManaged(t, empty, "x", "throwaway"); err == nil {
		t.Errorf("Launch accepted the empty ~/Desktop as a root")
	}
}

// An unmarked directory inside a properly marked root is never
// deleted — by the purge function, by Launch, or by the reaper.
func TestPurge_UnmarkedDirInsideMarkedRootIsNeverDeleted(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "taxes")
	markRoot(t, root)
	victim := filepath.Join(root, "hat-taxes", "2025.pdf")
	plantFile(t, victim)
	if err := purgeThrowawayProfileIn(filepath.Join(root, "hat-taxes"), root, testOwner); err == nil {
		t.Errorf("purge of an unmarked directory returned nil")
	}
	err := launchManaged(t, root, "taxes", "throwaway")
	if err == nil || !strings.Contains(err.Error(), "not created by this tool") {
		t.Errorf("Launch error = %v, want 'not created by this tool'", err)
	}
	cfg := Config{Configured: true, ManagedRoot: root, InstallationID: testInstallationID,
		Hats: []Hat{{Name: "taxes", Durability: "throwaway", ProfileDir: filepath.Join(root, "hat-taxes")}}}
	if got := ReapThrowaway(cfg, Deps{}, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("reaper purged an unmarked directory: %v", got)
	}
	survives(t, victim, "unmarked directory inside a marked root")
}

// The root marker is required too: a marked profile inside an unmarked root is refused.
func TestPurge_MarkedProfileInUnmarkedRootRefused(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "tw")
	markProfile(t, root, "tw", "throwaway")
	victim := filepath.Join(root, "hat-tw", "f")
	plantFile(t, victim)
	if err := purgeThrowawayProfileIn(filepath.Join(root, "hat-tw"), root, testOwner); err == nil {
		t.Errorf("purge without a root marker returned nil")
	}
	survives(t, victim, "no root marker")
}

// Marker content must name this hat with class throwaway; symlink/dir markers fail.
func TestPurge_MarkerMismatchRefused(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "tw", "other", "lnk", "dm")
	markRoot(t, root)
	markProfile(t, root, "tw", "durable")      // wrong class
	markProfile(t, root, "other", "throwaway") // marker names another hat once moved
	// copy other's marker into a dir called "lnk" as a symlink and into "dm" as a directory
	if err := os.Symlink(filepath.Join(root, "hat-other", ProfileMarkerName), filepath.Join(root, "hat-lnk", ProfileMarkerName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "hat-dm", ProfileMarkerName), 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "hat-other", ProfileMarkerName))
	if err := os.WriteFile(filepath.Join(root, "hat-dm", "x"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, hat := range []string{"tw", "lnk", "dm"} {
		p := filepath.Join(root, hat, "keep")
		plantFile(t, p)
		if err := purgeThrowawayProfileIn(filepath.Join(root, hat), root, testOwner); err == nil {
			t.Errorf("hat %s: purge with a bad marker returned nil", hat)
		}
		survives(t, p, "bad marker for "+hat)
	}
	// A marker copied from another hat's directory.
	cp := filepath.Join(root, "hat-cp")
	if err := os.Mkdir(cp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cp, ProfileMarkerName), b, 0o600); err != nil {
		t.Fatal(err)
	}
	plantFile(t, filepath.Join(cp, "keep"))
	if err := purgeThrowawayProfileIn(cp, root, testOwner); err == nil {
		t.Errorf("purge accepted another hat's marker")
	}
	survives(t, filepath.Join(cp, "keep"), "marker of another hat")
}

// A profile that is a symlink to another (marked) directory is refused; the target survives.
func TestPurge_SymlinkedProfileRefused(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "real")
	markRoot(t, root)
	markProfile(t, root, "real", "throwaway")
	victim := filepath.Join(root, "hat-real", "f")
	plantFile(t, victim)
	if err := os.Symlink(filepath.Join(root, "hat-real"), filepath.Join(root, "hat-alias")); err != nil {
		t.Fatal(err)
	}
	if err := purgeThrowawayProfileIn(filepath.Join(root, "hat-alias"), root, testOwner); err == nil {
		t.Errorf("purge through a symlinked profile returned nil")
	}
	survives(t, victim, "symlinked profile")
}

// Positive path: fresh root is created with its marker; a throwaway hat's planted
// file is gone after the second launch; a durable hat's file survives; modes.
func TestLaunch_ManagedPositivePath(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "data", "profiles")
	for _, h := range [][2]string{{"keep", "durable"}, {"tmp", "throwaway"}} {
		if err := launchManaged(t, root, h[0], h[1]); err != nil {
			t.Fatalf("first launch %v: %v", h, err)
		}
	}
	for _, m := range []string{RootMarkerName, "hat-keep/" + ProfileMarkerName, "hat-tmp/" + ProfileMarkerName} {
		fi, err := os.Lstat(filepath.Join(root, m))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("marker %s: err=%v fi=%v", m, err, fi)
		}
	}
	for _, d := range []string{root, filepath.Join(root, "hat-keep"), filepath.Join(root, "hat-tmp")} {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("dir %s mode: %v %v", d, err, fi)
		}
	}
	b, _ := os.ReadFile(filepath.Join(root, "hat-tmp", ProfileMarkerName))
	for _, want := range []string{`"hat":"tmp"`, `"class":"throwaway"`, `"kind":"profile"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("profile marker %q lacks %s", b, want)
		}
	}
	keep, tmp := filepath.Join(root, "hat-keep", "p"), filepath.Join(root, "hat-tmp", "p")
	plantFile(t, keep)
	plantFile(t, tmp)
	for _, h := range [][2]string{{"keep", "durable"}, {"tmp", "throwaway"}} {
		if err := launchManaged(t, root, h[0], h[1]); err != nil {
			t.Fatalf("second launch %v: %v", h, err)
		}
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("throwaway planted file survived the second launch: %v", err)
	}
	survives(t, keep, "durable hat")
	if _, err := os.Stat(filepath.Join(root, "hat-tmp", ProfileMarkerName)); err != nil {
		t.Errorf("throwaway profile lost its marker after relaunch: %v", err)
	}
	// Reaper with a managed root purges only the owned, idle throwaway profile.
	plantFile(t, tmp)
	cfg := Config{Configured: true, ManagedRoot: root, InstallationID: testInstallationID, Hats: []Hat{
		{Name: "keep", Durability: "durable", ProfileDir: filepath.Join(root, "hat-keep")},
		{Name: "tmp", Durability: "throwaway", ProfileDir: filepath.Join(root, "hat-tmp")}}}
	if got := ReapThrowaway(cfg, Deps{}, func(string) bool { return false }); len(got) != 1 {
		t.Errorf("reaper purged %v, want exactly the throwaway profile", got)
	}
	survives(t, keep, "durable hat after reap")
}

// A hat whose class changed from durable to throwaway is not deleted.
func TestLaunch_ClassChangeNeverDeletes(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if err := launchManaged(t, root, "h", "durable"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "hat-h", "cookies")
	plantFile(t, p)
	if err := launchManaged(t, root, "h", "throwaway"); err == nil {
		t.Errorf("Launch converted a durable profile to throwaway and deleted it")
	}
	survives(t, p, "durable converted to throwaway")
	if err := launchManaged(t, root, "h", "Durable"); err == nil {
		t.Errorf("unknown class accepted")
	}
}

// Identity table for roots: system directories, spelled several ways.
func TestValidateManagedRoot_SystemDirsByIdentity(t *testing.T) {
	home := tempHome(t)
	for _, r := range []string{"/", "/Users", "/Volumes", "/private", "/tmp", "/private/tmp", "/var", "/private/var",
		"/Library", "/Applications", "/System", "/usr", "/opt", "/etc", "/bin", "/sbin", "/cores", "/dev",
		"/users", "/TMP", "/library", usersDir + "/Shared"} {
		if _, err := os.Stat(r); err != nil {
			continue // not present on this machine (or not spelled this way on a case-sensitive volume)
		}
		if err := ValidateManagedRoot(r, home); err == nil {
			t.Errorf("ValidateManagedRoot(%q) accepted a system directory", r)
		}
	}
	// A symlink to a system directory is refused by identity too.
	base, _ := filepath.EvalSymlinks(t.TempDir())
	l := filepath.Join(base, "sys", "usr")
	if err := os.MkdirAll(filepath.Dir(l), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr", l); err != nil {
		t.Fatal(err)
	}
	if err := ValidateManagedRoot(l, home); err == nil {
		t.Errorf("symlink to /usr accepted")
	}
	// Home, its parent, its ancestors, and standard home folders.
	for _, r := range []string{home, filepath.Dir(home), filepath.Join(home, "Library"), filepath.Join(home, "Documents")} {
		_ = os.MkdirAll(r, 0o700)
		if err := ValidateManagedRoot(r, home); err == nil {
			t.Errorf("ValidateManagedRoot(%q) accepted", r)
		}
	}
	if err := ValidateManagedRoot(filepath.Join(home, "x", "profiles"), home); err != nil {
		t.Errorf("a fresh dedicated directory was refused: %v", err)
	}
}

func TestManagedRootState(t *testing.T) {
	tempHome(t)
	b, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(b, "r", "p")
	if st, _ := ManagedRootState(root, testOwner); st != RootAbsent {
		t.Errorf("absent: %s", st)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if st, _ := ManagedRootState(root, testOwner); st != RootEmpty {
		t.Errorf("empty: %s", st)
	}
	plantFile(t, filepath.Join(root, "x"))
	if st, _ := ManagedRootState(root, testOwner); st != RootUnmarked {
		t.Errorf("unmarked: %s", st)
	}
	markRoot(t, root)
	if st, _ := ManagedRootState(root, testOwner); st != RootMarked {
		t.Errorf("marked: %s", st)
	}
	// A marker that is a symlink is not a marker.
	r2 := filepath.Join(b, "r2", "p")
	plantFile(t, filepath.Join(r2, "x"))
	if err := os.Symlink(filepath.Join(root, RootMarkerName), filepath.Join(r2, RootMarkerName)); err != nil {
		t.Fatal(err)
	}
	if st, _ := ManagedRootState(r2, testOwner); st != RootUnmarked {
		t.Errorf("symlinked marker accepted: %s", st)
	}
	_ = fs.ErrNotExist
}
