package browser

import (
	"os"
	"path/filepath"
	"testing"
)

// The nest check is decided by file identity wherever a folder exists. Where the tail of
// a path does not exist yet, the volume alone knows which spellings are one name
// (normalisation, full case folding), so no name is compared and two paths that both
// continue below the same lowest existing ancestor are refused.
func TestPathsNest_AbsentTailsAreNeverComparedByText(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hb := filepath.Join(base, "legacy-browser")
	if err := os.MkdirAll(filepath.Join(hb, "exists", "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	const (
		nfc = "caf\u00e9"
		nfd = "cafe\u0301"
	)
	for _, c := range []struct {
		name string
		a, b string // a: the root; b: a group's folder
		want bool
	}{
		{"NFD root holds an absent NFC folder", filepath.Join(hb, nfd, "r"), filepath.Join(hb, nfc), true},
		{"NFC folder, NFD root, absent (reverse)", filepath.Join(hb, nfc), filepath.Join(hb, nfd, "r"), true},
		{"folder inside an absent NFD root", filepath.Join(hb, nfd), filepath.Join(hb, nfc, "inner"), true},
		{"sharp s against SS, absent", filepath.Join(hb, "STRASSE", "r"), filepath.Join(hb, "stra\u00dfe"), true},
		{"folder inside a sharp-s root, absent", filepath.Join(hb, "STRASSE"), filepath.Join(hb, "stra\u00dfe", "inner"), true},
		{"final sigma against sigma, absent", filepath.Join(hb, "a\u03c3", "r"), filepath.Join(hb, "a\u03c2"), true},
		{"ASCII case, absent", filepath.Join(hb, "LATER", "r"), filepath.Join(hb, "later"), true},
		{"identical spelling, absent", filepath.Join(hb, "later", "r"), filepath.Join(hb, "later"), true},
		// controls: existing folders are decided by identity alone
		{"existing folder, root inside it", filepath.Join(hb, "exists", "r"), filepath.Join(hb, "exists"), true},
		{"existing folder, root holds it", filepath.Join(hb, "exists"), filepath.Join(hb, "exists", "inner"), true},
		{"existing folder, root equals it", filepath.Join(hb, "exists", "inner"), filepath.Join(hb, "exists", "inner"), true},
		{"existing folder, a sibling root, absent", filepath.Join(hb, "private", "r"), filepath.Join(hb, "exists"), false},
		{"root below an existing folder, group folder absent beside it", filepath.Join(hb, "exists", "inner", "x"), filepath.Join(hb, "exists", "other"), false},
		{"existing group, distinct parents", filepath.Join(hb, "exists", "inner", "r"), filepath.Join(hb, "elsewhere"), false},
		// a documented, harmless refusal: both tails absent under one existing folder
		{"two absent siblings under one folder", filepath.Join(hb, "private"), filepath.Join(hb, "keep"), true},
	} {
		if got := pathsNest(c.a, c.b); got != c.want {
			t.Errorf("%s: pathsNest(%q, %q) = %v, want %v", c.name, c.a, c.b, got, c.want)
		}
	}
}

func TestPathsNest_FirmlinkAndNFDAbsent(t *testing.T) {
	if _, err := os.Stat("/System/Volumes/Data"); err != nil {
		t.Skip("no firmlink on this host")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hb := filepath.Join(base, "legacy-browser")
	if err := os.MkdirAll(hb, 0o700); err != nil {
		t.Fatal(err)
	}
	if !pathsNest("/System/Volumes/Data"+filepath.Join(hb, "cafe\u0301", "r"), filepath.Join(hb, "caf\u00e9")) {
		t.Error("a firmlink path with an NFD spelling of an absent folder was not refused")
	}
}

// A component that cannot be examined (permission denied) is refused, not skipped.
func TestPathsNest_UnexaminableComponentIsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(base, "locked")
	other := filepath.Join(base, "other")
	for _, d := range []string{filepath.Join(locked, "x"), other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	if !pathsNest(filepath.Join(locked, "x", "r"), other) {
		t.Error("a root under a folder that cannot be read was not refused")
	}
}

func TestStrongGuardRoot_AbsentLegacyFolderSpellingsAreRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	hb := filepath.Join(base, "Library", "Application Support", "legacy-browser")
	own := Owner{ID: testInstallationID}
	for _, p := range [][2]string{{"caf\u00e9", "cafe\u0301"}, {"stra\u00dfe", "STRASSE"}, {"a\u03c2", "a\u03c3"}, {"later", "LATER"}} {
		root := filepath.Join(hb, p[1], "r")
		h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
		keep := Hat{Name: "keep", Durability: "durable", ProfileDir: filepath.Join(hb, p[0])}
		if got := StrongGuardRoot(root, own, h, []Hat{h, keep}); got != "" {
			t.Errorf("root %q accepted beside the absent legacy folder %q", p[1], p[0])
		}
	}
	// control: a root that shares nothing with the legacy folder is accepted
	root := filepath.Join(base, "Library", "Application Support", "elsewhere", "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	keep := Hat{Name: "keep", Durability: "durable", ProfileDir: filepath.Join(hb, "keep")}
	if err := os.MkdirAll(filepath.Join(hb, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := StrongGuardRoot(root, own, h, []Hat{h, keep}); got != root {
		t.Errorf("control: got %q, want the root", got)
	}
}
