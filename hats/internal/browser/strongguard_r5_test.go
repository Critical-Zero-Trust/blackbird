package browser

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestRootMarkerR5(t *testing.T, root string) {
	t.Helper()
	body := `{"tool":"hats-managed","version":2,"installation":"` + testInstallationID + `","kind":"root"}` + "\n"
	if err := os.WriteFile(filepath.Join(root, RootMarkerName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// One name rule: profileLocation refuses exactly the names PlainGroupName
// refuses, so a group the rule selects is never one every launch then refuses.
func TestProfileLocationUsesPlainGroupName(t *testing.T) {
	own := Owner{ID: testInstallationID}
	base, _ := r3Base(t)
	root := filepath.Join(base, "Library", "Ext", "r")
	for _, name := range []string{".x", `a\b`, "a\x00b", "x/..", "", "work", "a.b"} {
		h := Hat{Name: name, Durability: "durable", ProfileDir: filepath.Join(root, "hat-"+name)}
		sel := StrongGuardRoot(root, own, h, []Hat{h}) != ""
		if sel != PlainGroupName(name) {
			t.Errorf("name %q: selected=%v, PlainGroupName=%v", name, sel, PlainGroupName(name))
		}
		if !PlainGroupName(name) {
			rh := &managedRoot{}
			if err := profileLocation(rh, h.ProfileDir, name); err == nil {
				t.Errorf("name %q: profileLocation accepted a name PlainGroupName refuses", name)
			}
		}
	}
}

// A dangling link at one group's own <root>/hat-<name> refuses that group only; every
// other group stays on markers (a group's own folder never moves the others).
func TestStrongGuardRoot_OwnDanglingLinkCostsThatGroupOnly(t *testing.T) {
	own := Owner{ID: testInstallationID}
	base, _ := r3Base(t)
	root := filepath.Join(base, "Library", "Ext", "r")
	old := Hat{Name: "old", Durability: "throwaway", ProfileDir: filepath.Join(root, "hat-old")}
	fresh := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
	all := []Hat{old, fresh}
	if got := StrongGuardRoot(root, own, fresh, all); got != root {
		t.Fatalf("control: fresh not selected before the link: %q", got)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "Library", "Gone"), old.ProfileDir); err != nil {
		t.Fatal(err)
	}
	// a root that carries this installation's marker is accepted although it holds a link
	if err := os.Remove(old.ProfileDir); err != nil {
		t.Fatal(err)
	}
	writeTestRootMarkerR5(t, root)
	if err := os.Symlink(filepath.Join(base, "Library", "Gone"), old.ProfileDir); err != nil {
		t.Fatal(err)
	}
	if got := StrongGuardRoot(root, own, fresh, all); got != root {
		t.Errorf("fresh lost its markers because another group's own folder is a dangling link: %q", got)
	}
	if got := StrongGuardRoot(root, own, old, all); got != "" {
		t.Errorf("the group whose own folder is a dangling link was selected: %q", got)
	}
	if _, ok := StrongGuardRootUsable(root, own, all); !ok {
		t.Error("root unusable because of one group's own dangling link")
	}
}

// What sits at one group's own <root>/hat-<name> costs that group only: a link that
// resolves (to an empty folder, or to the folder that holds the root), a regular file, and
// a name the package refuses (".x"). The other group stays on markers; the group itself is
// refused. (An earlier version judged a working link by identity, which moved every group to the
// legacy guard; a later change replaced that.)
func TestStrongGuardRoot_OwnFolderOddityCostsThatGroupOnly(t *testing.T) {
	own := Owner{ID: testInstallationID}
	for _, kind := range []string{"link-empty", "link-to-root-parent", "regular-file", "refused-name"} {
		t.Run(kind, func(t *testing.T) {
			base, _ := r3Base(t)
			parent := filepath.Join(base, "Library", "Alt", "oo")
			root := filepath.Join(parent, "r")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			writeTestRootMarkerR5(t, root)
			name := "x"
			at := filepath.Join(root, "hat-x")
			switch kind {
			case "link-empty":
				if err := os.MkdirAll(filepath.Join(base, "Empty"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(base, "Empty"), at); err != nil {
					t.Fatal(err)
				}
			case "link-to-root-parent":
				if err := os.Symlink(parent, at); err != nil {
					t.Fatal(err)
				}
			case "regular-file":
				if err := os.WriteFile(at, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "refused-name":
				name, at = ".x", filepath.Join(root, "hat-.x")
			}
			x := Hat{Name: name, Durability: "durable", ProfileDir: at}
			fresh := Hat{Name: "fresh", Durability: "durable", ProfileDir: filepath.Join(root, "hat-fresh")}
			all := []Hat{fresh, x}
			if got := StrongGuardRoot(root, own, fresh, all); got != root {
				t.Errorf("fresh lost its markers because another group's own folder is a %s: %q", kind, got)
			}
			if got := StrongGuardRoot(root, own, x, all); got != "" {
				t.Errorf("the group whose own folder is a %s was selected: %q", kind, got)
			}
		})
	}
}

// A group whose name holds a path separator is not a direct child of the root and is not
// skipped by text: it is judged by identity.
func TestStrongGuardRoot_SeparatorNameIsNotSkippedByText(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	for _, name := range []string{"a/b", `a\b`, "a\x00b", ""} {
		if skippedChild(root, Hat{Name: name, ProfileDir: filepath.Join(root, "hat-"+name)}) {
			t.Errorf("name %q skipped by text", name)
		}
	}
	for _, name := range []string{"a", ".x", "..", "a.b"} {
		if !skippedChild(root, Hat{Name: name, ProfileDir: filepath.Join(root, "hat-"+name)}) {
			t.Errorf("name %q not skipped", name)
		}
	}
}
