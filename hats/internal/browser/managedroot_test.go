package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const testInstallationID = "0123456789abcdef0123456789abcdef"

var testOwner = Owner{ID: testInstallationID}

// mkTree returns a resolved temp base with root/<name> directories created.
func mkRootTree(t *testing.T, names ...string) (base, root string) {
	t.Helper()
	b, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(b, "managed", "profiles")
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, "hat-"+n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return b, root
}

// tempHome points HOME at a fresh temp directory for the test (never the real home).
func tempHome(t *testing.T) string {
	t.Helper()
	b, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := filepath.Join(b, "home")
	if err := os.MkdirAll(h, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", h)
	setAccountHome(t, h) // the account record's home is the same temp home: nothing reads the real one
	return h
}

// setAccountHome points the account-record home (os/user) at dir for the test.
func setAccountHome(t *testing.T, dir string) {
	t.Helper()
	old := accountHomeFn
	accountHomeFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { accountHomeFn = old })
}

// markRoot gives root its ownership marker (as the tool itself would have).
func markRoot(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	rh, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	if err := writeMarker(rh, RootMarkerName, marker{Kind: "root"}, testOwner); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
}

// markProfile gives <root>/hat-<hat> its profile marker.
func markProfile(t *testing.T, root, hat, class string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "hat-"+hat), 0o700); err != nil {
		t.Fatal(err)
	}
	rh, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	if err := writeMarker(rh, "hat-"+hat+"/"+ProfileMarkerName, marker{Kind: "profile", Hat: hat, Class: class}, testOwner); err != nil {
		t.Fatal(err)
	}
}

func TestSafeToPurgeIn_EmptyRootIsHistoricalRule(t *testing.T) {
	home := tempHome(t)
	for _, d := range []string{
		home + "/Library/Application Support/legacy-browser/x",
		usersDir + "/x/Documents/important", "", "/", home, "/tmp/a/b/c",
	} {
		if safeToPurgeIn(d, "") != safeToPurge(d) {
			t.Errorf("safeToPurgeIn(%q, \"\") differs from safeToPurge", d)
		}
	}
}

func TestSafeToPurgeIn_Accepts(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "scratch", "other")
	for _, d := range []string{filepath.Join(root, "hat-scratch"), filepath.Join(root, "hat-other")} {
		if !safeToPurgeIn(d, root) {
			t.Errorf("safeToPurgeIn(%q, %q) = false, want true", d, root)
		}
	}
}

func TestSafeToPurgeIn_Refuses(t *testing.T) {
	tempHome(t)
	base, root := mkRootTree(t, "scratch")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	// symlink inside the root that escapes it
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	// symlinked root pointing at "/" -style target is covered by the resolved-root check below
	rootLink := filepath.Join(base, "rootlink")
	if err := os.Symlink("/", rootLink); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if err := os.MkdirAll(filepath.Join(root, "deep", "er"), 0o700); err != nil {
		t.Fatal(err)
	}
	cases0 := filepath.Join(root, "deep", "er") // nested below a direct child: refused
	homeLink := filepath.Join(base, "homelink")
	if home != "" {
		_ = os.Symlink(home, homeLink)
	}
	cases := []struct {
		name, dir, root string
	}{
		{"nested below a direct child", cases0, root},
		{"symlink escape", link, root},
		{"dotdot segment escaping", root + "/../outside", root},
		{"dotdot segment staying inside", root + "/scratch/../scratch", root},
		{"empty root is historical rule, outside path", outside, ""},
		{"root equal to home", filepath.Join(home, "x"), home},
		{"root slash", "/usr", "/"},
		{"root symlink to slash", filepath.Join(rootLink, "usr"), rootLink},
		{"relative root", filepath.Join(root, "hat-scratch"), "managed/profiles"},
		{"relative dir", "scratch", root},
		{"directory outside root", outside, root},
		{"dir is the root itself", root, root},
		{"root nonexistent", filepath.Join(base, "nope", "x"), filepath.Join(base, "nope")},
		{"dir empty", "", root},
		{"dir dot", ".", root},
		{"dir slash", "/", root},
		{"sibling sharing prefix", root + "-evil", root},
	}
	if home != "" {
		cases = append(cases,
			struct{ name, dir, root string }{"dir is home", home, filepath.Dir(home)},
			struct{ name, dir, root string }{"dir is ancestor of home", filepath.Dir(home), filepath.Dir(filepath.Dir(home))},
		)
	}
	for _, c := range cases {
		if safeToPurgeIn(c.dir, c.root) {
			t.Errorf("%s: safeToPurgeIn(%q, %q) = true, want false", c.name, c.dir, c.root)
		}
	}
}

func TestPurgeThrowawayProfileIn_RefusesOutsideAndKeepsData(t *testing.T) {
	tempHome(t)
	base, root := mkRootTree(t)
	outside := filepath.Join(base, "outside", "keep")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(outside, "f")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := purgeThrowawayProfileIn(outside, root, testOwner); err == nil {
		t.Fatal("expected refusal")
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatalf("file outside root was removed: %v", err)
	}
}

func TestLaunch_ManagedRootPurgesInsideAndRefusesOutside(t *testing.T) {
	tempHome(t)
	base, root := mkRootTree(t, "tw")
	markRoot(t, root)
	markProfile(t, root, "tw", "throwaway")
	fake := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig1, orig2, orig3 := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() { launchProfileInUse, launchPreFlight, launchExec = orig1, orig2, orig3 })
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchExec = func(context.Context, string, ...string) error { return nil }

	inside := filepath.Join(root, "hat-tw")
	marker := filepath.Join(inside, "marker")
	_ = os.WriteFile(marker, []byte("x"), 0o600)
	cfg := Config{Configured: true, BinaryPath: fake, DefaultHat: "tw", ManagedRoot: root, InstallationID: testInstallationID,
		Hats: []Hat{{Name: "tw", Durability: "throwaway", ProfileDir: inside}}}
	if err := Launch(context.Background(), cfg, Deps{}, "", ""); err != nil {
		t.Fatalf("launch inside root: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("marker inside managed root should be purged, stat err=%v", err)
	}

	out := filepath.Join(base, "elsewhere", "tw")
	_ = os.MkdirAll(out, 0o700)
	om := filepath.Join(out, "marker")
	_ = os.WriteFile(om, []byte("x"), 0o600)
	cfg.Hats[0].ProfileDir = out
	if err := Launch(context.Background(), cfg, Deps{}, "", ""); err == nil {
		t.Error("launch with profile outside managed root must fail")
	}
	if _, err := os.Stat(om); err != nil {
		t.Errorf("file outside root must survive: %v", err)
	}
}
