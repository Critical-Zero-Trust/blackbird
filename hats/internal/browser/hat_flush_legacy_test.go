package browser

// The per-hat guard: the legacy answers stay as they were (profileInUse,
// flushSelective), and the marker flush's new decisions are pinned. Temp
// directories only; no process table is read (psCommandLines is replaced).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noProcesses makes the process table empty for the test and restores it after.
func noProcesses(t *testing.T) {
	t.Helper()
	old := psCommandLines
	psCommandLines = func() (string, error) { return "", nil }
	t.Cleanup(func() { psCommandLines = old })
}

// profileInUse, which launch, purge and reap call for every hat, matches by text only:
// a link to the folder is not a match, a value followed by a URL still is.
func TestProfileInUse_TextOnly(t *testing.T) {
	b := resolvedTemp(t)
	dir := filepath.Join(b, "group-scratch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(b, "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })

	psCommandLines = func() (string, error) { return "/x/Chrome --user-data-dir=" + link + " --no-first-run\n", nil }
	if profileInUse(dir) {
		t.Error("profileInUse matched a link to the folder; it matches by text only")
	}
	if !profileHeldByAlias(dir) {
		t.Error("control: profileHeldByAlias missed a link to the folder")
	}
	psCommandLines = func() (string, error) {
		return "/x/Google Chrome --user-data-dir=" + dir + " https://example.invalid/\n", nil
	}
	if !profileInUse(dir) {
		t.Error("a value followed by a URL is not reported in use by text")
	}
}

// A relative value is not resolved against this process's folder.
func TestProfileHeldByAlias_RelativeValueIgnored(t *testing.T) {
	b := resolvedTemp(t)
	dir := filepath.Join(b, "hat-g")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(b)
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	psCommandLines = func() (string, error) { return "/x/Chrome --user-data-dir=hat-g --no-first-run\n", nil }
	if profileHeldByAlias(dir) {
		t.Error("a relative --user-data-dir was resolved against this process's folder")
	}
}

// The legacy FlushProfile keeps its answers where Default/Network or Default is a
// file: cookies still removes Default/Cookies and its journal before the error.
func TestFlushProfile_LegacySelectiveUnchanged(t *testing.T) {
	tempHome(t)
	dir := filepath.Join(resolvedTemp(t), "legacy-browser", "group")
	plantChrome(t, dir)
	plantFile(t, filepath.Join(dir, "Default", "Cookies"))
	plantFile(t, filepath.Join(dir, "Default", "Cookies-journal"))
	if err := os.RemoveAll(filepath.Join(dir, "Default", "Network")); err != nil {
		t.Fatal(err)
	}
	plantFile(t, filepath.Join(dir, "Default", "Network"))
	err := FlushProfile(dir, FlushCookies)
	if err == nil || !strings.Contains(err.Error(), "remove") {
		t.Errorf("want the legacy remove error, got %v", err)
	}
	if fileExists(filepath.Join(dir, "Default", "Cookies")) || fileExists(filepath.Join(dir, "Default", "Cookies-journal")) {
		t.Error("the legacy flush no longer removes Default/Cookies before it errors")
	}
}

func TestFlushHat_AbsentOnlyForNotExist(t *testing.T) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	long := strings.Repeat("n", 300)
	h := Hat{Name: long, Durability: "durable", ProfileDir: filepath.Join(f.newRoot, "hat-"+long), ManagedRoot: f.newRoot}
	if err := FlushHat(f.cfg, h, FlushFull); err == nil {
		t.Error("an Lstat error other than not-exist was reported as an absent folder")
	}
}

func TestFlushHat_AbsentExactName(t *testing.T) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	for name, dir := range map[string]string{
		"dot-dot spelling":   f.newRoot + "/nope/../hat-g",
		"another hat's name": filepath.Join(f.newRoot, "hat-other"),
	} {
		h := Hat{Name: "g", Durability: "durable", ProfileDir: dir, ManagedRoot: f.newRoot}
		if err := FlushHat(f.cfg, h, FlushFull); err == nil {
			t.Errorf("%s: success reported for a path that is not <root>/hat-g", name)
		}
	}
}

// The nested-marker scan reads the folder the handle holds: a nested profiles root
// inside g, a clean owned copy shown by name during the checks.
func TestFlushHat_NestedScanThroughHandle(t *testing.T) {
	t.Cleanup(func() { flushAfterOpen = func() {}; flushAfterChecks = func() {} })
	f, h := markedHat(t, "durable")
	nested := filepath.Join(h.ProfileDir, "deep", "inner")
	markRoot(t, nested)
	plantFile(t, filepath.Join(nested, "hat-x", "data"))
	before := treeHash(t, nested)
	mk, err := os.ReadFile(filepath.Join(h.ProfileDir, ProfileMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	clean := h.ProfileDir + ".clean"
	if err := os.MkdirAll(clean, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clean, ProfileMarkerName), mk, 0o600); err != nil {
		t.Fatal(err)
	}
	flushAfterOpen = func() {
		os.Rename(h.ProfileDir, h.ProfileDir+".aside")
		os.Rename(clean, h.ProfileDir)
	}
	flushAfterChecks = func() {
		os.Rename(h.ProfileDir, clean)
		os.Rename(h.ProfileDir+".aside", h.ProfileDir)
	}
	err = FlushHat(f.cfg, h, FlushFull)
	if _, e := os.Lstat(h.ProfileDir + ".aside"); e == nil {
		flushAfterChecks()
	}
	flushAfterOpen, flushAfterChecks = func() {}, func() {}
	if err == nil || !fileExists(nested) || treeHash(t, nested) != before {
		t.Errorf("the nested scan did not read the held folder (err %v)", err)
	}
}

// A folder that is not <root>/hat-g but carries g's own marker is refused.
func TestFlushHat_LocationCheckWithOwnMarkerElsewhere(t *testing.T) {
	f, h := markedHat(t, "durable")
	mk, err := os.ReadFile(filepath.Join(h.ProfileDir, ProfileMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.newRoot, "hat-other")
	plantChrome(t, other)
	if err := os.WriteFile(filepath.Join(other, ProfileMarkerName), mk, 0o600); err != nil {
		t.Fatal(err)
	}
	before := treeHash(t, other)
	h2 := h
	h2.ProfileDir = other
	if err := FlushHat(f.cfg, h2, FlushFull); err == nil || treeHash(t, other) != before {
		t.Errorf("a folder other than <root>/hat-g carrying g's marker was flushed (err %v)", err)
	}
}
