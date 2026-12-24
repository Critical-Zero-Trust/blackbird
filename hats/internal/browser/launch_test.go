package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFindBinary_CatalogPath verifies that a configured binary_path that exists
// is returned directly.
func TestFindBinary_CatalogPath(t *testing.T) {
	// Create a temp executable to simulate the Chrome binary.
	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "Google Chrome")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("create fake binary: %v", err)
	}

	cfg := testConfig()
	cfg.BinaryPath = fakeBin

	got, err := FindBinary(cfg)
	if err != nil {
		t.Fatalf("FindBinary: %v", err)
	}
	if got != fakeBin {
		t.Errorf("FindBinary: want %q, got %q", fakeBin, got)
	}
}

// TestFindBinary_ErrorContainsBinaryPathHint verifies that the error message
// includes a helpful hint about setting browser.binary_path. We trigger this
// by using a Config with an explicitly set (non-existent) path that forces the
// error path — but only if Chrome is NOT actually installed at the discovered
// locations. When Chrome IS installed (CI or dev Mac), FindBinary will succeed
// from the standard path, so we skip the "error path" assertion and only verify
// the hint message format via a direct string check on the helper.
func TestFindBinary_ErrorContainsBinaryPathHint(t *testing.T) {
	// Directly test that the error produced when all paths are absent
	// mentions "browser.binary_path". Build a minimal Config with a
	// non-existent binary_path to exercise the error branch on a system
	// that may or may not have Chrome.
	cfg := testConfig()
	// Use a path known to not exist (random unique tempdir sub-path).
	tmpDir := t.TempDir()
	cfg.BinaryPath = filepath.Join(tmpDir, "nonexistent", "Google Chrome")

	_, err := FindBinary(cfg)
	// If Chrome is installed at /Applications or ~/Applications, FindBinary
	// will succeed — that's correct behavior. We only check the error message
	// when an error IS returned.
	// The product's hint names the key as "`binary_path` under `browser:`"; the dotted spelling never appears.
	if err != nil && !(strings.Contains(err.Error(), "`binary_path` under `browser:`") && strings.Contains(err.Error(), "binary_path in the configuration, not found")) {
		t.Errorf("error should tell the reader to set `binary_path` under `browser:`, and name the path tried, got: %v", err)
	}
}

// TestFindBinary_NilBrowser verifies error when browser: block is absent.
func TestFindBinary_NilBrowser(t *testing.T) {
	cfg := testConfig()
	cfg.Configured = false

	_, err := FindBinary(cfg)
	if err == nil {
		t.Error("expected error for nil browser block, got nil")
	}
}

// TestBuildLaunchArgs_BasicArgOrder verifies the canonical argument order:
// --user-data-dir, --no-first-run, --disable-sync, [extra flags], [url].
func TestBuildLaunchArgs_BasicArgOrder(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{"--no-first-run", "--disable-sync"} // standard defaults

	group := Hat{
		Name:       "managed-throwaway",
		ProfileDir: "/tmp/test-profile",
	}
	profileDir := "/tmp/test-profile"
	url := "https://wan.example.invalid/path"

	args := BuildLaunchArgs(cfg, group, profileDir, url)

	if len(args) < 4 {
		t.Fatalf("expected at least 4 args, got %d: %v", len(args), args)
	}
	if args[0] != "--user-data-dir="+profileDir {
		t.Errorf("args[0]: want %q, got %q", "--user-data-dir="+profileDir, args[0])
	}
	if args[1] != "--no-first-run" {
		t.Errorf("args[1]: want --no-first-run, got %q", args[1])
	}
	if args[2] != "--disable-sync" {
		t.Errorf("args[2]: want --disable-sync, got %q", args[2])
	}
	// URL must be last.
	if args[len(args)-1] != url {
		t.Errorf("last arg: want %q (URL), got %q", url, args[len(args)-1])
	}
}

// TestBuildLaunchArgs_NoURL verifies that when no url is given, the only URL
// appended is the start page tab (carrying ?instance).
func TestBuildLaunchArgs_NoURL(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{}
	group := Hat{Name: "test", ProfileDir: "/tmp/p"}

	args := BuildLaunchArgs(cfg, group, "/tmp/p", "")
	if !strings.Contains(strings.Join(args, " "), "?instance=test") {
		t.Fatalf("with Names.StartPageParam set the start page carries it; args=%v", args)
	}

	var urls []string
	for _, a := range args {
		if strings.HasPrefix(a, "http://") || strings.HasPrefix(a, "https://") {
			urls = append(urls, a)
		}
	}
	if len(urls) != 1 {
		t.Fatalf("expected exactly 1 URL arg (the homepage instruction tab), got %d: %v", len(urls), urls)
	}
	if !strings.Contains(urls[0], "?instance=test") {
		t.Errorf("the sole URL should be the homepage instruction tab tagged with the instance; got %q", urls[0])
	}
}

// TestBuildLaunchArgs_ExtraLaunchFlags verifies that extra launch_flags from
// the configuration are appended after the fixed flags and before the URL.
func TestBuildLaunchArgs_ExtraLaunchFlags(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{"--no-first-run", "--disable-sync", "--incognito"}
	group := Hat{Name: "test", ProfileDir: "/tmp/p"}

	args := BuildLaunchArgs(cfg, group, "/tmp/p", "https://example.com")

	// --incognito should appear between the fixed flags and the URL.
	incognitoIdx := -1
	urlIdx := -1
	for i, a := range args {
		if a == "--incognito" {
			incognitoIdx = i
		}
		if a == "https://example.com" {
			urlIdx = i
		}
	}
	if incognitoIdx < 0 {
		t.Error("--incognito flag missing from args")
	}
	if urlIdx < 0 {
		t.Error("URL missing from args")
	}
	if urlIdx < incognitoIdx {
		t.Error("URL should come after extra launch flags")
	}
}

// TestBuildLaunchArgs_NoDuplicateFixedFlags verifies that --no-first-run and
// --disable-sync from the configured launch_flags are deduplicated.
func TestBuildLaunchArgs_NoDuplicateFixedFlags(t *testing.T) {
	cfg := testConfig()
	// These are already in the fixed set — should not be duplicated.
	cfg.LaunchFlags = []string{"--no-first-run", "--disable-sync"}
	group := Hat{Name: "test", ProfileDir: "/tmp/p"}

	args := BuildLaunchArgs(cfg, group, "/tmp/p", "")

	count := map[string]int{}
	for _, a := range args {
		count[a]++
	}
	if count["--no-first-run"] > 1 {
		t.Errorf("--no-first-run duplicated: appears %d times", count["--no-first-run"])
	}
	if count["--disable-sync"] > 1 {
		t.Errorf("--disable-sync duplicated: appears %d times", count["--disable-sync"])
	}
}

// TestBuildLaunchArgs_GroupLaunchFlags verifies that per-group launch_flags
// land in the args, AFTER the global browser.launch_flags — this lets one
// group have its own --proxy-server without changing the others.
func TestBuildLaunchArgs_GroupLaunchFlags(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{"--incognito"}
	group := Hat{
		Name:        "host-b",
		ProfileDir:  "/tmp/p",
		LaunchFlags: []string{"--proxy-server=socks5://127.0.0.1:1080"},
	}

	args := BuildLaunchArgs(cfg, group, "/tmp/p", "https://example.com")

	globalIdx, groupIdx, urlIdx := -1, -1, -1
	for i, a := range args {
		switch a {
		case "--incognito":
			globalIdx = i
		case "--proxy-server=socks5://127.0.0.1:1080":
			groupIdx = i
		case "https://example.com":
			urlIdx = i
		}
	}
	if globalIdx < 0 {
		t.Fatal("global --incognito flag missing from args")
	}
	if groupIdx < 0 {
		t.Fatal("group --proxy-server flag missing from args")
	}
	if urlIdx < 0 {
		t.Fatal("URL missing from args")
	}
	if groupIdx < globalIdx {
		t.Error("group launch_flags should come AFTER global browser.launch_flags")
	}
	if urlIdx < groupIdx {
		t.Error("URL should come after group launch_flags")
	}
}

// TestBuildLaunchArgs_GroupLaunchFlagsOnlyAffectThatGroup verifies a flag set
// via one group's launch_flags does NOT leak into a different group's args —
// the whole point of the group flags (a global browser.launch_flags flag hits every
// group; a per-group flag must not).
func TestBuildLaunchArgs_GroupLaunchFlagsOnlyAffectThatGroup(t *testing.T) {
	cfg := testConfig()
	groupA := Hat{Name: "host-b", ProfileDir: "/tmp/a", LaunchFlags: []string{"--proxy-server=socks5://127.0.0.1:1080"}}
	groupB := Hat{Name: "other", ProfileDir: "/tmp/b"}

	argsA := BuildLaunchArgs(cfg, groupA, "/tmp/a", "")
	argsB := BuildLaunchArgs(cfg, groupB, "/tmp/b", "")

	foundInA := false
	for _, a := range argsA {
		if a == "--proxy-server=socks5://127.0.0.1:1080" {
			foundInA = true
		}
	}
	if !foundInA {
		t.Fatal("group A's own launch_flags must appear in group A's args")
	}
	for _, a := range argsB {
		if a == "--proxy-server=socks5://127.0.0.1:1080" {
			t.Error("group A's launch_flags leaked into group B's args")
		}
	}
}

// TestBuildLaunchArgs_GroupLaunchFlagsDedupAgainstFixedAndGlobal verifies the
// dedup guard covers a group flag colliding with EITHER a fixed flag or an
// already-appended global browser.launch_flags entry.
func TestBuildLaunchArgs_GroupLaunchFlagsDedupAgainstFixedAndGlobal(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{"--incognito"}
	group := Hat{
		Name:       "test",
		ProfileDir: "/tmp/p",
		// Both collide: one with a fixed flag, one with the global flag above.
		LaunchFlags: []string{"--no-first-run", "--incognito"},
	}

	args := BuildLaunchArgs(cfg, group, "/tmp/p", "")

	count := map[string]int{}
	for _, a := range args {
		count[a]++
	}
	if count["--no-first-run"] > 1 {
		t.Errorf("--no-first-run duplicated via group.launch_flags: appears %d times", count["--no-first-run"])
	}
	if count["--incognito"] > 1 {
		t.Errorf("--incognito duplicated via group.launch_flags colliding with global: appears %d times", count["--incognito"])
	}
}

// TestEnsureProfileDir_CreatesAt0700 verifies that the directory is created with 0700 perms.
func TestEnsureProfileDir_CreatesAt0700(t *testing.T) {
	tmpDir := t.TempDir()
	profileDir := filepath.Join(tmpDir, "browser-profile", "throwaway")

	if err := EnsureProfileDir(profileDir); err != nil {
		t.Fatalf("EnsureProfileDir: %v", err)
	}

	info, err := os.Stat(profileDir)
	if err != nil {
		t.Fatalf("stat profile dir: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("profile dir perm: want 0700, got %04o", info.Mode().Perm())
	}
}

// TestEnsureProfileDir_FixesPermissions verifies that an existing directory
// with wrong permissions is corrected to 0700.
func TestEnsureProfileDir_FixesPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	profileDir := filepath.Join(tmpDir, "bad-perms")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := EnsureProfileDir(profileDir); err != nil {
		t.Fatalf("EnsureProfileDir: %v", err)
	}

	info, err := os.Stat(profileDir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("profile dir perm after fix: want 0700, got %04o", info.Mode().Perm())
	}
}

// TestEnsureProfileDir_EmptyPath errors on empty path.
func TestEnsureProfileDir_EmptyPath(t *testing.T) {
	if err := EnsureProfileDir(""); err == nil {
		t.Error("expected error for empty profile_dir, got nil")
	}
}

// TestSanitizeURLForLog strips path and query, returning scheme+host only.
func TestSanitizeURLForLog(t *testing.T) {
	cases := []struct {
		url  string
		want string
	}{
		{"", "(homepage)"},
		{"https://wan.example.invalid", "https://wan.example.invalid"},
		{"https://wan.example.invalid/some/path", "https://wan.example.invalid"},
		{"https://wan.example.invalid/p?query=secret", "https://wan.example.invalid"},
	}
	for _, c := range cases {
		got := SanitizeURLForLog(c.url)
		if got != c.want {
			t.Errorf("SanitizeURLForLog(%q): want %q, got %q", c.url, c.want, got)
		}
	}
}

// TestExpandHome verifies tilde expansion.
func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := expandHome("~/test/path")
	if !strings.HasPrefix(got, home) {
		t.Errorf("expandHome: want prefix %q, got %q", home, got)
	}
	if expandHome("/absolute/path") != "/absolute/path" {
		t.Error("expandHome should not modify absolute paths")
	}
}

// TestSafeToPurge guards the throwaway-purge destructive path: only a
// legacy-browser managed-profile dir may be RemoveAll'd; home/root/relative/
// shallow paths must be refused.
func TestSafeToPurge(t *testing.T) {
	home := tempHome(t)
	safe := []string{
		filepath.Join(home, "Library", "Application Support", "legacy-browser", "throwaway"),
		filepath.Join(home, "Library", "Application Support", "legacy-browser", "group-work"),
		filepath.Join(home, "synthetic", "Library", "Application Support", "legacy-browser", "throwaway"),
	}
	for _, d := range safe {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if !safeToPurge(d) {
			t.Errorf("safeToPurge(%q) = false, want true", d)
		}
	}
	uncreated := filepath.Join(home, "uncreated", "Library", "Application Support", "legacy-browser", "throwaway")
	if !safeToPurge(uncreated) {
		t.Errorf("safeToPurge(%q) = false, want true for uncreated profile", uncreated)
	}
	unsafe := []string{
		"", "/", ".", "relative/path/legacy-browser/x",
		home,
		filepath.Join(home, "Documents", "important"),
		"/legacy-browser", // too shallow
	}
	for _, d := range unsafe {
		if safeToPurge(d) {
			t.Errorf("safeToPurge(%q) = true, want false (destructive-path guard)", d)
		}
	}
}

// ── throwaway purge liveness gate ─────────────────────
// Regression cover for: purging a throwaway profile while Chrome is ALREADY
// running on it deleted SingletonLock/SingletonSocket/SingletonCookie, so the
// next `Chrome --user-data-dir=X <url>` could not hand the URL to the live
// window — it started an independent instance instead and the tab never
// appeared.

// sessionMarkers are the files whose survival across a Launch is the whole point
// of the fix. The three Singleton* files are Chrome's IPC rendezvous for handing a
// URL to an already-running window; Default/Cookies stands in for live session
// state. All four sit at paths Launch does NOT recreate, so their presence after
// Launch returns is an unambiguous "the purge did not run".
var sessionMarkers = []string{"SingletonLock", "SingletonSocket", "SingletonCookie", "Default/Cookies"}

// newTestProfileDir builds a temp dir that satisfies safeToPurge (must sit under
// a "legacy-browser" parent at sufficient depth), seeded with sessionMarkers.
func newTestProfileDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Application Support", fullTestNames().LegacyFolder, "group-test")
	if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
		t.Fatalf("mkdir profile: %v", err)
	}
	for _, f := range sessionMarkers {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatalf("seed %s: %v", f, err)
		}
	}
	return dir
}

// launchRecorder is what a Launch test asserts on: the arguments the Chrome spawn
// seam was called with (nil if it was never reached).
type launchRecorder struct {
	calls int
	path  string
	args  []string
}

func (r *launchRecorder) hasArg(want string) bool {
	for _, a := range r.args {
		if a == want {
			return true
		}
	}
	return false
}

// runLaunch drives Launch itself over a one-group configuration, with the three package
// seams stubbed: liveness (inUse), pre-flight (always OK — the real one shells out
// to `security find-identity`), and the Chrome spawn (recorded, never exec'd).
// Everything else — the throwaway gate, EnsureProfileDir, seedProfileName, arg
// assembly — is the real production code path.
func runLaunch(t *testing.T, profileDir, durability, url string, inUse bool) (*launchRecorder, error) {
	t.Helper()

	fakeChrome := filepath.Join(t.TempDir(), "Google Chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("create fake binary: %v", err)
	}

	cfg := testConfig()
	cfg.BinaryPath = fakeChrome
	cfg.DefaultHat = "group-test"
	cfg.Hats = []Hat{{
		Name:       "group-test",
		ProfileDir: profileDir,
		Durability: durability,
	}}

	origInUse, origPreFlight, origExec := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() {
		launchProfileInUse, launchPreFlight, launchExec = origInUse, origPreFlight, origExec
	})

	rec := &launchRecorder{}
	launchProfileInUse = func(string) (bool, string) { return inUse, heldRunning }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error {
		return nil
	}
	launchExec = func(_ context.Context, path string, args ...string) error {
		rec.calls++
		rec.path = path
		rec.args = args
		return nil
	}

	err := Launch(context.Background(), cfg, Deps{}, "group-test", url)
	return rec, err
}

func TestThrowawayPurge_SkippedWhenProfileInUse(t *testing.T) {
	dir := newTestProfileDir(t)
	const url = "https://wan.example.invalid/some/path"

	rec, err := runLaunch(t, dir, "throwaway", url, true)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	// Joining a session already in flight: nothing may be removed. If any singleton
	// file is gone, the new Chrome cannot find the live browser, starts standalone,
	// and the user's click silently opens nothing.
	for _, f := range sessionMarkers {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s was removed while the profile was in use: %v", f, err)
		}
	}
	// And the URL must still reach Chrome — skipping the purge must not skip the launch.
	if rec.calls != 1 {
		t.Fatalf("Chrome spawn: want 1 invocation, got %d", rec.calls)
	}
	if !rec.hasArg(url) {
		t.Errorf("Chrome was not handed the URL %q; args = %v", url, rec.args)
	}
	if !rec.hasArg("--user-data-dir=" + dir) {
		t.Errorf("Chrome was not pointed at the live profile dir; args = %v", rec.args)
	}
}

func TestThrowawayPurge_RunsWhenProfileIdle(t *testing.T) {
	tempHome(t)
	dir := newTestProfileDir(t)

	rec, err := runLaunch(t, dir, "throwaway", "https://wan.example.invalid/some/path", false)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	// No live session → throwaway semantics hold: the session starts empty. Launch
	// recreates the dir itself (EnsureProfileDir + seedProfileName), so the proof is
	// that every seeded marker is gone, not that the dir is.
	for _, f := range sessionMarkers {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s survived the purge (stat err=%v) — throwaway groups must start clean", f, err)
		}
	}
	if rec.calls != 1 {
		t.Fatalf("Chrome spawn: want 1 invocation, got %d", rec.calls)
	}
}

func TestThrowawayPurge_DurableNeverPurged(t *testing.T) {
	// Durability is the outer gate: a durable profile is persistent by design and
	// must survive regardless of whether Chrome currently holds it.
	for _, inUse := range []bool{true, false} {
		dir := newTestProfileDir(t)
		rec, err := runLaunch(t, dir, "durable", "https://wan.example.invalid/some/path", inUse)
		if err != nil {
			t.Fatalf("Launch (inUse=%v): %v", inUse, err)
		}
		for _, f := range sessionMarkers {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Errorf("durable profile lost %s (inUse=%v): %v", f, inUse, err)
			}
		}
		if rec.calls != 1 {
			t.Errorf("Chrome spawn (inUse=%v): want 1 invocation, got %d", inUse, rec.calls)
		}
	}
}

func TestThrowawayPurge_DefaultsToInUseCheck(t *testing.T) {
	// The gate must default to the real, fail-safe process check — not to a
	// permissive stub that would reintroduce the bug.
	if launchProfileInUse == nil {
		t.Fatal("launchProfileInUse is nil — Launch would panic before purging")
	}
	dir := filepath.Join(t.TempDir(), fullTestNames().LegacyFolder, "definitely-not-running")
	if held, _ := launchProfileInUse(dir); held {
		t.Error("a profile dir no Chrome holds reported in-use; the gate would never purge")
	}
	// The other two seams must likewise default to production, or Launch would
	// silently not pre-flight / not start Chrome.
	if launchPreFlight == nil || launchExec == nil {
		t.Fatal("launchPreFlight/launchExec seam is nil — Launch would panic")
	}
}

// TestBuildLaunchArgs_InstanceIdentity covers the frame-color flag, the
// homepage instruction tab carrying ?instance, and the order of the tabs.
func TestBuildLaunchArgs_InstanceIdentity(t *testing.T) {
	cfg := Config{
		Configured: true,
		StartPage:  "http://127.0.0.1:8080/",
		Names:      Names{StartPageParam: "instance"},
		Hats: []Hat{
			{Name: "managed-throwaway", Durability: "throwaway"}, // palette[0] = 200,40,40
			{Name: "work", Durability: "durable", ThemeColor: "40,90,200"},
		},
	}
	join := func(a []string) string { return strings.Join(a, " ") }
	indexOf := func(a []string, want string) int {
		for i, v := range a {
			if v == want {
				return i
			}
		}
		return -1
	}

	// Throwaway group, with a resource URL → theme(palette) + homepage?instance + resource.
	a := BuildLaunchArgs(cfg, cfg.Hats[0], "/tmp/p", "https://x.invalid/app")
	s := join(a)
	if !strings.Contains(s, "--install-autogenerated-theme=200,40,40") {
		t.Errorf("missing palette frame color flag; args=%v", a)
	}
	if !strings.Contains(s, "http://127.0.0.1:8080/?instance=managed-throwaway") {
		t.Errorf("missing homepage instruction tab; args=%v", a)
	}
	// homepage tab must come before the resource tab.
	hi, ri := indexOf(a, "http://127.0.0.1:8080/?instance=managed-throwaway"), indexOf(a, "https://x.invalid/app")
	if hi < 0 || ri < 0 || hi > ri {
		t.Errorf("homepage tab must precede the resource tab; args=%v", a)
	}

	// Durable group with explicit theme_color, no resource → theme + homepage tab only.
	b := BuildLaunchArgs(cfg, cfg.Hats[1], "/tmp/w", "")
	sb := join(b)
	if !strings.Contains(sb, "--install-autogenerated-theme=40,90,200") {
		t.Errorf("missing explicit frame color; args=%v", b)
	}
	if !strings.Contains(sb, "?instance=work") {
		t.Errorf("missing homepage instance tag; args=%v", b)
	}
}

// --- Strict binary_path and quiet browser output ---

func strictCfg(path string) Config {
	c := testConfig()
	c.BinaryPath = path
	c.StrictBinaryPath = true
	return c
}

func TestFindBinary_StrictPath(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	if err := os.WriteFile(good, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	noexec := filepath.Join(dir, "noexec")
	if err := os.WriteFile(noexec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, path, errPart string
	}{
		{"valid", good, ""},
		{"symlink to valid", link, ""},
		{"missing", filepath.Join(dir, "absent"), "does not exist"},
		{"directory", dir, "not a regular file"},
		{"not executable", noexec, "not executable"},
	}
	for _, c := range cases {
		got, err := FindBinary(strictCfg(c.path))
		if c.errPart == "" {
			if err != nil || got != c.path {
				t.Errorf("%s: got %q, %v", c.name, got, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.errPart) || !strings.Contains(err.Error(), c.path) {
			t.Errorf("%s: want error naming the path and %q, got %q, %v", c.name, c.errPart, got, err)
		}
	}
}

// With the flag off a wrong binary_path still falls through to the standard
// search (the historical behaviour), and the
// result is exactly the standard location. Strict mode refuses the same path.
func TestFindBinary_NonStrictKeepsFallback(t *testing.T) {
	home := tempHome(t)
	system := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	want := system
	if _, err := os.Stat(system); err != nil {
		want = filepath.Join(home, "Applications", "Google Chrome.app", "Contents", "MacOS", "Google Chrome")
		if err := os.MkdirAll(filepath.Dir(want), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(t.TempDir(), "absent")
	c := testConfig()
	c.BinaryPath = missing
	got, err := FindBinary(c)
	if err != nil || got != want {
		t.Errorf("non-strict fallback: got %q, %v; want %q", got, err, want)
	}
	if got, serr := FindBinary(strictCfg(missing)); serr == nil || got != "" ||
		!strings.Contains(serr.Error(), "does not exist") || strings.Contains(serr.Error(), "searched") {
		t.Errorf("strict mode must refuse without falling back: %q, %v", got, serr)
	}
}

// A bare name must not be left to exec's PATH search: the file validated is the
// file that runs. Negative control: another executable of the same name is on PATH.
func TestFindBinary_StrictBareNameIsNotPathSearched(t *testing.T) {
	cwdDir := t.TempDir()
	pathDir := t.TempDir()
	write := func(dir, marker string) {
		if err := os.WriteFile(filepath.Join(dir, "chrome"), []byte("#!/bin/sh\necho "+marker+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(cwdDir, "VALIDATED")
	write(pathDir, "FROM-PATH")
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(cwdDir)

	got, err := FindBinary(strictCfg("chrome"))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("strict result must be absolute, got %q", got)
	}
	out, err := exec.Command(got).Output()
	if err != nil || strings.TrimSpace(string(out)) != "VALIDATED" {
		t.Errorf("ran the wrong binary: %q, %v", out, err)
	}
	// Control: the unresolved bare name does run the PATH one.
	if out, err := exec.Command("chrome").Output(); err == nil && strings.TrimSpace(string(out)) != "FROM-PATH" {
		t.Errorf("control broken: bare name ran %q", out)
	}
}

// An execute bit that does not apply to the current user is not executable.
func TestFindBinary_StrictRejectsFileUserCannotExecute(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can execute any file with an execute bit")
	}
	p := filepath.Join(t.TempDir(), "other-only")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o611); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o611); err != nil {
		t.Fatal(err)
	}
	// 0o611: owner rw-, group --x, other --x; the owner has no execute right.
	_, err := FindBinary(strictCfg(p))
	if err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Errorf("want not executable, got %v", err)
	}
}

func TestFindBinary_StrictEmptyPathUsesStandardSearch(t *testing.T) {
	tempHome(t)
	c := testConfig()
	c.StrictBinaryPath = true
	c.BinaryPath = ""
	if _, err := FindBinary(c); err != nil && !strings.Contains(err.Error(), "Chrome binary not found; searched") {
		t.Errorf("empty path must keep the standard search: %v", err)
	}
}

// captureProcessOutput redirects the process's stdout and stderr to files for the
// duration of fn and returns what reached them.
func captureProcessOutput(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "captured"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	oo, oe := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	func() {
		defer func() { os.Stdout, os.Stderr = oo, oe }()
		fn()
	}()
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func noisyBrowser(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "noisy")
	script := "#!/bin/sh\necho OUT-NOISE\necho ERR-NOISE >&2\n: > \"$0.done\"\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// waitNoise waits until the noisy browser has printed everything (a busy machine can take longer
// than the half second after which a spawn returns), so that a check does not look too early.
func waitNoise(t *testing.T, p string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if os.Remove(p+".done") == nil {
			return
		}
	}
	t.Error("the noisy browser did not finish in 30 seconds")
}

func TestSpawnChrome_QuietKeepsParentOutputClean(t *testing.T) {
	p := noisyBrowser(t)
	got := captureProcessOutput(t, func() {
		if err := spawnChromeQuiet(context.Background(), p); err != nil {
			t.Errorf("quiet spawn: %v", err)
		}
		waitNoise(t, p)
	})
	if got != "" {
		t.Errorf("quiet spawn leaked output to the parent: %q", got)
	}
	// Negative control: the historical spawn does reach the parent's streams.
	got = captureProcessOutput(t, func() {
		if err := spawnChromeDetached(context.Background(), p); err != nil {
			t.Errorf("default spawn: %v", err)
		}
		waitNoise(t, p)
	})
	if !strings.Contains(got, "OUT-NOISE") || !strings.Contains(got, "ERR-NOISE") {
		t.Errorf("control: default spawn should reach the parent's streams, got %q", got)
	}
}

func TestLaunch_QuietFlagSelectsQuietSpawn(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		orig, origQ, origPF, origIU := launchExec, launchExecQuiet, launchPreFlight, launchProfileInUse
		t.Cleanup(func() { launchExec, launchExecQuiet, launchPreFlight, launchProfileInUse = orig, origQ, origPF, origIU })
		var plain, q int
		launchExec = func(context.Context, string, ...string) error { plain++; return nil }
		launchExecQuiet = func(context.Context, string, ...string) error { q++; return nil }
		launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
		launchProfileInUse = func(string) (bool, string) { return false, "" }

		fake := filepath.Join(t.TempDir(), "chrome")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg := testConfig()
		cfg.BinaryPath = fake
		cfg.QuietBrowserOutput = quiet
		cfg.DefaultHat = "g"
		cfg.Hats = []Hat{{Name: "g", ProfileDir: newTestProfileDir(t), Durability: "durable"}}
		if err := Launch(context.Background(), cfg, Deps{}, "g", ""); err != nil {
			t.Fatalf("Launch: %v", err)
		}
		if quiet && (q != 1 || plain != 0) || !quiet && (q != 0 || plain != 1) {
			t.Errorf("quiet=%v: plain=%d quiet=%d", quiet, plain, q)
		}
	}
}

// With no Names.StartPageParam (the neutral default) the start page URL is used as given.
func TestBuildLaunchArgs_NoStartPageParam(t *testing.T) {
	cfg := testConfig()
	cfg.Names.StartPageParam = ""
	args := BuildLaunchArgs(cfg, Hat{Name: "test", ProfileDir: "/tmp/p"}, "/tmp/p", "")
	found := false
	for _, a := range args {
		if a == cfg.StartPage {
			found = true
		}
		if strings.Contains(a, "?") && strings.HasPrefix(a, "http") {
			t.Errorf("unexpected query on a URL argument: %q", a)
		}
	}
	if !found {
		t.Errorf("the start page %q is not among the arguments %v", cfg.StartPage, args)
	}
}
