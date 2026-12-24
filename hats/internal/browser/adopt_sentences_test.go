//go:build unix

package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The sentences of marker adoption: each refusal is reached with a marker that is missing,
// of another hat, in a folder that is locked or read-only, or that changes while it waits.

type adoptCase struct {
	f   idFixture
	rh  *os.Root
	own Owner
	rel string
	m   marker
}

func newAdoptCase(t *testing.T) adoptCase {
	t.Helper()
	f := newIDFixture(t, "durable", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "durable"))
	rh, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rh.Close() })
	return adoptCase{f: f, rh: rh, own: Owner{ID: testInstallationID, AdoptLegacy: true},
		rel: filepath.Join("hat-tmp", ProfileMarkerName), m: marker{Kind: "profile", Hat: "tmp", Class: "durable"}}
}

func (c adoptCase) adopt() error { return adoptMarker(c.rh, c.rel, c.m, c.own) }

func TestAdoptMarkerSentences(t *testing.T) {
	prefix := func(c adoptCase) string { return "adopt marker " + c.rel + ": " }

	// no marker in the folder
	c := newAdoptCase(t)
	os.Remove(filepath.Join(c.f.dir, ProfileMarkerName))
	if err := c.adopt(); err == nil || !strings.HasPrefix(err.Error(), prefix(c)) {
		t.Errorf("no marker: %v", err)
	}

	// the marker is another hat's
	c = newAdoptCase(t)
	c.m.Hat = "other"
	want := prefix(c) + "the marker does not match the folder being adopted, or changed while it was being adopted"
	if err := c.adopt(); err == nil || err.Error() != want {
		t.Errorf("other hat: %v", err)
	}

	// the folder is locked by another holder for longer than the wait
	c = newAdoptCase(t)
	old := adoptLockWait
	adoptLockWait = 100 * time.Millisecond
	release := holdDirLock(t, c.f.dir)
	err := c.adopt()
	release()
	adoptLockWait = old
	want = prefix(c) + "folder " + filepath.Join(c.rh.Name(), "hat-tmp") + " is locked by another process; close it and run the adoption again"
	if err == nil || err.Error() != want {
		t.Errorf("locked: %v\nwant %s", err, want)
	}

	// the marker disappears, or turns into another class, while the adoption waits for the lock
	for name, change := range map[string]func(c adoptCase){
		"removed": func(c adoptCase) { os.Remove(filepath.Join(c.f.dir, ProfileMarkerName)) },
		"changed class": func(c adoptCase) {
			putMarker(t, filepath.Join(c.f.dir, ProfileMarkerName), markerBody(1, "", "profile", "throwaway"))
		},
	} {
		c = newAdoptCase(t)
		release := holdDirLock(t, c.f.dir)
		done := make(chan error, 1)
		go func() { done <- c.adopt() }()
		time.Sleep(150 * time.Millisecond)
		change(c)
		release()
		err := <-done
		if err == nil || !strings.HasPrefix(err.Error(), prefix(c)) {
			t.Errorf("%s while waiting: %v", name, err)
		}
		if name == "changed class" && (err == nil || !strings.HasSuffix(err.Error(), "or changed while it was being adopted")) {
			t.Errorf("%s while waiting: %v", name, err)
		}
	}

	// a read-only folder: the new marker cannot be written beside the old one
	if os.Geteuid() != 0 {
		c = newAdoptCase(t)
		os.Chmod(c.f.dir, 0o500)
		err := c.adopt()
		os.Chmod(c.f.dir, 0o700)
		if err == nil || !strings.HasPrefix(err.Error(), prefix(c)) || !strings.Contains(err.Error(), ".adopt-") {
			t.Errorf("read-only folder: %v", err)
		}
		if b, _ := os.ReadFile(filepath.Join(c.f.dir, ProfileMarkerName)); string(b) != markerBody(1, "", "profile", "durable") {
			t.Errorf("the old marker changed: %q", b)
		}
	}

	// the temporary marker is replaced by another file before it is published
	c = newAdoptCase(t)
	oldHook := adoptBeforePublish
	adoptBeforePublish = func(tmp string) {
		other := filepath.Join(c.f.dir, "other")
		os.WriteFile(other, []byte("x"), 0o600)
		os.Rename(other, filepath.Join(c.f.root, tmp))
	}
	err = c.adopt()
	adoptBeforePublish = oldHook
	want = prefix(c) + "the temporary marker was replaced; nothing published"
	if err == nil || err.Error() != want {
		t.Errorf("tmp replaced: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.f.dir, ProfileMarkerName)); string(b) != markerBody(1, "", "profile", "durable") {
		t.Errorf("the old marker changed: %q", b)
	}

	// the folder turns read-only just before the publish: the rename is refused
	if os.Geteuid() != 0 {
		c = newAdoptCase(t)
		adoptBeforePublish = func(string) { os.Chmod(c.f.dir, 0o500) }
		err = c.adopt()
		adoptBeforePublish = oldHook
		os.Chmod(c.f.dir, 0o700)
		if err == nil || !strings.HasPrefix(err.Error(), prefix(c)) || strings.Contains(err.Error(), "changed while") {
			t.Errorf("publish refused: %v", err)
		}
	}

	// control: an untouched marker is adopted
	c = newAdoptCase(t)
	if err := c.adopt(); err != nil {
		t.Errorf("control: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(c.f.dir, ProfileMarkerName)); string(b) != markerBody(2, testInstallationID, "profile", "durable") {
		t.Errorf("control marker: %q", b)
	}
}
