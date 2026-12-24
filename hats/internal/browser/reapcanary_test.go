package browser

// reapcanary_test.go — tests for the production canary monitor (CanaryStep).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeCanaryGroup builds a minimal configuration with one throwaway group at a managed dir.
func makeCanaryGroup(t *testing.T, name, dir string) Config {
	t.Helper()
	return Config{
		Names: testNames,
		Hats: []Hat{
			{Name: name, Durability: "throwaway", ProfileDir: dir},
		},
	}
}

// TestCanaryStep_Miss: a CANARY file with a very old mtime (simulated by
// backdating) should cause CanaryStep to return "miss".
func TestCanaryStep_Miss(t *testing.T) {
	tempHome(t)
	// Build a managed-tree dir that passes safeToPurge.
	root := t.TempDir()
	dir := filepath.Join(root, "legacy-browser", "browser-canary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	cat := makeCanaryGroup(t, "browser-canary", dir)

	// Plant an old CANARY file: mtime = now - (reapInterval + margin + extra).
	canaryPath := filepath.Join(dir, canaryFileName)
	if err := os.WriteFile(canaryPath, []byte("CANARY-old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Backdate mtime to 600 seconds ago (well past 300 + 120 = 420 second deadline).
	oldTime := time.Now().Add(-600 * time.Second)
	if err := os.Chtimes(canaryPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	status, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err != nil {
		t.Fatalf("CanaryStep returned unexpected error: %v", err)
	}
	if status != "miss" {
		t.Errorf("expected status %q for stale canary, got %q", "miss", status)
	}

	// After a miss, CanaryStep should still replant a fresh CANARY file.
	info, err := os.Stat(canaryPath)
	if err != nil {
		t.Fatalf("CANARY file should exist after replant: %v", err)
	}
	// Freshly replanted: mtime should be very recent (within 5s).
	if time.Since(info.ModTime()) > 5*time.Second {
		t.Errorf("replanted CANARY mtime too old: %v", info.ModTime())
	}
}

// TestCanaryStep_OK_Absent: when no CANARY file exists (first run or reaper swept
// it), CanaryStep should return "ok" and plant a new file.
func TestCanaryStep_OK_Absent(t *testing.T) {
	tempHome(t)
	root := t.TempDir()
	dir := filepath.Join(root, "legacy-browser", "browser-canary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	cat := makeCanaryGroup(t, "browser-canary", dir)

	// No CANARY file present.
	status, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != "ok" {
		t.Errorf("expected %q for absent canary, got %q", "ok", status)
	}

	// Should have planted a CANARY file.
	canaryPath := filepath.Join(dir, canaryFileName)
	data, err := os.ReadFile(canaryPath)
	if err != nil {
		t.Fatalf("CANARY should have been planted: %v", err)
	}
	if !strings.HasPrefix(string(data), "CANARY-") {
		t.Errorf("planted content should start with CANARY-, got: %q", string(data))
	}
}

// TestCanaryStep_OK_Fresh: a CANARY file that is recent (within the deadline)
// should return "ok" (the reaper hasn't had time to sweep it yet).
func TestCanaryStep_OK_Fresh(t *testing.T) {
	tempHome(t)
	root := t.TempDir()
	dir := filepath.Join(root, "legacy-browser", "browser-canary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	cat := makeCanaryGroup(t, "browser-canary", dir)

	// Plant a FRESH CANARY file (just now).
	canaryPath := filepath.Join(dir, canaryFileName)
	if err := os.WriteFile(canaryPath, []byte("CANARY-fresh\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	status, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != "ok" {
		t.Errorf("expected %q for fresh canary (within deadline), got %q", "ok", status)
	}
}

// TestCanaryStep_UnsafeGroup: a group whose profile_dir is outside the managed
// tree (fails safeToPurge) should return an error.
func TestCanaryStep_UnsafeGroup(t *testing.T) {
	root := t.TempDir()
	// Outside managed tree — no "legacy-browser" path component.
	unsafeDir := filepath.Join(root, "not-managed", "canary")

	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "browser-canary", Durability: "throwaway", ProfileDir: unsafeDir},
		},
	}

	_, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err == nil {
		t.Error("expected error for unsafe (out-of-tree) canary group, got nil")
	}
	if !strings.Contains(err.Error(), "safeToPurge") {
		t.Errorf("error should mention safeToPurge, got: %v", err)
	}
}

// TestCanaryStep_DurableGroup: a durable group must be rejected (canary only
// makes sense for throwaway groups that the reaper sweeps).
func TestCanaryStep_DurableGroup(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "legacy-browser", "browser-canary")

	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "browser-canary", Durability: "durable", ProfileDir: dir},
		},
	}

	_, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err == nil {
		t.Error("expected error for durable canary group, got nil")
	}
}

// TestCanaryStep_AbsentGroup: requesting a group that doesn't exist returns an error.
func TestCanaryStep_AbsentGroup(t *testing.T) {
	cat := Config{
		Names: testNames,
		Hats:  []Hat{},
	}
	_, err := CanaryStep(cat, Deps{}, "no-such-group", 300)
	if err == nil {
		t.Error("expected error for absent group, got nil")
	}
}

// TestCanaryStep_EmptyConfig: an empty Config (what a caller builds when it has no browser
// block) should return an error without panicking.
func TestCanaryStep_EmptyConfig(t *testing.T) {
	_, err := CanaryStep(Config{}, Deps{}, "browser-canary", 300)
	if err == nil {
		t.Error("expected error for empty config, got nil")
	}
}

// TestCanaryStep_DirCreatedIfAbsent: CanaryStep should create the profile dir
// if it does not yet exist (first-ever run before any reap).
func TestCanaryStep_DirCreatedIfAbsent(t *testing.T) {
	tempHome(t)
	root := t.TempDir()
	// The legacy-browser parent must exist (that's what the reaper also requires
	// via safeToPurge), but the group's own dir need not.
	managedRoot := filepath.Join(root, "legacy-browser")
	if err := os.MkdirAll(managedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(managedRoot, "browser-canary")
	// dir does NOT exist yet.

	cat := makeCanaryGroup(t, "browser-canary", dir)

	status, err := CanaryStep(cat, Deps{}, "browser-canary", 300)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != "ok" {
		t.Errorf("expected ok for first run, got %q", status)
	}
	// Dir should now exist with a CANARY file.
	if _, err := os.Stat(filepath.Join(dir, canaryFileName)); err != nil {
		t.Errorf("CANARY file should exist after first run: %v", err)
	}
}
