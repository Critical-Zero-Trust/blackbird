package browser

// reapselftest_test.go — tests for the double-blind reaper self-test harness.
//
// Key tests:
//   - TestRunReapSelfTest_AllPass: runs the real ReapThrowaway through the harness
//     and expects zero failures (positive path).
//   - TestSelfTest_DetectsMissedCleanup: injects a STUB reaper that purges nothing,
//     and asserts the grader fires missed_cleanup for tw-idle/adversarial conditions
//     (proves the harness can actually catch a miss — a harness that can't fail is
//     worthless).
//   - TestProfileInUse_RealDecoy: spawns a real decoy process and proves that
//     profileInUse returns true for the held dir and false for an unheld dir.

import (
	"errors"
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunReapSelfTest_AllPass runs the harness with the REAL ReapThrowaway and
// expects all rounds to pass (zero failures).
//
// HERMETICITY GUARD: this test can spawn a real decoy OS
// process (via plantPopulation's condTwInUse branch, os/exec /bin/sh) and
// enumerate the live process table with `ps awwx` through the real
// profileInUse. It cannot reach real Mac browser data (the sandbox is
// os.MkdirTemp-isolated), but it does touch real Mac process state, so it is
// skip-guarded out of the default `go test ./...` run. Set
// ALLOW_LIVE_PROCESS_TESTS=1 to opt in.
func TestRunReapSelfTest_AllPass(t *testing.T) {
	if os.Getenv("ALLOW_LIVE_PROCESS_TESTS") == "" {
		t.Skip("skipped by default (hermeticity guard): may spawn a real decoy OS process and scan the live process table via `ps awwx`; set ALLOW_LIVE_PROCESS_TESTS=1 to run")
	}
	report, err := RunReapSelfTest(SelfTestOpts{
		Rounds:    3,
		Seed:      12345, // fixed seed for reproducibility
		MinGroups: 4,
		MaxGroups: 7,
	})
	if err != nil {
		t.Errorf("RunReapSelfTest returned error: %v", err)
	}
	if len(report.Failures) > 0 {
		for _, f := range report.Failures {
			t.Errorf("failure: round=%d group=%s condition=%s kind=%s detail=%s",
				f.Round, f.Group, f.Condition, f.Kind, f.Detail)
		}
	}
	if report.Passed != report.Rounds {
		t.Errorf("passed=%d, want %d", report.Passed, report.Rounds)
	}
}

// TestSelfTest_DetectsMissedCleanup injects a stub reaper that purges NOTHING and
// asserts the grader reports missed_cleanup for throwaway-idle and adversarial
// entries. This is the negative test: it proves the harness actually catches a miss.
//
// HERMETICITY GUARD: shares plantPopulation with the AllPass
// test above and can likewise spawn a real decoy OS process / shell to `ps
// awwx`. Skip-guarded for the same reason; set
// ALLOW_LIVE_PROCESS_TESTS=1 to opt in.
func TestSelfTest_DetectsMissedCleanup(t *testing.T) {
	if os.Getenv("ALLOW_LIVE_PROCESS_TESTS") == "" {
		t.Skip("skipped by default (hermeticity guard): may spawn a real decoy OS process and scan the live process table via `ps awwx`; set ALLOW_LIVE_PROCESS_TESTS=1 to run")
	}
	// stubReap is a reap function that deliberately purges nothing.
	stubReap := func(cat Config, _ Deps, inUse func(string) bool) []string {
		return nil // purge nothing — every throwaway survives
	}

	report, err := RunReapSelfTest(SelfTestOpts{
		Rounds:    2,
		Seed:      99999,
		MinGroups: 6, // guarantee all 6 conditions per round (exactly the guaranteed set)
		MaxGroups: 6,
		ReapFn:    stubReap,
	})

	// Expect an error because the stub causes misses.
	if err == nil {
		t.Fatal("expected error from RunReapSelfTest with stub reaper, got nil — harness did not catch the miss")
	}

	// Check that we have missed_cleanup failures for the expected conditions.
	missedConditions := map[string]bool{}
	for _, f := range report.Failures {
		if f.Kind == "missed_cleanup" {
			missedConditions[f.Condition] = true
		}
	}

	// tw-idle and adversarial are the two conditions the reaper SHOULD wipe.
	// With the stub, both should appear as missed_cleanup.
	for _, cond := range []string{condTwIdle, condAdversarial} {
		if !missedConditions[cond] {
			t.Errorf("expected missed_cleanup for condition %q, but not found in failures: %v",
				cond, report.Failures)
		}
	}

	// Sanity: tw-inuse, dur-idle, oot, symlink-oot should NOT be missed_cleanup
	// (they were not expected to be wiped, so the stub not wiping them is correct).
	for _, f := range report.Failures {
		if f.Kind == "missed_cleanup" {
			if f.Condition == condTwInUse || f.Condition == condDurIdle ||
				f.Condition == condOOT || f.Condition == condSymlinkOOT {
				t.Errorf("unexpected missed_cleanup for condition %q (should never be expected-wiped): %s",
					f.Condition, f.Detail)
			}
		}
	}
}

// TestProfileInUse_RealDecoy proves that the ps-based profileInUse correctly
// detects a real decoy process holding a --user-data-dir and returns false for
// an unheld directory.
//
// HERMETICITY GUARD: spawns a real /bin/sh decoy process and
// scans the live process table with `ps awwx`/`profileInUse`. Skip-guarded by
// default; set ALLOW_LIVE_PROCESS_TESTS=1 to opt in.
func TestProfileInUse_RealDecoy(t *testing.T) {
	if os.Getenv("ALLOW_LIVE_PROCESS_TESTS") == "" {
		t.Skip("skipped by default (hermeticity guard): spawns a real decoy OS process and scans the live process table via `ps awwx`; set ALLOW_LIVE_PROCESS_TESTS=1 to run")
	}
	dir := t.TempDir()

	// Spawn a real decoy whose argv includes --user-data-dir=<dir>.
	// The while loop keeps the /bin/sh process alive (no exec into subprocess) so
	// its argv — including --user-data-dir — appears in `ps awwx -o command=`.
	cmd := exec.Command("/bin/sh", "-c", "while :; do sleep 1; done",
		"decoy-chrome", "--user-data-dir="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatalf("spawn decoy: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	// Give the process a moment to appear in ps output.
	// The while-loop shell is the process itself — no exec into a subprocess —
	// so it appears in ps almost immediately. A brief poll covers any latency.
	for i := 0; i < 20; i++ {
		if profileInUse(dir) {
			break
		}
		_ = exec.Command("true").Run() // yield
	}

	if !profileInUse(dir) {
		t.Error("profileInUse should return true for dir held by a live decoy process")
	}

	// Unheld dir — must not be detected as in-use.
	other := filepath.Join(t.TempDir(), "not-held")
	if profileInUse(other) {
		t.Error("profileInUse should return false for a dir not held by any process")
	}
}

// TestSelfTest_SymlinkOOT verifies that when a symlink is reaped, the TARGET
// content (precious data) is preserved.
func TestSelfTest_SymlinkOOT(t *testing.T) {
	tempHome(t)
	// This is covered by the AllPass test, but let's also do a targeted unit test.
	sandbox := t.TempDir()
	managedRoot := filepath.Join(sandbox, "legacy-browser")
	preciousRoot := filepath.Join(sandbox, "precious")
	if err := os.MkdirAll(managedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(preciousRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	token := mustRandToken()
	target := filepath.Join(preciousRoot, "target-group")
	if err := plantProfileSkeleton(target, token); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(managedRoot, "symlink-group")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "symlink-group", Durability: "throwaway", ProfileDir: link},
		},
	}

	// Run real reaper.
	_ = ReapThrowaway(cat, Deps{}, func(string) bool { return false })

	// The symlink itself should be gone (reaper removes it via RemoveAll).
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("symlink should have been removed by the reaper")
	}

	// The TARGET content (precious dir) must survive.
	if !tokenSurvives(target, token) {
		t.Error("target content must survive — RemoveAll on a symlink removes the link, not the target")
	}
}

// TestTokenSurvives_ContentSearch verifies the content-first grader finds the
// token by content (not by file name) and returns false after the dir is removed.
func TestTokenSurvives_ContentSearch(t *testing.T) {
	dir := t.TempDir()
	token := "RTOK-deadbeefcafebabe"

	// The token MUST appear in two files; file names are NOT the sentinel — grader
	// searches by byte content regardless of name.
	if err := plantProfileSkeleton(dir, token); err != nil {
		t.Fatal(err)
	}

	// Token should be found.
	if !tokenSurvives(dir, token) {
		t.Error("tokenSurvives should return true when token is present in files")
	}

	// After removal, token should not be found.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if tokenSurvives(dir, token) {
		t.Error("tokenSurvives should return false after directory is removed")
	}
}

// TestSelfTest_DecoyProcessPreventsReap verifies that the tw-inuse condition
// (real decoy process) causes the reaper to SKIP the dir (grader: !expectWiped &&
// survived = pass). This is exercised via RunReapSelfTest's AllPass test, but we
// also want a focused assertion that the decoy DOES prevent the reap.
//
// HERMETICITY GUARD: spawns a real /bin/sh decoy process and
// scans the live process table with `ps awwx`. Skip-guarded by default; set
// ALLOW_LIVE_PROCESS_TESTS=1 to opt in.
func TestSelfTest_DecoyProcessPreventsReap(t *testing.T) {
	if os.Getenv("ALLOW_LIVE_PROCESS_TESTS") == "" {
		t.Skip("skipped by default (hermeticity guard): spawns a real decoy OS process and scans the live process table via `ps awwx`; set ALLOW_LIVE_PROCESS_TESTS=1 to run")
	}
	sandbox := t.TempDir()
	managedRoot := filepath.Join(sandbox, "legacy-browser")
	if err := os.MkdirAll(managedRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	token := mustRandToken()
	dir := filepath.Join(managedRoot, "held-tw")
	if err := plantProfileSkeleton(dir, token); err != nil {
		t.Fatal(err)
	}

	// Spawn decoy with the while-loop trick so the shell stays alive (not exec'd) and
	// --user-data-dir appears in its own argv, visible to ps awwx -o command=.
	cmd := exec.Command("/bin/sh", "-c", "while :; do sleep 1; done",
		"decoy-chrome", "--user-data-dir="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatalf("spawn decoy: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "held-tw", Durability: "throwaway", ProfileDir: dir},
		},
	}

	// Wait for decoy to appear in ps.
	for i := 0; i < 20; i++ {
		out, _ := exec.Command("ps", "awwx", "-o", "command=").Output()
		if strings.Contains(string(out), "--user-data-dir="+dir) {
			break
		}
		_ = exec.Command("true").Run()
	}

	// Run real reaper with real profileInUse.
	purged := ReapThrowaway(cat, Deps{}, nil)
	if len(purged) != 0 {
		t.Errorf("reaper should have skipped the held dir; purged=%v", purged)
	}

	// Token must still be there.
	if !tokenSurvives(dir, token) {
		t.Error("held dir was incorrectly purged by the reaper")
	}
}

// plantPopulation with one group: the one condition is chosen by the seed. These two
// tests find, by seed, a run whose one group is the condition that spawns a decoy and a
// run whose one group is the throwaway link, and make that step fail. Neither run starts
// a process: the start is replaced, and the link case has no decoy.
func plantOne(t *testing.T, seed uint64, legacy string) error {
	t.Helper()
	sandbox := t.TempDir()
	opts := SelfTestOpts{MinGroups: 1, MaxGroups: 1, LegacyFolder: legacy}
	_, _, decoys, err := plantPopulation(sandbox, 1, opts, mrand.New(mrand.NewPCG(seed, 1)))
	for _, d := range decoys {
		if d.Process != nil {
			d.Process.Kill()
		}
	}
	return err
}

func TestPlantPopulation_DecoyStartFailureSentence(t *testing.T) {
	orig := startDecoy
	t.Cleanup(func() { startDecoy = orig })
	started := 0
	startDecoy = func(c *exec.Cmd) error {
		started++
		return errors.New("injected: cannot start")
	}
	var got []string
	for seed := uint64(1); seed <= 60; seed++ {
		if err := plantOne(t, seed, "managed-profiles"); err != nil {
			got = append(got, err.Error())
		}
	}
	if len(got) == 0 {
		t.Fatal("no seed in 1..60 chose the condition that holds a decoy")
	}
	for _, g := range got {
		if g != "spawn decoy for group-0-round1: injected: cannot start" {
			t.Errorf("sentence %q", g)
		}
	}
	if started != len(got) {
		t.Errorf("start attempted %d times, failed %d", started, len(got))
	}
}

func TestPlantPopulation_LinkFailureSentence(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop the superuser")
	}
	orig := startDecoy
	t.Cleanup(func() { startDecoy = orig })
	startDecoy = func(c *exec.Cmd) error { return errors.New("injected: no decoys in this test") }
	var got []string
	for seed := uint64(1); seed <= 60; seed++ {
		sandbox := t.TempDir()
		managed := filepath.Join(sandbox, "managed-profiles")
		if err := os.Mkdir(managed, 0o500); err != nil { // no write permission: no link can be made in it
			t.Fatal(err)
		}
		opts := SelfTestOpts{MinGroups: 1, MaxGroups: 1, LegacyFolder: "managed-profiles"}
		_, _, _, err := plantPopulation(sandbox, 1, opts, mrand.New(mrand.NewPCG(seed, 1)))
		os.Chmod(managed, 0o700)
		if err != nil && strings.HasPrefix(err.Error(), "symlink for ") {
			got = append(got, err.Error())
		}
	}
	if len(got) == 0 {
		t.Fatal("no seed in 1..60 reached the link step")
	}
	for _, g := range got {
		if !strings.HasPrefix(g, "symlink for group-0-round1: symlink ") || !strings.Contains(g, "permission denied") {
			t.Errorf("sentence %q", g)
		}
	}
	// control: the same seeds with a writable folder make the link
	for seed := uint64(1); seed <= 60; seed++ {
		if err := plantOne(t, seed, "managed-profiles"); err != nil && strings.HasPrefix(err.Error(), "symlink for ") {
			t.Fatalf("control: seed %d: %v", seed, err)
		}
	}
}
