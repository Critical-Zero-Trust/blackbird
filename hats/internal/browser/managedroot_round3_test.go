package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func r3launch(t *testing.T, root, hat, class string) error {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "browser")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o1, o2, o3 := launchProfileInUse, launchPreFlight, launchExec
	defer func() { launchProfileInUse, launchPreFlight, launchExec = o1, o2, o3 }()
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchExec = func(context.Context, string, ...string) error { return nil }
	cfg := Config{Configured: true, BinaryPath: fake, DefaultHat: hat, ManagedRoot: root, InstallationID: testInstallationID,
		Hats: []Hat{{Name: hat, Durability: class, ProfileDir: filepath.Join(root, ManagedProfileDirName(hat))}}}
	return Launch(context.Background(), cfg, Deps{}, hat, "")
}

// a firmlink spelling of a protected location that does not exist yet is
// refused at validation and nothing is created by a launch.
func TestRound3_FirmlinkSpellingOfAbsentProtectedLocation(t *testing.T) {
	home := tempHome(t)
	if _, err := os.Stat("/System/Volumes/Data" + home); err != nil {
		t.Skip("no /System/Volumes/Data spelling on this system")
	}
	as := filepath.Join(home, "Library", "Application Support")
	if err := os.MkdirAll(as, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		filepath.Join(as, "Arc", "User Data"), // a browser directory that is absent
		filepath.Join(home, "Desktop"),        // a standard folder that is absent
	} {
		root := "/System/Volumes/Data" + target
		if _, err := CheckManagedRoot(root, testOwner); err == nil {
			t.Errorf("CheckManagedRoot(%s) accepted", root)
		}
		if err := ValidateManagedRoot(root, home); err == nil {
			t.Errorf("ValidateManagedRoot(%s) accepted", root)
		}
		if err := r3launch(t, root, "x", "throwaway"); err == nil {
			t.Errorf("launch with root %s succeeded", root)
		}
		if _, err := os.Lstat(target); err == nil {
			t.Errorf("launch created %s before refusing", target)
		}
		if _, err := os.Lstat(filepath.Dir(target)); err == nil && filepath.Base(filepath.Dir(target)) == "Arc" {
			t.Errorf("launch created %s", filepath.Dir(target))
		}
	}
	// A different, dedicated location spelled the same way is still fine.
	ok := "/System/Volumes/Data" + filepath.Join(as, "hats", "profiles")
	if _, err := CheckManagedRoot(ok, testOwner); err != nil {
		t.Errorf("dedicated root via firmlink refused: %v", err)
	}
}

// ProfileOwnership reports what launch does for a throwaway profile that
// holds another root's marker.
func TestRound3_ProfileOwnershipAgreesWithLaunchOnNestedRoot(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	if err := r3launch(t, root, "tmp", "throwaway"); err != nil {
		t.Fatal(err)
	}
	if st, err := ProfileOwnership(root, "tmp", "throwaway", testOwner); err != nil || st != profOwned {
		t.Fatalf("before: %q %v", st, err)
	}
	nest := filepath.Join(root, "hat-tmp", "n")
	if err := os.MkdirAll(nest, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, RootMarkerName))
	if err := os.WriteFile(filepath.Join(nest, RootMarkerName), b, 0o600); err != nil {
		t.Fatal(err)
	}
	_, ownErr := ProfileOwnership(root, "tmp", "throwaway", testOwner)
	launchErr := r3launch(t, root, "tmp", "throwaway")
	if ownErr == nil || launchErr == nil {
		t.Fatalf("ownership err=%v launch err=%v; both must refuse", ownErr, launchErr)
	}
	if !strings.Contains(ownErr.Error(), "another profiles root or profile") {
		t.Errorf("reason differs from launch: %v", ownErr)
	}
	// A durable hat is not scanned by launch, so it is not by the report.
}

// an existing empty folder directly inside Application Support is not
// adopted; a new dedicated subdirectory is created; elsewhere an empty folder is adopted.
func TestRound3_EmptyVendorFolderNotAdopted(t *testing.T) {
	home := tempHome(t)
	as := filepath.Join(home, "Library", "Application Support")
	vendor := filepath.Join(as, "EmptyVendor")
	if err := os.MkdirAll(vendor, 0o700); err != nil {
		t.Fatal(err)
	}
	if st, err := CheckManagedRoot(vendor, testOwner); err == nil {
		t.Errorf("empty vendor folder accepted (state %s)", st)
	}
	if err := r3launch(t, vendor, "x", "throwaway"); err == nil {
		t.Errorf("launch adopted an empty vendor folder")
	}
	if _, err := os.Lstat(filepath.Join(vendor, RootMarkerName)); err == nil {
		t.Errorf("marker written into the vendor folder")
	}
	if ents, _ := os.ReadDir(vendor); len(ents) != 0 {
		t.Errorf("vendor folder not left empty: %v", ents)
	}
	// Caches is one of the other per-user data locations.
	cv := filepath.Join(home, "Library", "Caches", "EmptyVendor")
	if err := os.MkdirAll(cv, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckManagedRoot(cv, testOwner); err == nil {
		t.Errorf("empty folder under Caches accepted")
	}
	// A folder that already carries the marker is accepted.
	markRoot(t, vendor)
	if st, err := CheckManagedRoot(vendor, testOwner); err != nil || st != RootMarked {
		t.Errorf("marked folder: %q %v", st, err)
	}
	// A new dedicated subdirectory is created.
	fresh := filepath.Join(as, "blackbird", "hats", "profiles")
	if err := r3launch(t, fresh, "x", "throwaway"); err != nil {
		t.Errorf("fresh dedicated root: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(fresh, RootMarkerName)); err != nil {
		t.Errorf("fresh root has no marker: %v", err)
	}
	// Outside those locations an existing empty directory is adopted.
	other := filepath.Join(home, "Projects", "profiles")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r3launch(t, other, "x", "throwaway"); err != nil {
		t.Errorf("empty directory elsewhere not adopted: %v", err)
	}
}

// The default root of the program is <Application Support>/blackbird/hats/profiles. It is accepted
// when absent. The folder one level above the hats folder, <Application Support>/blackbird, is a direct
// child of Application Support: as a root it is refused when it is an existing empty folder with no marker
// (the vendor-folder rule), refused when it holds the configuration folder (not empty, no marker), and
// accepted only while absent, exactly as the old default parent was. Application Support itself is refused.
func TestDefaultRootAcceptedAndShallowerRootsRefused(t *testing.T) {
	home := tempHome(t)
	as := filepath.Join(home, "Library", "Application Support")
	def := filepath.Join(as, "blackbird", "hats", "profiles")
	if err := ValidateManagedRoot(def, home); err != nil {
		t.Fatalf("default root refused: %v", err)
	}
	if st, err := CheckManagedRoot(def, testOwner); err != nil || st != RootAbsent {
		t.Errorf("default root, absent: state %q, err %v", st, err)
	}
	if err := ValidateManagedRoot(as, home); err == nil {
		t.Error("Application Support itself accepted")
	}
	parent := filepath.Join(as, "blackbird")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if st, err := CheckManagedRoot(parent, testOwner); err == nil {
		t.Errorf("an existing empty %s accepted as a root (state %q)", parent, st)
	}
	if err := os.MkdirAll(filepath.Join(parent, "hats"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "hats", "config.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := CheckManagedRoot(parent, testOwner); err == nil {
		t.Errorf("%s holding the configuration folder accepted as a root (state %q)", parent, st)
	}
	// With the configuration folder in place, the default root underneath is still accepted.
	if st, err := CheckManagedRoot(def, testOwner); err != nil || st != RootAbsent {
		t.Errorf("default root beside config.yaml: state %q, err %v", st, err)
	}
}
