package browser

// The root check when something appears at an absent profiles root between the check's
// look and its last look: a folder another command made is accepted, a dangling
// symbolic link is still refused. Temporary folders only; no browser.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// inRootCheckWindow runs f once, at root, in the window before the root check's look at the name.
func inRootCheckWindow(t *testing.T, root string, f func()) {
	t.Helper()
	done := false
	onRootCheck(t, func(p string, pass, stage int) {
		if p == root && !done && pass == 0 && stage == rootCheckBeforeLook {
			done = true
			f()
		}
	})
}

// onRootCheck sets the root check seam to f for the rest of the test.
func onRootCheck(t *testing.T, f func(p string, pass, stage int)) {
	t.Helper()
	old := rootCheckSeam
	rootCheckSeam = f
	t.Cleanup(func() { rootCheckSeam = old })
}

// Another launch makes the root folder in the window: the check accepts it, and the
// launch opens the root.
func TestRootCheckWindow_FolderMadeMeanwhileAccepted(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	inRootCheckWindow(t, root, func() {
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if err := ValidateManagedRoot(root, home); err != nil {
		t.Fatalf("a folder made in the window was refused: %v", err)
	}
	// The same window in a launch: the root opens.
	root2 := filepath.Join(home, "profiles2")
	inRootCheckWindow(t, root2, func() {
		if err := os.Mkdir(root2, 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if err := launchOpen(root2); err != nil {
		t.Fatalf("a launch refused a folder made in the window: %v", err)
	}
}

// A dangling symbolic link planted at the root in the same window is still refused.
func TestRootCheckWindow_DanglingLinkMeanwhileRefused(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	inRootCheckWindow(t, root, func() {
		if err := os.Symlink(filepath.Join(home, "nowhere"), root); err != nil {
			t.Fatal(err)
		}
	})
	err := ValidateManagedRoot(root, home)
	if err == nil || !strings.Contains(err.Error(), "dangling symbolic link") {
		t.Fatalf("a dangling link planted in the window: err = %v", err)
	}
	// Control: a dangling link there from the start is refused the same way.
	os.Remove(root)
	if err := os.Symlink(filepath.Join(home, "nowhere"), root); err != nil {
		t.Fatal(err)
	}
	if err := ValidateManagedRoot(root, home); err == nil || !strings.Contains(err.Error(), "dangling symbolic link") {
		t.Fatalf("control: a dangling link at the root: err = %v", err)
	}
}

// A symbolic link planted at the root in the window is judged as one there from the start:
// a link to a folder is resolved and its target checked, and a link to a protected folder
// is refused. Before, either was reported as a dangling link.
func TestRootCheckWindow_LinkMeanwhileJudgedAsFromStart(t *testing.T) {
	home := tempHome(t)
	target := filepath.Join(home, "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, target string }{{"folder", target}, {"home", home}, {"slash", "/"}} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(home, "profiles-"+tc.name)
			inRootCheckWindow(t, root, func() {
				if err := os.Symlink(tc.target, root); err != nil {
					t.Fatal(err)
				}
			})
			errWindow := ValidateManagedRoot(root, home)
			errStart := ValidateManagedRoot(root, home) // the link is there from the start now
			if (errWindow == nil) != (errStart == nil) || (errWindow != nil && errWindow.Error() != errStart.Error()) {
				t.Fatalf("planted in the window: %v; there from the start: %v", errWindow, errStart)
			}
			if errWindow != nil && strings.Contains(errWindow.Error(), "dangling") {
				t.Fatalf("a link to an existing folder reported as dangling: %v", errWindow)
			}
			if tc.name != "folder" && errWindow == nil {
				t.Fatalf("a link to %s was accepted", tc.target)
			}
		})
	}
}

// A folder that appears at the root and is gone again before it can be resolved, on every
// pass, is refused as changing: the check never judges a root it could not see, and a
// launch makes nothing (no root folder, no marker) and an apply records nothing.
func TestRootCheckWindow_KeptChangingRefusedNothingMade(t *testing.T) {
	home := tempHome(t)
	flicker := func(root string) (passes *int) {
		n := 0
		onRootCheck(t, func(p string, pass, stage int) {
			if p != root {
				return
			}
			switch stage {
			case rootCheckBeforeLook:
				os.Mkdir(root, 0o700)
			case rootCheckSawSomething:
				os.Remove(root)
				n = pass + 1
			}
		})
		return &n
	}
	// The check itself.
	root := filepath.Join(home, "profiles")
	passes := flicker(root)
	err := ValidateManagedRoot(root, home)
	if err == nil || !strings.Contains(err.Error(), "kept changing while it was checked") {
		t.Fatalf("a root that kept appearing and vanishing: err = %v", err)
	}
	if *passes != 3 {
		t.Errorf("the check looked %d times, want 3", *passes)
	}
	// A launch: refused, and nothing is left at the root.
	err = launchOpen(root)
	if err == nil || !strings.Contains(err.Error(), "kept changing") {
		t.Fatalf("launch: err = %v", err)
	}
	if _, lerr := os.Lstat(root); !errors.Is(lerr, fs.ErrNotExist) {
		t.Errorf("launch left something at the root: %v", lerr)
	}
	// An apply: refused, nothing recorded, nothing left.
	j := &recordedPaths{}
	if _, err := EnsureManagedJournaled(root, applyHats, testOwner, j); err == nil || !strings.Contains(err.Error(), "kept changing") {
		t.Fatalf("apply: err = %v", err)
	}
	if len(j.folders)+len(j.markers) != 0 {
		t.Errorf("apply recorded folders %v markers %v", j.folders, j.markers)
	}
	if _, lerr := os.Lstat(root); !errors.Is(lerr, fs.ErrNotExist) {
		t.Errorf("apply left something at the root: %v", lerr)
	}

	// Control: the same flicker once only (the folder vanishes on the first pass and is
	// made again and stays on the second) is accepted, and the launch and apply go on.
	root2 := filepath.Join(home, "profiles2")
	onRootCheck(t, func(p string, pass, stage int) {
		if p != root2 {
			return
		}
		switch {
		case stage == rootCheckBeforeLook && pass <= 1:
			os.Mkdir(root2, 0o700)
		case stage == rootCheckSawSomething && pass == 0:
			os.Remove(root2)
		}
	})
	if err := ValidateManagedRoot(root2, home); err != nil {
		t.Fatalf("control: a folder that vanished once and came back was refused: %v", err)
	}
	os.Remove(root2)
	if err := launchOpen(root2); err != nil {
		t.Fatalf("control: launch: %v", err)
	}
	root3 := filepath.Join(home, "profiles3")
	onRootCheck(t, nil)
	j = &recordedPaths{}
	if _, err := EnsureManagedJournaled(root3, applyHats, testOwner, j); err != nil || len(j.folders) == 0 {
		t.Fatalf("control: apply on an absent root: err = %v, recorded %v", err, j.folders)
	}
}
