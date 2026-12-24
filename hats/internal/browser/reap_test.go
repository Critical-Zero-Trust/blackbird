package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReapThrowaway covers the reaper: it purges an IDLE throwaway profile,
// never touches a DURABLE one, skips a throwaway whose Chrome is live, and refuses an
// unsafe (outside the managed tree) path.
func TestReapThrowaway(t *testing.T) {
	tempHome(t)
	root := t.TempDir()
	// Managed-tree dirs (must contain "/legacy-browser/" + be deep enough for safeToPurge).
	mk := func(name string) string {
		d := filepath.Join(root, "legacy-browser", name)
		if err := os.MkdirAll(filepath.Join(d, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
		// drop a marker file so we can assert purge vs keep
		if err := os.WriteFile(filepath.Join(d, "MARK"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return d
	}
	twIdle := mk("tw-idle")
	twInUse := mk("tw-inuse")
	durIdle := mk("dur-idle")
	// Unsafe: a throwaway pointing OUTSIDE the managed tree must never be RemoveAll'd.
	unsafe := filepath.Join(root, "not-managed")
	if err := os.MkdirAll(unsafe, 0o700); err != nil {
		t.Fatal(err)
	}

	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "tw-idle", Durability: "throwaway", ProfileDir: twIdle},
			{Name: "tw-inuse", Durability: "throwaway", ProfileDir: twInUse},
			{Name: "dur-idle", Durability: "durable", ProfileDir: durIdle},
			{Name: "tw-unsafe", Durability: "throwaway", ProfileDir: unsafe},
		},
	}

	// inUse stub: only tw-inuse is "live".
	inUse := func(d string) bool { return strings.Contains(d, "tw-inuse") }

	purged := ReapThrowaway(cat, Deps{}, inUse)

	// Only the idle, safe throwaway should be purged.
	if len(purged) != 1 || purged[0] != twIdle {
		t.Fatalf("purged = %v, want exactly [%s]", purged, twIdle)
	}
	if _, err := os.Stat(twIdle); !os.IsNotExist(err) {
		t.Error("tw-idle should have been removed")
	}
	if _, err := os.Stat(twInUse); err != nil {
		t.Error("tw-inuse (live) must NOT be removed")
	}
	if _, err := os.Stat(durIdle); err != nil {
		t.Error("durable group must NEVER be removed")
	}
	if _, err := os.Stat(unsafe); err != nil {
		t.Error("unsafe (outside managed tree) path must NOT be removed")
	}
}

// TestReapThrowaway_AbsentDirNoop: a throwaway whose dir doesn't exist is a clean no-op.
func TestReapThrowaway_AbsentDirNoop(t *testing.T) {
	cat := Config{
		Names: testNames,
		Hats: []Hat{
			{Name: "tw", Durability: "throwaway", ProfileDir: filepath.Join(t.TempDir(), "legacy-browser", "nope")},
		},
	}
	if got := ReapThrowaway(cat, Deps{}, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("absent dir should purge nothing, got %v", got)
	}
}
