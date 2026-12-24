package browser

// Attack tests for the legacy flush. Every target is
// under t.TempDir(); HOME is a fake home inside it.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func attackPut(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("irreplaceable"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func attackCount(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// attackLongChain builds base/l1 -> a relative link whose absolute spelling is
// longer than PATH_MAX, and inside it a link "next" to target. The kernel resolves
// base/l1/next one link at a time; filepath.EvalSymlinks fails with ENAMETOOLONG.
func attackLongChain(t *testing.T, base, target string) string {
	t.Helper()
	seg := strings.Repeat("a", 240)
	t.Chdir(base)
	if err := os.Mkdir("d", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("d"); err != nil {
		t.Fatal(err)
	}
	rel := "d"
	for i := 0; i < 4; i++ {
		if err := os.Mkdir(seg, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(seg); err != nil {
			t.Fatal(err)
		}
		rel += "/" + seg
	}
	if err := os.Symlink(target, "next"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(base, "l1")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(base, "l1", "next")
}

// A profile folder that is a link through a chain too long for EvalSymlinks must be
// refused, in every scope, and the folder it reaches must be left alone.
func TestFlushProfile_RefusesLinkChainLongerThanPathMax(t *testing.T) {
	for _, scope := range allFlushScopes {
		t.Run(string(scope), func(t *testing.T) {
			base := resolvedTemp(t)
			home := filepath.Join(base, "home")
			t.Setenv("HOME", home)
			victim := filepath.Join(home, "Documents")
			attackPut(t, filepath.Join(victim, "thesis.txt"))
			attackPut(t, filepath.Join(victim, "Default", "Cookies"))
			attackPut(t, filepath.Join(victim, "Default", "Network", "Cookies"))
			via := attackLongChain(t, base, victim)

			g := filepath.Join(base, "x", "legacy-browser", "g")
			if err := os.MkdirAll(filepath.Dir(g), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(via, g); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(g, "thesis.txt")); err != nil {
				t.Fatalf("setup: the kernel does not resolve the chain: %v", err)
			}
			if _, err := filepath.EvalSymlinks(g); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("setup: EvalSymlinks must fail with a non-not-exist error, got %v", err)
			}
			before := attackCount(victim)
			if err := FlushProfile(g, scope); err == nil {
				t.Error("FlushProfile through an unresolvable link chain = nil, want a refusal")
			}
			if after := attackCount(victim); after != before {
				t.Errorf("victim files %d -> %d", before, after)
			}
		})
	}
}

// The guard decides on the path alone, so "/" is asserted here and never handed to
// a deleting function.
func TestFlushPathGuard_RefusesRootAndHome(t *testing.T) {
	base := resolvedTemp(t)
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	setAccountHome(t, home)
	for _, p := range []string{"/", "//", "/.", "/legacy-browser", "/legacy-browser/..", home, home + "/", base} {
		if err := flushPathGuard(p); err == nil {
			t.Errorf("flushPathGuard(%q) = nil, want a refusal", p)
		}
	}
}

// The folder is swapped for a link to an outside folder while flushes run: the
// handle opened after the guard must be the guarded folder, so nothing outside is
// deleted.
func TestFlushProfile_SwapFolderForLinkDeletesNothingOutside(t *testing.T) {
	base := resolvedTemp(t)
	t.Setenv("HOME", filepath.Join(base, "home"))
	victim := filepath.Join(base, "victim")
	for i := 0; i < 20; i++ {
		attackPut(t, filepath.Join(victim, "f"+string(rune('a'+i))))
	}
	tree := filepath.Join(base, "legacy-browser")
	g := filepath.Join(tree, "g")
	gReal := filepath.Join(tree, "g.real")
	if err := os.MkdirAll(g, 0o700); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			_ = os.Rename(g, gReal)
			_ = os.Symlink(victim, g)
			_ = os.Remove(g)
			_ = os.Rename(gReal, g)
		}
	}()
	before := attackCount(victim)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && attackCount(victim) == before {
		_ = FlushProfile(g, FlushFull)
	}
	stop.Store(true)
	<-done
	if after := attackCount(victim); after != before {
		t.Errorf("a flush deleted outside the tree: victim files %d -> %d", before, after)
	}
}
