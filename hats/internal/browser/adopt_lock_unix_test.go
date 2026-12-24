//go:build unix

package browser

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func holdDirLock(t *testing.T, dir string) func() {
	t.Helper()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return func() { syscall.Flock(int(d.Fd()), syscall.LOCK_UN); d.Close() }
}

// A lock held by another open description must not stall adoption for ever: it
// refuses within the bound, names the folder, and writes nothing.
func TestInstallationID_AdoptionLockIsBounded(t *testing.T) {
	old := adoptLockWait
	adoptLockWait = 200 * time.Millisecond
	defer func() { adoptLockWait = old }()

	f := newIDFixture(t, "throwaway", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "throwaway"))
	rh, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	own := Owner{ID: testInstallationID, AdoptLegacy: true}
	m, err := readMarker(rh, RootMarkerName, own)
	if err != nil {
		t.Fatal(err)
	}

	release := holdDirLock(t, f.root)
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- adoptMarker(rh, RootMarkerName, m, own) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "locked by another process") || !strings.Contains(err.Error(), f.root) {
			t.Errorf("held lock: want a refusal naming the lock and the folder %s, got %v", f.root, err)
		}
		if time.Since(start) < 150*time.Millisecond {
			t.Errorf("gave up before the wait elapsed: %v", time.Since(start))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("adoption is still waiting for a held lock")
	}
	if got, _ := os.ReadFile(filepath.Join(f.root, RootMarkerName)); string(got) != markerBody(1, "", "root", "") {
		t.Errorf("a refused adoption wrote the marker: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(f.root, RootMarkerName+".adopt-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	release()

	// control: with the lock free the same adoption succeeds.
	if err := adoptMarker(rh, RootMarkerName, m, own); err != nil {
		t.Errorf("adoption with the lock free: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.root, RootMarkerName)); string(got) != markerBody(2, testInstallationID, "root", "") {
		t.Errorf("root marker = %q", got)
	}
}

// If the marker changes kind, hat or class while adoption waits for the lock,
// nothing is overwritten.
func TestInstallationID_AdoptionRefusesMarkerChangedUnderLock(t *testing.T) {
	cases := []struct{ name, body string }{
		{"class", markerBody(1, "", "profile", "throwaway")},
		{"hat", strings.Replace(markerBody(1, "", "profile", "durable"), `"hat":"tmp"`, `"hat":"other"`, 1)},
		{"kind", markerBody(1, "", "root", "")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newIDFixture(t, "durable", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "durable"))
			rh, err := os.OpenRoot(f.root)
			if err != nil {
				t.Fatal(err)
			}
			defer rh.Close()
			own := Owner{ID: testInstallationID, AdoptLegacy: true}
			rel := filepath.Join("hat-tmp", ProfileMarkerName)
			m, err := readMarker(rh, rel, own)
			if err != nil {
				t.Fatal(err)
			}
			release := holdDirLock(t, f.dir)
			done := make(chan error, 1)
			go func() { done <- adoptMarker(rh, rel, m, own) }()
			time.Sleep(100 * time.Millisecond)
			putMarker(t, filepath.Join(f.dir, ProfileMarkerName), c.body)
			release()
			if err := <-done; err == nil {
				t.Error("adoption went ahead on a marker that changed under it")
			}
			if got, _ := os.ReadFile(filepath.Join(f.dir, ProfileMarkerName)); string(got) != c.body {
				t.Errorf("marker overwritten: %q", got)
			}
		})
	}

	// control: an unchanged marker is adopted.
	f := newIDFixture(t, "durable", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "durable"))
	rh, _ := os.OpenRoot(f.root)
	defer rh.Close()
	own := Owner{ID: testInstallationID, AdoptLegacy: true}
	rel := filepath.Join("hat-tmp", ProfileMarkerName)
	m, _ := readMarker(rh, rel, own)
	if err := adoptMarker(rh, rel, m, own); err != nil {
		t.Errorf("control adoption: %v", err)
	}
}

// A writer that ignores the advisory lock replaces the marker between the check and
// the publish: the replacement (here another installation's marker) must survive.
func TestInstallationID_AdoptionNeverOverwritesReplacedMarker(t *testing.T) {
	foreign := markerBody(2, "0123456789abcdef0123456789abcdef", "profile", "durable")
	for _, replace := range []bool{true, false} {
		f := newIDFixture(t, "durable", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "durable"))
		rh, err := os.OpenRoot(f.root)
		if err != nil {
			t.Fatal(err)
		}
		defer rh.Close()
		own := Owner{ID: testInstallationID, AdoptLegacy: true}
		rel := filepath.Join("hat-tmp", ProfileMarkerName)
		old := adoptBeforePublish
		adoptBeforePublish = func(string) {
			if replace {
				putMarker(t, filepath.Join(f.dir, ProfileMarkerName), foreign)
			}
		}
		err = adoptMarker(rh, rel, marker{Kind: "profile", Hat: "tmp", Class: "durable"}, own)
		adoptBeforePublish = old
		got, _ := os.ReadFile(filepath.Join(f.dir, ProfileMarkerName))
		if replace {
			if err == nil || string(got) != foreign {
				t.Errorf("replaced marker: err=%v marker=%q", err, got)
			}
			if left, _ := filepath.Glob(filepath.Join(f.dir, ProfileMarkerName+".adopt-*")); len(left) != 0 {
				t.Errorf("temporary file left: %v", left)
			}
		} else if err != nil || string(got) != markerBody(2, testInstallationID, "profile", "durable") {
			t.Errorf("control: err=%v marker=%q", err, got)
		}
	}
}

// Through ensureProfileOwned: a marker turned into another class while the caller
// waits for the lock is refused, not adopted.
func TestInstallationID_EnsureProfileOwnedRefusesChangedClass(t *testing.T) {
	f := newIDFixture(t, "durable", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "durable"))
	rh, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	mr := &managedRoot{Root: rh, own: Owner{ID: testInstallationID, AdoptLegacy: true}}
	release := holdDirLock(t, f.dir)
	done := make(chan error, 1)
	go func() { done <- ensureProfileOwned(mr, "tmp", "durable") }()
	time.Sleep(100 * time.Millisecond)
	changed := markerBody(1, "", "profile", "throwaway")
	putMarker(t, filepath.Join(f.dir, ProfileMarkerName), changed)
	release()
	if err := <-done; err == nil {
		t.Error("ensureProfileOwned adopted a marker whose class changed")
	}
	if got, _ := os.ReadFile(filepath.Join(f.dir, ProfileMarkerName)); string(got) != changed {
		t.Errorf("marker overwritten: %q", got)
	}
}
