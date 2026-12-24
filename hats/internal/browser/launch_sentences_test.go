package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences a user reads when a launch cannot go ahead. Each case reaches the refusal
// with an ordinary input (a missing file, a file where a folder is needed, a program that
// stops at once) and reads the whole sentence. A fake program stands in for the browser.

func fakeProgram(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindBinarySentences(t *testing.T) {
	// no browser block at all
	if _, err := FindBinary(Config{}); err == nil || err.Error() != "browser: block is absent — cannot locate Chrome binary" {
		t.Errorf("absent block: %v", err)
	}
	// a configured path that is not there is refused, not replaced by another
	missing := filepath.Join(t.TempDir(), "nope")
	_, err := FindBinary(strictCfg(missing))
	if err == nil || err.Error() != "browser binary_path "+`"`+missing+`"`+": does not exist" {
		t.Errorf("strict missing: %v", err)
	}
	// control: a present program is returned
	good := fakeProgram(t, "")
	if got, err := FindBinary(strictCfg(good)); err != nil || got != good {
		t.Errorf("control: %q %v", got, err)
	}
}

func TestEnsureProfileDirSentences(t *testing.T) {
	if err := EnsureProfileDir(""); err == nil || err.Error() != "profile_dir is empty" {
		t.Errorf("empty: %v", err)
	}
	// a file where a parent folder is needed
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := EnsureProfileDir(filepath.Join(file, "profile"))
	if err == nil || !strings.HasPrefix(err.Error(), "ensure profile dir "+filepath.Join(file, "profile")+": ") {
		t.Errorf("under a file: %v", err)
	}
	// a folder that is not the user's and is not 0700 cannot be changed to 0700
	if os.Geteuid() == 0 {
		t.Skip("the folder is changeable as root")
	}
	err = EnsureProfileDir("/usr")
	if err == nil || !strings.HasPrefix(err.Error(), "chmod 0700 /usr: ") {
		t.Errorf("not owned: %v", err)
	}
}

func TestPreFlightSentences(t *testing.T) {
	cfg := testConfig()
	// the configured program is a name FindBinary accepts as a candidate; a missing standard
	// browser is not assumed: the program named below does not exist and strict mode is off,
	// so FindBinary can only succeed when a real browser is installed, and then it is stat-able.
	g := Hat{Name: "g", ProfileDir: filepath.Join(t.TempDir(), "p", "g"), Durability: "durable"}
	// parent of the profile folder cannot be made: a file stands in its place
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.BinaryPath = fakeProgram(t, "")
	g.ProfileDir = filepath.Join(file, "sub", "g")
	err := PreFlight(context.Background(), cfg, g, Deps{})
	want := "preflight: profile dir parent " + filepath.Join(file, "sub") + ": "
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("parent: %v, want prefix %q", err, want)
	}
	// control: the same hat with a usable parent passes
	g.ProfileDir = filepath.Join(t.TempDir(), "sub", "g")
	if err := PreFlight(context.Background(), cfg, g, Deps{}); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestLaunchRefusalSentences(t *testing.T) {
	origPF, origExec, origIU := launchPreFlight, launchExec, launchProfileInUse
	t.Cleanup(func() { launchPreFlight, launchExec, launchProfileInUse = origPF, origExec, origIU })
	launchExec = func(context.Context, string, ...string) error { return nil }
	launchProfileInUse = func(string) (bool, string) { return false, "" }

	// no browser block
	if err := Launch(context.Background(), Config{}, Deps{}, "g", ""); err == nil || err.Error() != "browser: block is absent — cannot launch managed browser" {
		t.Errorf("absent block: %v", err)
	}
	cfg := testConfig()
	cfg.BinaryPath = fakeProgram(t, "")
	cfg.DefaultHat = "g"
	cfg.Hats = []Hat{{Name: "g", ProfileDir: newTestProfileDir(t), Durability: "durable"}}
	// a hat that is not there
	err := Launch(context.Background(), cfg, Deps{}, "nobody", "")
	if err == nil || err.Error() != `hat "nobody" is not in the configuration — check default_hat or the hat name you gave` {
		t.Errorf("unknown hat: %v", err)
	}
	// a pre-flight check that fails stops the launch with its own sentence
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return errors.New("no client certificate") }
	err = Launch(context.Background(), cfg, Deps{}, "g", "")
	if err == nil || err.Error() != "launch pre-flight failed: no client certificate" {
		t.Errorf("pre-flight: %v", err)
	}
	// control: with the check passing the launch goes ahead
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	if err := Launch(context.Background(), cfg, Deps{}, "g", ""); err != nil {
		t.Errorf("control: %v", err)
	}
}

// A program that cannot be started, and one that stops at once, are told apart.
func TestSpawnSentences(t *testing.T) {
	for name, spawn := range map[string]func(context.Context, string, ...string) error{
		"detached": spawnChromeDetached,
		"quiet":    spawnChromeQuiet,
	} {
		notThere := filepath.Join(t.TempDir(), "absent")
		if err := spawn(context.Background(), notThere); err == nil || !strings.HasPrefix(err.Error(), "launch Chrome: ") {
			t.Errorf("%s not startable: %v", name, err)
		}
		crash := fakeProgram(t, "exit 3\n")
		// The crash is seen only within half a second of the start, and a busy machine can take
		// longer to run the script: then the start counts as good, and it is tried again.
		err := spawn(context.Background(), crash)
		for try := 0; err == nil && try < 20; try++ {
			err = spawn(context.Background(), crash)
		}
		if err == nil || !strings.HasPrefix(err.Error(), "Chrome exited immediately (crash): exit status 3") {
			t.Errorf("%s crash: %v", name, err)
		}
		// control: a program that ends cleanly at once is not an error
		if err := spawn(context.Background(), fakeProgram(t, "exit 0\n")); err != nil {
			t.Errorf("%s control: %v", name, err)
		}
	}
}

// A throwaway profile that cannot be emptied stops the launch, in the folder layout of both
// kinds: a hat in a profiles root, and a hat in a plain folder.
func TestLaunchPurgeRefusalSentences(t *testing.T) {
	origPF, origExec, origIU := launchPreFlight, launchExec, launchProfileInUse
	t.Cleanup(func() { launchPreFlight, launchExec, launchProfileInUse = origPF, origExec, origIU })
	launchExec = func(context.Context, string, ...string) error { return nil }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchProfileInUse = func(string) (bool, string) { return false, "" }

	// a plain folder outside every managed parent
	cfg := testConfig()
	cfg.BinaryPath = fakeProgram(t, "")
	plain := filepath.Join(tempHome(t), "elsewhere", "g")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg.DefaultHat = "g"
	cfg.Hats = []Hat{{Name: "g", ProfileDir: plain, Durability: "throwaway"}}
	err := Launch(context.Background(), cfg, Deps{}, "g", "")
	if err == nil || !strings.HasPrefix(err.Error(), "launch: purge throwaway profile: refusing to purge unsafe profile_dir") {
		t.Errorf("plain: %v", err)
	}

	// a hat in a profiles root whose folder holds another profile marker
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	cfg2 := testConfig()
	cfg2.BinaryPath = fakeProgram(t, "")
	cfg2.ManagedRoot = root
	cfg2.InstallationID = testInstallationID
	if _, err := EnsureManaged(root, []ManagedHat{{Name: "g", Class: "throwaway"}}, testOwner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ManagedProfileDirName("g"))
	cfg2.DefaultHat = "g"
	cfg2.Hats = []Hat{{Name: "g", ProfileDir: dir, Durability: "throwaway"}}
	// control: an intact throwaway folder is emptied and the launch goes ahead
	if err := Launch(context.Background(), cfg2, Deps{}, "g", ""); err != nil {
		t.Fatalf("control: %v", err)
	}
	inner := filepath.Join(dir, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, ProfileMarkerName), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = Launch(context.Background(), cfg2, Deps{}, "g", "")
	if err == nil || !strings.HasPrefix(err.Error(), "launch: purge throwaway profile: ") || !strings.Contains(err.Error(), "contains another profiles root or profile") {
		t.Errorf("managed: %v", err)
	}
}

// A launch whose profile folder cannot be made or marked says which step failed.
func TestLaunchManagedFolderWriteRefusalSentences(t *testing.T) {
	needNotRoot(t)
	origPF, origExec, origIU := launchPreFlight, launchExec, launchProfileInUse
	t.Cleanup(func() { launchPreFlight, launchExec, launchProfileInUse = origPF, origExec, origIU })
	launchExec = func(context.Context, string, ...string) error { return nil }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	mk := func(t *testing.T) (Config, string, string) {
		home := tempHome(t)
		root := filepath.Join(home, "profiles")
		markRoot(t, root)
		dir := filepath.Join(root, "hat-g")
		cfg := testConfig()
		cfg.BinaryPath = fakeProgram(t, "")
		cfg.ManagedRoot = root
		cfg.InstallationID = testInstallationID
		cfg.DefaultHat = "g"
		cfg.Hats = []Hat{{Name: "g", ProfileDir: dir, Durability: "durable"}}
		return cfg, root, dir
	}
	// the root takes no new folder
	cfg, root, _ := mk(t)
	must(t, os.Chmod(root, 0o500))
	err := Launch(context.Background(), cfg, Deps{}, "g", "")
	must(t, os.Chmod(root, 0o700))
	if err == nil || !strings.HasPrefix(err.Error(), `launch: create profile dir for hat "g": `) {
		t.Errorf("create: %v", err)
	}
	// the empty folder takes no marker
	cfg, _, dir := mk(t)
	must(t, os.Mkdir(dir, 0o700))
	must(t, os.Chmod(dir, 0o500))
	err = Launch(context.Background(), cfg, Deps{}, "g", "")
	must(t, os.Chmod(dir, 0o700))
	if err == nil || !strings.HasPrefix(err.Error(), `launch: write profile marker for hat "g": `) {
		t.Errorf("marker: %v", err)
	}
	// control
	cfg, _, _ = mk(t)
	if err := Launch(context.Background(), cfg, Deps{}, "g", ""); err != nil {
		t.Errorf("control: %v", err)
	}
}

// An empty profiles root with no marker that cannot be written to is refused with its own sentence.
func TestLaunchRootMarkerWriteRefusalSentence(t *testing.T) {
	needNotRoot(t)
	origPF, origExec, origIU := launchPreFlight, launchExec, launchProfileInUse
	t.Cleanup(func() { launchPreFlight, launchExec, launchProfileInUse = origPF, origExec, origIU })
	launchExec = func(context.Context, string, ...string) error { return nil }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	must(t, os.Mkdir(root, 0o700))
	must(t, os.Chmod(root, 0o500))
	cfg := testConfig()
	cfg.BinaryPath = fakeProgram(t, "")
	cfg.ManagedRoot = root
	cfg.InstallationID = testInstallationID
	cfg.DefaultHat = "g"
	cfg.Hats = []Hat{{Name: "g", ProfileDir: filepath.Join(root, "hat-g"), Durability: "durable"}}
	err := Launch(context.Background(), cfg, Deps{}, "g", "")
	must(t, os.Chmod(root, 0o700))
	if err == nil || !strings.HasPrefix(err.Error(), "launch: write root marker: ") {
		t.Errorf("got %v", err)
	}
}
