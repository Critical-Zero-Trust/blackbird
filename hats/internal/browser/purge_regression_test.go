package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type purgeFixture struct {
	name              string
	build             func(t *testing.T, home string) (dir, victim string)
	wantSafe          bool
	wantPurgeError    bool
	wantPathAbsent    bool
	wantVictimPresent bool
}

func purgeFixtures() []purgeFixture {
	managedRoot := func(t *testing.T, home string) string {
		root := filepath.Join(home, "Library", "Application Support", "legacy-browser")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		return root
	}
	managedAlias := func(t *testing.T, home, target string) string {
		alias := filepath.Join(home, "Library", "Application Support", "legacy-browser")
		if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, alias); err != nil {
			t.Fatal(err)
		}
		return alias
	}
	return []purgeFixture{
		{name: "F1-plain-unmarked", wantSafe: true, wantPathAbsent: true, wantVictimPresent: false, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "legacy")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			return dir, victim
		}},
		{name: "F2-managed-folder-is-symlink", wantSafe: true, wantPathAbsent: true, wantVictimPresent: false, build: func(t *testing.T, home string) (string, string) {
			physicalRoot := filepath.Join(home, "ExternalDisk", "profiles")
			victim := filepath.Join(physicalRoot, "legacy", "Default", "Cookies")
			plantFile(t, victim)
			alias := filepath.Join(home, "Library", "Application Support", "legacy-browser")
			if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(physicalRoot, alias); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(alias, "legacy"), victim
		}},
		{name: "F3-text-lacks-name-but-symlink-reaches-managed-tree", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			victim := filepath.Join(root, "legacy", "Default", "Cookies")
			plantFile(t, victim)
			alias := filepath.Join(home, "aliases", "p")
			if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(root, alias); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(alias, "legacy"), victim
		}},
		{name: "F4-text-has-name-but-middle-symlink-leaves-tree", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			victim := filepath.Join(home, "Documents", "important", "file")
			plantFile(t, victim)
			if err := os.Symlink(filepath.Dir(filepath.Dir(victim)), filepath.Join(root, "docs")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "docs", "important"), victim
		}},
		{name: "F5-unmarked-with-empty-mode000-subdir", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "legacy")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			locked := filepath.Join(dir, "locked")
			if err := os.MkdirAll(locked, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(locked, 0o700); err != nil {
					t.Errorf("restore locked fixture permissions: %v", err)
				}
			})
			return dir, victim
		}},
		{name: "F6-trailing-slash", wantSafe: true, wantPathAbsent: true, wantVictimPresent: false, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "legacy")
			victim := filepath.Join(dir, "k")
			plantFile(t, victim)
			return dir + string(filepath.Separator), victim
		}},
		{name: "F7-dotdot-through-symlink", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			outsideVictim := filepath.Join(home, "elsewhere", "legacy", "k")
			plantFile(t, outsideVictim)
			other := filepath.Join(home, "elsewhere", "deep")
			if err := os.MkdirAll(other, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(root, "lnk")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "lnk") + "/../legacy", outsideVictim
		}},
		{name: "F8-final-symlink-to-unmarked", wantSafe: true, wantPathAbsent: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			target := filepath.Join(home, "phys")
			victim := filepath.Join(target, "k")
			plantFile(t, victim)
			if err := os.Symlink(target, filepath.Join(root, "legacy")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "legacy"), victim
		}},
		{name: "F9-missing", wantSafe: true, wantPathAbsent: true, wantVictimPresent: false, build: func(t *testing.T, home string) (string, string) {
			return filepath.Join(managedRoot(t, home), "nope"), ""
		}},
		{name: "F10-doubled-separators", wantSafe: true, wantPathAbsent: true, wantVictimPresent: false, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "legacy")
			victim := filepath.Join(dir, "k")
			plantFile(t, victim)
			return home + "/Library//Application Support//legacy-browser//legacy", victim
		}},
		{name: "A3-managed-root-absent", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			parent := filepath.Join(home, "Library", "Application Support")
			if err := os.MkdirAll(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(parent, "legacy-browser", "g", "legacy"), ""
		}},
		{name: "A3b-managed-root-absent-direct-child", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			parent := filepath.Join(home, "Library", "Application Support")
			if err := os.MkdirAll(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(parent, "legacy-browser", "legacy"), ""
		}},
		{name: "A4-above-root-absent", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			if err := os.MkdirAll(filepath.Join(home, "Library"), 0o700); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(home, "Library", "Application Support", "legacy-browser", "g", "legacy"), ""
		}},
		{name: "A5-home-absent", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			if err := os.RemoveAll(home); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(home, "Library", "Application Support", "legacy-browser", "g", "legacy"), ""
		}},
		{name: "D2-group-parent-dangling", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			if err := os.Symlink(filepath.Join(home, "nowhere"), filepath.Join(root, "g")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "g", "legacy"), ""
		}},
		{name: "root-dangling", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			alias := managedAlias(t, home, filepath.Join(home, "nowhere"))
			return filepath.Join(alias, "g", "legacy"), ""
		}},
		{name: "D4-application-support-dangling", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			library := filepath.Join(home, "Library")
			if err := os.MkdirAll(library, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(home, "nowhere"), filepath.Join(library, "Application Support")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(library, "Application Support", "legacy-browser", "g", "legacy"), ""
		}},
		{name: "U1-absent-outside-managed-tree", wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			return filepath.Join(home, "elsewhere", "legacy"), ""
		}},
		{name: "root-missing", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			return filepath.Join(home, "legacy-browser", "legacy"), ""
		}},
		{name: "missing-root-with-ancestor-marker", wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			plantFile(t, filepath.Join(home, RootMarkerName))
			return filepath.Join(home, "legacy-browser", "legacy"), ""
		}},
		{name: "missing-lexical-root-but-raw-target-exists", wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			outer := filepath.Join(home, "outer")
			deep := filepath.Join(home, "elsewhere", "deep")
			victim := filepath.Join(home, "elsewhere", "legacy-browser", "legacy", "f")
			plantFile(t, victim)
			if err := os.MkdirAll(outer, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(deep, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(deep, filepath.Join(outer, "link")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(outer, "link") + "/../legacy-browser/legacy", victim
		}},
		{name: "H1-root-to-home-grandparent-target-parent", wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			victim := filepath.Join(home, "precious")
			plantFile(t, victim)
			alias := managedAlias(t, home, filepath.Dir(filepath.Dir(home)))
			return filepath.Join(alias, filepath.Base(filepath.Dir(home))), victim
		}},
		{name: "H2-root-to-home-parent-target-sibling", wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			victim := filepath.Join(home+"2", "data")
			plantFile(t, victim)
			alias := managedAlias(t, home, filepath.Dir(home))
			return filepath.Join(alias, filepath.Base(home)+"2"), victim
		}},
		{name: "root-symlink-to-home-target-Documents", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			victim := filepath.Join(home, "Documents", "tax.pdf")
			plantFile(t, victim)
			alias := managedAlias(t, home, home)
			return filepath.Join(alias, "Documents"), victim
		}},
		{name: "control-root-symlink-to-ordinary-directory", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			root := filepath.Join(home, "ordinary", "profiles")
			dir := filepath.Join(root, "legacy")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			alias := managedAlias(t, home, root)
			return filepath.Join(alias, "legacy"), victim
		}},
		{name: "root-symlink-to-parent-of-home-target-is-home", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			victim := filepath.Join(home, "precious")
			plantFile(t, victim)
			alias := managedAlias(t, home, filepath.Dir(home))
			return filepath.Join(alias, filepath.Base(home)), victim
		}},
		{name: "control-root-symlink-to-ordinary-directory", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			root := filepath.Join(home, "ordinary", "profiles")
			dir := filepath.Join(root, "legacy")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			alias := managedAlias(t, home, root)
			return filepath.Join(alias, "legacy"), victim
		}},
		{name: "root-symlink-to-slash", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			victimDir := filepath.Join(home, "outside", "data")
			victim := filepath.Join(victimDir, "f")
			plantFile(t, victim)
			alias := managedAlias(t, home, string(filepath.Separator))
			return filepath.Join(alias, strings.TrimPrefix(victimDir, string(filepath.Separator))), victim
		}},
		{name: "control-root-symlink-to-ordinary-directory", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			root := filepath.Join(home, "ordinary", "profiles")
			dir := filepath.Join(root, "legacy")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			alias := managedAlias(t, home, root)
			return filepath.Join(alias, "legacy"), victim
		}},
		{name: "nested-folder-named-legacy-browser", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "g", "legacy-browser")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			return dir, victim
		}},
		{name: "target-named-legacy-browser-under-root", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			dir := filepath.Join(managedRoot(t, home), "legacy-browser")
			victim := filepath.Join(dir, "Default", "Cookies")
			plantFile(t, victim)
			return dir, victim
		}},
		{name: "in-tree-link-spelled-with-other-case", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			victim := filepath.Join(root, "real", "legacy", "f")
			plantFile(t, victim)
			link := filepath.Join(root, "lnk")
			if err := os.Symlink("../LEGACY-BROWSER/real", link); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(link, "legacy"), victim
		}},
		{name: "in-tree-link-spelled-NFD", wantSafe: true, wantPathAbsent: true, build: func(t *testing.T, home string) (string, string) {
			parent := filepath.Join(home, "Library", "Café")
			root := filepath.Join(parent, "legacy-browser")
			victim := filepath.Join(root, "real", "legacy", "f")
			plantFile(t, victim)
			nfd := filepath.Join(home, "Library", "Café", "legacy-browser", "real")
			if err := os.Symlink(nfd, filepath.Join(root, "lnk")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "lnk", "legacy"), victim
		}},
		{name: "middle-link-into-other-legacy-browser-tree", wantSafe: false, wantPurgeError: true, wantVictimPresent: true, build: func(t *testing.T, home string) (string, string) {
			root := managedRoot(t, home)
			other := filepath.Join(home, "other", "legacy-browser")
			victim := filepath.Join(other, "legacy", "f")
			plantFile(t, victim)
			if err := os.Symlink(filepath.Join(home, "other"), filepath.Join(root, "o")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(root, "o", "legacy-browser", "legacy"), victim
		}},
	}
}

func TestLegacyPurgeFixtures(t *testing.T) {
	for _, fixture := range purgeFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			home := tempHome(t)
			dir, victim := fixture.build(t, home)

			if got := safeToPurge(dir); got != fixture.wantSafe {
				t.Errorf("safeToPurge(%q) = %v, want %v", dir, got, fixture.wantSafe)
			}
			err := purgeThrowawayProfileIn(dir, "", Owner{})
			if got := err != nil; got != fixture.wantPurgeError {
				t.Errorf("purge error = %v, want error %v", err, fixture.wantPurgeError)
			}
			_, pathErr := os.Lstat(dir)
			if gotAbsent := os.IsNotExist(pathErr); gotAbsent != fixture.wantPathAbsent {
				t.Errorf("purge path absent = %v, want %v (lstat err: %v)", gotAbsent, fixture.wantPathAbsent, pathErr)
			}
			if victim == "" {
				return
			}
			_, statErr := os.Stat(victim)
			gotPresent := statErr == nil
			if gotPresent != fixture.wantVictimPresent {
				t.Errorf("victim present = %v, want %v (stat err: %v)", gotPresent, fixture.wantVictimPresent, statErr)
			}
		})
	}
}

func TestSafeToPurge_MissingNestedLegacyProfileIsHistoricalNoop(t *testing.T) {
	home := tempHome(t)
	managed := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	if err := os.MkdirAll(managed, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(managed, "not-created", "legacy")

	if !safeToPurge(dir) {
		t.Fatalf("safeToPurge(%q) refused an absent lexically in-tree legacy profile", dir)
	}
	if err := purgeThrowawayProfileIn(dir, "", Owner{}); err != nil {
		t.Fatalf("purge of absent nested legacy profile: %v", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("absent nested legacy profile unexpectedly changed: lstat err=%v", err)
	}

	// Identity refusals are not relaxed by absence:
	// a managed legacy-browser directory redirected to the home folder is unsafe.
	redirectedManaged := filepath.Join(home, "legacy-browser")
	if err := os.RemoveAll(redirectedManaged); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, redirectedManaged); err != nil {
		t.Fatal(err)
	}
	redirected := filepath.Join(redirectedManaged, "not-created", "legacy")
	if safeToPurge(redirected) {
		t.Fatalf("missing target under redirected managed ancestor was accepted")
	}
	if err := purgeThrowawayProfileIn(redirected, "", Owner{}); err != nil {
		t.Fatalf("purge of absent target under redirected managed ancestor: %v", err)
	}
}

func TestLegacyPurgeSymlinkedRootLaunchesAndReaps(t *testing.T) {
	home := tempHome(t)
	physicalRoot := filepath.Join(home, "ExternalDisk", "profiles")
	profileDir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "work")
	victim := filepath.Join(physicalRoot, "work", "Default", "Cookies")
	plantFile(t, victim)
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(profileDir)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physicalRoot, filepath.Dir(profileDir)); err != nil {
		t.Fatal(err)
	}
	fakeChrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	oldInUse, oldPreflight, oldExec := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() {
		launchProfileInUse, launchPreFlight, launchExec = oldInUse, oldPreflight, oldExec
	})
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchCalls := 0
	launchExec = func(context.Context, string, ...string) error {
		launchCalls++
		return nil
	}
	cfg := Config{
		Names:      testNames,
		Configured: true, BinaryPath: fakeChrome, DefaultHat: "work",
		Hats: []Hat{{Name: "work", Durability: "throwaway", ProfileDir: profileDir}},
	}
	if err := Launch(context.Background(), cfg, Deps{}, "work", ""); err != nil {
		t.Fatalf("Launch through unmarked symlinked managed root: %v", err)
	}
	if launchCalls != 1 {
		t.Fatalf("launch execution calls = %d, want 1", launchCalls)
	}
	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Fatalf("Launch did not purge the old throwaway data: stat err=%v", err)
	}

	plantFile(t, victim)
	purged := ReapThrowaway(cfg, Deps{}, func(string) bool { return false })
	if len(purged) != 1 || purged[0] != profileDir {
		t.Fatalf("reaper purged %v, want only %q", purged, profileDir)
	}
	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Errorf("reaper did not remove the throwaway data: stat err=%v", err)
	}
}

func TestLegacyFirstUse(t *testing.T) {
	home := tempHome(t)
	profileDir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "work")
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(profileDir)), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeChrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldInUse, oldPreflight, oldExec := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() { launchProfileInUse, launchPreFlight, launchExec = oldInUse, oldPreflight, oldExec })
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	calls := 0
	launchExec = func(context.Context, string, ...string) error { calls++; return nil }
	cfg := Config{Names: testNames, Configured: true, BinaryPath: fakeChrome, DefaultHat: "work",
		Hats: []Hat{{Name: "work", Durability: "throwaway", ProfileDir: profileDir}}}
	if err := Launch(context.Background(), cfg, Deps{}, "work", ""); err != nil {
		t.Fatalf("first launch: %v", err)
	}
	if calls != 1 {
		t.Fatalf("launch calls = %d, want 1", calls)
	}
	if purged := ReapThrowaway(cfg, Deps{}, func(string) bool { return false }); len(purged) != 1 || purged[0] != profileDir {
		t.Fatalf("reaper purged %v, want %q", purged, profileDir)
	}
	status, err := CanaryStep(cfg, Deps{}, "work", 60)
	if err != nil || status != "ok" {
		t.Fatalf("first-use canary: status=%q err=%v", status, err)
	}
	if _, err := os.Stat(filepath.Join(profileDir, canaryFileName)); err != nil {
		t.Fatalf("first-use canary not planted: %v", err)
	}
}

func TestLegacyFirstUseCanaryBeforeLaunch(t *testing.T) {
	home := tempHome(t)
	profileDir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "work")
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(profileDir)), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Names: testNames, Configured: true, DefaultHat: "work",
		Hats: []Hat{{Name: "work", Durability: "throwaway", ProfileDir: profileDir}}}
	status, err := CanaryStep(cfg, Deps{}, "work", 60)
	if err != nil || status != "ok" {
		t.Fatalf("canary before launch: status=%q err=%v", status, err)
	}
	if _, err := os.Stat(filepath.Join(profileDir, canaryFileName)); err != nil {
		t.Fatalf("canary before launch not planted: %v", err)
	}
}

func TestLegacyPurgeUnresolvableHome(t *testing.T) {
	for _, name := range []string{"unset", "relative", "unsearchable"} {
		t.Run(name, func(t *testing.T) {
			home := tempHome(t)
			dir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "legacy")
			victim := filepath.Join(dir, "f")
			plantFile(t, victim)
			switch name {
			case "unset":
				t.Setenv("HOME", "")
			case "relative":
				t.Setenv("HOME", "relative-home-does-not-exist")
			case "unsearchable":
				locked := filepath.Join(home, "locked")
				if err := os.MkdirAll(filepath.Join(locked, "home"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(locked, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Chmod(locked, 0o700); err != nil {
						t.Errorf("restore permissions: %v", err)
					}
				})
				t.Setenv("HOME", filepath.Join(locked, "home"))
			}
			if !safeToPurge(dir) {
				t.Fatal("ordinary unmarked profile refused")
			}
			if err := purgeThrowawayProfile(dir); err != nil {
				t.Fatalf("purge: %v", err)
			}
			if _, err := os.Stat(victim); !os.IsNotExist(err) {
				t.Fatalf("victim not purged: %v", err)
			}
		})
	}
}

func TestLegacyPurgeHomeAliases(t *testing.T) {
	for _, alias := range []string{"symlink", "var-alias"} {
		for _, dangerous := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/dangerous=%v", alias, dangerous), func(t *testing.T) {
				home := tempHome(t)
				switch alias {
				case "symlink":
					link := filepath.Join(t.TempDir(), "home-link")
					if err := os.Symlink(home, link); err != nil {
						t.Fatal(err)
					}
					t.Setenv("HOME", link)
				case "var-alias":
					if strings.HasPrefix(home, "/private/var/") {
						t.Setenv("HOME", strings.TrimPrefix(home, "/private"))
					}
				}
				root := filepath.Join(home, "Library", "Application Support", "legacy-browser")
				physical := home
				if !dangerous {
					physical = filepath.Join(home, "ordinary", "profiles")
				}
				victim := filepath.Join(physical, "Documents", "file")
				plantFile(t, victim)
				if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(physical, root); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(root, "Documents")
				if got := safeToPurge(dir); got == dangerous {
					t.Errorf("safeToPurge(%q) = %v, want %v", dir, got, !dangerous)
				}
				err := purgeThrowawayProfile(dir)
				if (err != nil) != dangerous {
					t.Errorf("purge error = %v, want error %v", err, dangerous)
				}
				_, err = os.Stat(victim)
				if dangerous && err != nil || !dangerous && !os.IsNotExist(err) {
					t.Errorf("victim state error = %v, want present %v", err, dangerous)
				}
			})
		}
	}
}

func TestLegacyPurgeHomeContainsManagedComponent(t *testing.T) {
	base := tempHome(t)
	home := filepath.Join(base, "legacy-browser", "home")
	dir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "legacy")
	victim := filepath.Join(dir, "f")
	plantFile(t, victim)
	t.Setenv("HOME", home)
	if safeToPurge(dir) {
		t.Fatal("outer managed ancestor contains home")
	}
	if err := purgeThrowawayProfile(dir); err == nil {
		t.Fatal("purge accepted outer managed ancestor containing home")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("victim did not survive: %v", err)
	}
}

func TestLegacyPurgeParentSymlinkLoop(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(root, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(loop, "legacy")
	if safeToPurge(dir) {
		t.Fatal("symlink loop accepted")
	}
	if err := purgeThrowawayProfile(dir); err == nil {
		t.Fatal("symlink loop purge returned nil")
	}
	if _, err := os.Lstat(loop); err != nil {
		t.Fatalf("loop link did not survive: %v", err)
	}
}

func TestDurableProfileIsNotReaped(t *testing.T) {
	home := tempHome(t)
	dir := filepath.Join(home, "Library", "Application Support", "legacy-browser", "work")
	victim := filepath.Join(dir, "Default", "Cookies")
	plantFile(t, victim)
	cfg := Config{Hats: []Hat{{Name: "work", Durability: "durable", ProfileDir: dir}}}

	if purged := ReapThrowaway(cfg, Deps{}, func(string) bool { return false }); len(purged) != 0 {
		t.Errorf("reaper purged durable profiles: %v", purged)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("durable victim did not survive reaper: %v", err)
	}
}

// The depth rule applies to the resolved target as well as to the lexical path
// (a case found when checking). HOME is unset so the home checks are skipped and
// only the depth clause can refuse; the managed folder is a link to the root of the
// disk and the target does not exist, so nothing is walked or deleted.
func TestSafeToPurgeDepthRuleOnResolvedTarget(t *testing.T) {
	base := tempHome(t)
	alias := filepath.Join(base, "m", "Library", "Application Support", "legacy-browser")
	if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(filepath.Separator), alias); err != nil {
		t.Fatal(err)
	}
	const probe = "w-c3-depth-rule-no-such-top-level-folder"
	if _, err := os.Lstat(string(filepath.Separator) + probe); err == nil {
		t.Skip("probe name exists at the root of the disk")
	}
	t.Setenv("HOME", "")
	if safeToPurge(filepath.Join(alias, probe)) {
		t.Fatal("a target that resolves to one level below the root of the disk must be refused")
	}
}
