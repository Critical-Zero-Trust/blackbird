package browser

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var allFlushScopes = []FlushScope{FlushFull, FlushCookies, FlushLogins, FlushCache, FlushHistory}

// treeHash hashes every path, type, permission, symlink target and file content
// under root, without following links.
func treeHash(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		line := rel + "|" + fi.Mode().String()
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			tgt, err := os.Readlink(p)
			if err != nil {
				return err
			}
			line += "|" + tgt
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			line += "|" + hex.EncodeToString(sum[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatalf("treeHash %s: %v", root, err)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// plantChrome writes, under dir, a tree holding at least one file every scope deletes.
func plantChrome(t *testing.T, dir string) {
	t.Helper()
	d := filepath.Join(dir, "Default")
	for _, f := range []string{
		"Preferences", "Cookies", "Cookies-journal", "Network/Cookies", "Network/Cookies-journal",
		"Login Data", "Login Data-journal", "Login Data For Account", "Login Data For Account-journal",
		"Cache/data", "Code Cache/data", "GPUCache/data", "History", "Visited Links", "Top Sites",
	} {
		plantFile(t, filepath.Join(d, filepath.FromSlash(f)))
	}
	plantFile(t, filepath.Join(dir, "Local State"))
}

func resolvedTemp(t *testing.T) string {
	t.Helper()
	b, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// plantMarker writes a marker file of the given name directly (as another tool would).
func plantMarker(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"tool":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// (1) path guard: nothing is removed, for every scope.
func TestFlushProfile_PathGuard_RefusesAndLeavesTreeUnchanged(t *testing.T) {
	base := resolvedTemp(t)
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	plantChrome(t, home)
	plantChrome(t, filepath.Join(base, "other", "g"))
	plantChrome(t, filepath.Join(base, "rel", "legacy-browser", "g"))
	link := filepath.Join(base, "legacy-browser", "link")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)

	cases := map[string]string{
		"home":             home,
		"above home":       base,
		"dot":              ".",
		"empty":            "",
		"relative":         "rel/legacy-browser/g",
		"outside tree":     filepath.Join(base, "other", "g"),
		"link into home":   link,
		"dotdot into home": filepath.Join(base, "legacy-browser", "..", "home"),
	}
	for name, dir := range cases {
		for _, scope := range allFlushScopes {
			before := treeHash(t, base)
			if err := FlushProfile(dir, scope); err == nil {
				t.Errorf("%s/%s: FlushProfile(%q) = nil, want a refusal", name, scope, dir)
			}
			if after := treeHash(t, base); after != before {
				t.Errorf("%s/%s: tree changed by a refused flush", name, scope)
			}
		}
	}
}

// (1c) an empty value is refused; an absolute in-tree absent folder is a no-op.
func TestFlushProfile_EmptyRefusedAbsentInTreeNoop(t *testing.T) {
	base := resolvedTemp(t)
	t.Setenv("HOME", filepath.Join(base, "home"))
	if err := FlushProfile("", FlushFull); err == nil {
		t.Fatal("empty profile dir must be refused")
	}
	absent := filepath.Join(base, "legacy-browser", "absent")
	for _, scope := range allFlushScopes {
		if err := FlushProfile(absent, scope); err != nil {
			t.Errorf("%s: absent in-tree folder must be a no-op: %v", scope, err)
		}
	}
	if fileExists(absent) {
		t.Error("a no-op flush must not create the folder")
	}
}

// (2) ownership markers: at, above and below the folder.
func TestFlushProfile_Markers_RefuseAndLeaveTreeUnchanged(t *testing.T) {
	cases := map[string]func(base string) string{
		"marked root": func(base string) string {
			root := filepath.Join(base, "legacy-browser")
			plantMarker(t, root, RootMarkerName)
			d := filepath.Join(root, "g")
			plantChrome(t, d)
			return d
		},
		"marked hat-x folder": func(base string) string {
			d := filepath.Join(base, "legacy-browser", "hat-x")
			plantChrome(t, d)
			plantMarker(t, d, ProfileMarkerName)
			return d
		},
		"marker below": func(base string) string {
			d := filepath.Join(base, "legacy-browser", "g")
			plantChrome(t, d)
			plantMarker(t, filepath.Join(d, "nested", "hat-y"), ProfileMarkerName)
			return d
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			base := resolvedTemp(t)
			t.Setenv("HOME", filepath.Join(base, "home"))
			dir := build(base)
			for _, scope := range allFlushScopes {
				before := treeHash(t, base)
				if err := FlushProfile(dir, scope); err == nil {
					t.Errorf("%s: flush of a marked folder must be refused", scope)
				}
				if treeHash(t, base) != before {
					t.Errorf("%s: tree changed", scope)
				}
			}
		})
	}
}

// (5) negative controls: an unmarked in-tree folder is flushed as before.
func TestFlushProfile_UnmarkedInTree_FlushedAsToday(t *testing.T) {
	base := resolvedTemp(t)
	t.Setenv("HOME", filepath.Join(base, "home"))
	dir := filepath.Join(base, "legacy-browser", "g")

	plantChrome(t, dir)
	if err := FlushProfile(dir, FlushFull); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("full flush must recreate the folder at 0700: %v %v", fi, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("full flush left %d entries", len(entries))
	}

	plantChrome(t, dir)
	if err := FlushProfile(dir, FlushCookies); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"Cookies", "Cookies-journal", "Network/Cookies", "Network/Cookies-journal"} {
		if fileExists(filepath.Join(dir, "Default", filepath.FromSlash(gone))) {
			t.Errorf("%s should be removed by the cookies scope", gone)
		}
	}
	for _, kept := range []string{"Preferences", "Login Data", "History", "Cache/data"} {
		if !fileExists(filepath.Join(dir, "Default", filepath.FromSlash(kept))) {
			t.Errorf("%s must survive the cookies scope", kept)
		}
	}
}

// (1b) a selective scope never follows a link inside the profile.
func TestFlushProfile_SelectiveScopes_RefuseLinkedDefault(t *testing.T) {
	for _, scope := range []FlushScope{FlushCookies, FlushLogins, FlushCache, FlushHistory} {
		for _, linkNetwork := range []bool{false, true} {
			if linkNetwork && scope != FlushCookies {
				continue
			}
			base := resolvedTemp(t)
			t.Setenv("HOME", filepath.Join(base, "home"))
			victim := filepath.Join(base, "victim")
			plantChrome(t, victim) // victim/Default/... holds every file the scope deletes
			dir := filepath.Join(base, "legacy-browser", "g")
			if linkNetwork {
				plantFile(t, filepath.Join(dir, "Default", "Preferences"))
				if err := os.Symlink(filepath.Join(victim, "Default", "Network"), filepath.Join(dir, "Default", "Network")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(victim, "Default"), filepath.Join(dir, "Default")); err != nil {
					t.Fatal(err)
				}
			}
			before := treeHash(t, victim)
			if err := FlushProfile(dir, scope); err == nil {
				t.Errorf("%s (network=%v): linked Default must be refused", scope, linkNetwork)
			}
			if treeHash(t, victim) != before {
				t.Errorf("%s (network=%v): victim changed", scope, linkNetwork)
			}
		}
	}
	// negative control: a real folder is flushed.
	base := resolvedTemp(t)
	t.Setenv("HOME", filepath.Join(base, "home"))
	dir := filepath.Join(base, "legacy-browser", "g")
	plantChrome(t, dir)
	if err := FlushProfile(dir, FlushLogins); err != nil {
		t.Fatal(err)
	}
	if fileExists(filepath.Join(dir, "Default", "Login Data")) || fileExists(filepath.Join(dir, "Default", "Login Data For Account-journal")) {
		t.Error("real folder: login files must be removed")
	}
}

// (3) marker path.
func TestFlushProfileIn_Guard(t *testing.T) {
	noProcesses(t)
	tempHome(t)
	base, root := mkRootTree(t, "durable1", "bare")
	markRoot(t, root)
	markProfile(t, root, "durable1", "durable")
	owned := filepath.Join(root, "hat-durable1")
	plantChrome(t, owned)
	markerBytes := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	rootMarker := markerBytes(filepath.Join(root, RootMarkerName))
	profMarker := markerBytes(filepath.Join(owned, ProfileMarkerName))

	outside := filepath.Join(base, "outside")
	plantChrome(t, outside)
	unmarked := filepath.Join(root, "hat-bare")
	plantChrome(t, unmarked)
	other := filepath.Join(root, "hat-other")
	plantChrome(t, other)
	markProfile(t, root, "other", "throwaway")
	if err := os.WriteFile(filepath.Join(other, ProfileMarkerName), []byte(`{"tool":"someone-else"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, dir := range map[string]string{
		"outside the root": outside,
		"the root itself":  root,
		"unmarked in root": unmarked,
		"foreign marker":   other,
		"absent in root":   filepath.Join(root, "hat-absent"),
		"dotdot":           root + "/hat-durable1/../hat-bare",
	} {
		for _, scope := range allFlushScopes {
			before := treeHash(t, base)
			if err := FlushProfileIn(dir, root, scope, testOwner); err == nil {
				t.Errorf("%s/%s: FlushProfileIn must refuse", name, scope)
			}
			if treeHash(t, base) != before {
				t.Errorf("%s/%s: tree changed", name, scope)
			}
		}
	}
	if err := FlushProfileIn(owned, "", FlushFull, testOwner); err == nil {
		t.Error("an empty root must be refused on the marker path")
	}
	if err := FlushProfileIn(owned, root, "bogus", testOwner); err == nil {
		t.Error("unknown scope must be refused")
	}

	// negative control: own marker inside the marked root is flushed; markers survive.
	if err := FlushProfileIn(owned, root, FlushCookies, testOwner); err != nil {
		t.Fatalf("cookies scope on own marked profile: %v", err)
	}
	if fileExists(filepath.Join(owned, "Default", "Cookies")) || !fileExists(filepath.Join(owned, "Default", "Login Data")) {
		t.Error("cookies scope removed the wrong files")
	}
	if err := FlushProfileIn(owned, root, FlushFull, testOwner); err != nil {
		t.Fatalf("full on own marked profile: %v", err)
	}
	entries, _ := os.ReadDir(owned)
	if len(entries) != 1 || entries[0].Name() != ProfileMarkerName {
		t.Errorf("full flush must leave only the profile marker, got %v", entries)
	}
	if !bytes.Equal(markerBytes(filepath.Join(owned, ProfileMarkerName)), profMarker) ||
		!bytes.Equal(markerBytes(filepath.Join(root, RootMarkerName)), rootMarker) {
		t.Error("marker files must survive byte for byte")
	}
}

func TestFlushProfileIn_RefusesLinkedDefaultAndNestedMarker(t *testing.T) {
	tempHome(t)
	base, root := mkRootTree(t)
	markRoot(t, root)
	markProfile(t, root, "d", "durable")
	owned := filepath.Join(root, "hat-d")
	victim := filepath.Join(base, "victim")
	plantChrome(t, victim)
	if err := os.Symlink(filepath.Join(victim, "Default"), filepath.Join(owned, "Default")); err != nil {
		t.Fatal(err)
	}
	before := treeHash(t, victim)
	for _, scope := range []FlushScope{FlushCookies, FlushLogins, FlushCache, FlushHistory} {
		if err := FlushProfileIn(owned, root, scope, testOwner); err == nil {
			t.Errorf("%s: linked Default must be refused on the marker path", scope)
		}
	}
	if treeHash(t, victim) != before {
		t.Error("victim changed")
	}

	if err := os.Remove(filepath.Join(owned, "Default")); err != nil {
		t.Fatal(err)
	}
	plantChrome(t, owned)
	plantMarker(t, filepath.Join(owned, "nested", "hat-z"), ProfileMarkerName)
	pb := treeHash(t, owned)
	if err := FlushProfileIn(owned, root, FlushFull, testOwner); err == nil {
		t.Error("full flush with a nested marker must be refused")
	}
	if treeHash(t, owned) != pb {
		t.Error("tree changed by a refused full flush")
	}
}
