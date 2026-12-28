package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlainGroupName(t *testing.T) {
	for name, want := range map[string]bool{
		"work": true, "a.b": true, "": false, ".": false, "..": false,
		"x/..": false, "x/../..": false, "a/b": false, "/": false,
		".x": false, `a\b`: false, "a\x00b": false,
	} {
		if got := PlainGroupName(name); got != want {
			t.Errorf("PlainGroupName(%q) = %v, want %v", name, got, want)
		}
	}
}

// A group whose name is not one plain path component is never skipped because joined
// text happens to equal its folder: it is judged by identity, so a root that is, or lies
// inside, its existing folder is refused.
func TestStrongGuardRoot_NonPlainNameIsNotSkippedByText(t *testing.T) {
	own := Owner{ID: testInstallationID}
	base, _ := r3Base(t)
	parent := filepath.Join(base, "Library", "Alt", "oo")
	if err := os.MkdirAll(filepath.Join(parent, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "Default", "Cookies"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, root string }{
		{"x/../..", filepath.Join(parent, "r")},         // folder holds the root
		{"x/..", parent},                                // hat-x/.. joins to the root itself
		{"x/../../..", filepath.Join(parent, "a", "r")}, // folder holds the root, two deep
	}
	for _, c := range cases {
		old := Hat{Name: c.name, Durability: "throwaway", ProfileDir: parent}
		if c.name == "x/.." {
			old.ProfileDir = c.root
		}
		fresh := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(c.root, "hat-fresh")}
		if got := StrongGuardRoot(c.root, own, fresh, []Hat{fresh, old}); got != "" {
			t.Errorf("group %q: root %q accepted inside its existing folder", c.name, c.root)
		}
		// the odd-named group itself is never put on markers
		if got := StrongGuardRoot(c.root, own, old, []Hat{old}); got != "" {
			t.Errorf("group %q selected for markers", c.name)
		}
		if got := StrongGuardRoot(c.root, own, old, nil); got != "" {
			t.Errorf("group %q selected for markers when absent from the list", c.name)
		}
	}
	// control: a plain-named group at <root>/hat-<name> is still skipped and selected
	root := filepath.Join(base, "Library", "Ext", "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	if got := StrongGuardRoot(root, own, h, []Hat{h}); got != root {
		t.Errorf("control: plain group not selected: %q", got)
	}
}

// StrongGuardRootUsable refuses a root the rule cannot examine, in the root's own path
// and in any other group's path, and accepts one that merely overlaps (count 0, not error).
func TestStrongGuardRootUsable(t *testing.T) {
	own := Owner{ID: testInstallationID}
	base, hb := r3Base(t)
	root := filepath.Join(base, "Library", "Ext", "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}

	if _, ok := StrongGuardRootUsable(root, own, []Hat{h}); !ok {
		t.Fatal("plain root refused")
	}
	// overlap with an existing folder is usable
	if err := os.MkdirAll(filepath.Join(hb, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	keep := Hat{Name: "keep", Durability: "throwaway", ProfileDir: filepath.Join(hb, "keep")}
	if _, ok := StrongGuardRootUsable(filepath.Join(hb, "keep", "r"), own, []Hat{keep}); !ok {
		t.Error("overlapping root refused as unusable; it must count 0, not error")
	}
	if _, ok := StrongGuardRootUsable("", own, []Hat{h}); ok {
		t.Error("empty root usable")
	}
	if _, ok := StrongGuardRootUsable("rel/root", own, []Hat{h}); ok {
		t.Error("relative root usable")
	}
	if _, ok := StrongGuardRootUsable("/", own, []Hat{h}); ok {
		t.Error(`"/" usable`)
	}

	// the root's own path behind a dangling link
	rl := filepath.Join(base, "Library", "rootlink")
	if err := os.Symlink(filepath.Join(base, "Library", "Nowhere"), rl); err != nil {
		t.Fatal(err)
	}
	if _, ok := StrongGuardRootUsable(filepath.Join(rl, "r"), own, []Hat{h}); ok {
		t.Error("root behind a dangling link usable")
	}
	// another group's path behind a dangling link
	dl := filepath.Join(base, "Library", "Alt", "dang")
	if err := os.Symlink(filepath.Join(base, "Library", "Gone"), dl); err != nil {
		t.Fatal(err)
	}
	other := Hat{Name: "o", Durability: "throwaway", ProfileDir: filepath.Join(dl, "o")}
	if _, ok := StrongGuardRootUsable(root, own, []Hat{h, other}); ok {
		t.Error("another group behind a dangling link: root usable")
	}
	// another group's path through a regular file
	f := filepath.Join(base, "Library", "Alt", "afile")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	other = Hat{Name: "o", Durability: "throwaway", ProfileDir: filepath.Join(f, "o")}
	if _, ok := StrongGuardRootUsable(root, own, []Hat{h, other}); ok {
		t.Error("another group through a regular file: root usable")
	}
}

// Each half of the examination decides alone: pathAnchors refuses a path it cannot
// examine, and resolveExisting refuses a dangling link that pathAnchors alone would treat
// as a missing tail.
func TestExaminationHalvesDecideAlone(t *testing.T) {
	base, _ := r3Base(t)
	if _, ok := pathAnchors("rel/path"); ok {
		t.Error("pathAnchors accepted a relative path")
	}
	f := filepath.Join(base, "afile")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := pathAnchors(filepath.Join(f, "x")); ok {
		t.Error("pathAnchors accepted a path through a regular file")
	}
	dl := filepath.Join(base, "dang")
	if err := os.Symlink(filepath.Join(base, "gone"), dl); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveExisting(filepath.Join(dl, "x")); ok {
		t.Error("resolveExisting accepted a path behind a dangling link")
	}
}

// The longer purge refusal text is true only for a folder under the legacy folder; any
// other folder, in a configured root's layout or not, gets the historical text.
func TestPurgeRefusalText_LongerOnlyUnderLegacyFolder(t *testing.T) {
	base, _ := r3Base(t)
	outside := filepath.Join(base, "Library", "Application Support", "blackbird", "hats", "profiles", "hat-tw")
	inside := filepath.Join(base, "Library", "Application Support", "legacy-folder", "hatsroot", "hat-tw")
	for _, d := range []string{outside, inside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, ProfileMarkerName), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const folder = "legacy-folder"
	err := purgeThrowawayProfileFolderText(outside, "", Owner{ID: testInstallationID}, folder, true)
	want := "refusing to purge unsafe profile_dir \"" + outside + "\" — must be a path under a legacy-folder managed-profile parent"
	if err == nil || err.Error() != want {
		t.Errorf("outside the legacy folder: %v\nwant %q", err, want)
	}
	err = purgeThrowawayProfileFolderText(inside, "", Owner{ID: testInstallationID}, folder, true)
	if err == nil || !strings.Contains(err.Error(), "another purge safety check failed") {
		t.Errorf("inside the legacy folder: %v", err)
	}
}
