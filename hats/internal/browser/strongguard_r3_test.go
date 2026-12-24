package browser

import (
	"os"
	"path/filepath"
	"testing"
)

func r3Base(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	hb := filepath.Join(base, "Library", "Alt", "legacy-browser")
	if err := os.MkdirAll(filepath.Dir(hb), 0o700); err != nil {
		t.Fatal(err)
	}
	return base, hb
}

// A link is an existing component whether or not its target exists: a dangling link in
// a group's path, or in the root's path, refuses the root, whichever way it points.
func TestStrongGuardRoot_DanglingLinkRefusesRoot(t *testing.T) {
	own := Owner{ID: testInstallationID}
	for _, rel := range []bool{false, true} {
		base, hb := r3Base(t)
		target := filepath.Join(base, "Library", "Ext", "hb")
		dest := target
		if rel {
			dest = filepath.Join("..", "Ext", "hb")
		}
		if err := os.Symlink(dest, hb); err != nil { // dangling: Ext does not exist
			t.Fatal(err)
		}
		keep := Hat{Name: "keep", Durability: "throwaway", ProfileDir: filepath.Join(hb, "keep")}
		for name, root := range map[string]string{
			"root at the target":          target,
			"root inside the future dir":  filepath.Join(target, "keep", "r"),
			"root beside, under the link": filepath.Join(hb, "r"),
		} {
			h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
			if got := StrongGuardRoot(root, own, h, []Hat{h, keep}); got != "" {
				t.Errorf("rel=%v %s: root %q accepted beside a group behind a dangling link", rel, name, root)
			}
		}
		// the group's folder itself is the dangling link
		link := filepath.Join(base, "Library", "Alt", "keeplink")
		if err := os.Symlink(filepath.Join(base, "Library", "Ext2", "k"), link); err != nil {
			t.Fatal(err)
		}
		k2 := Hat{Name: "k2", Durability: "throwaway", ProfileDir: link}
		root := filepath.Join(base, "Library", "Ext2")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
		if got := StrongGuardRoot(root, own, h, []Hat{h, k2}); got != "" {
			t.Errorf("rel=%v: root holding the target of a dangling group folder accepted", rel)
		}
	}
}

// A dangling link in the root's own path refuses it, even with no other group nearby.
func TestStrongGuardRoot_DanglingLinkInRootPathRefuses(t *testing.T) {
	base, _ := r3Base(t)
	link := filepath.Join(base, "Library", "rootlink")
	if err := os.Symlink(filepath.Join(base, "Library", "Nowhere"), link); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(link, "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	other := Hat{Name: "o", Durability: "durable", ProfileDir: filepath.Join(base, "Library", "other", "o")}
	if got := StrongGuardRoot(root, Owner{ID: testInstallationID}, h, []Hat{h, other}); got != "" {
		t.Errorf("root behind a dangling link accepted: %q", got)
	}
	if got := StrongGuardRoot(root, Owner{ID: testInstallationID}, h, []Hat{h}); got != "" {
		t.Errorf("root behind a dangling link accepted with no other group: %q", got)
	}
	if !pathsNest(root, other.ProfileDir) {
		t.Error("pathsNest accepted a root behind a dangling link")
	}
}

// Control: the same links with their targets in place give the answers identity gives.
func TestStrongGuardRoot_LinkWithTargetKeepsIdentityAnswers(t *testing.T) {
	base, hb := r3Base(t)
	target := filepath.Join(base, "Library", "Ext", "hb")
	if err := os.MkdirAll(filepath.Join(target, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, hb); err != nil {
		t.Fatal(err)
	}
	own := Owner{ID: testInstallationID}
	keep := Hat{Name: "keep", Durability: "throwaway", ProfileDir: filepath.Join(hb, "keep")}
	root := filepath.Join(target, "keep", "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	if got := StrongGuardRoot(root, own, h, []Hat{h, keep}); got != "" {
		t.Error("root inside an existing folder reached through a link accepted")
	}
	elsewhere := filepath.Join(base, "Library", "Elsewhere", "r")
	h = Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(elsewhere, "hat-fresh")}
	if got := StrongGuardRoot(elsewhere, own, h, []Hat{h, keep}); got != elsewhere {
		t.Errorf("control: got %q, want the root", got)
	}
}

// A group with an empty profile_dir has no folder: it is skipped, and does not make
// every root look nested (Clean("") is "." which would anchor at "/").
func TestStrongGuardRoot_EmptyProfileDirGroupIsSkipped(t *testing.T) {
	base, _ := r3Base(t)
	root := filepath.Join(base, "Library", "Elsewhere", "r")
	h := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	empty := Hat{Name: "none", Durability: "throwaway"}
	if got := StrongGuardRoot(root, Owner{ID: testInstallationID}, h, []Hat{empty, h}); got != root {
		t.Errorf("got %q, want the root: a group without a profile_dir must be skipped", got)
	}
}
