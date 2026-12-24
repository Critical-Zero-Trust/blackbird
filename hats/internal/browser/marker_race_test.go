package browser

// A marker read does not block when the file is replaced by a
// named pipe between the type check and the open. Temporary folder only; no browser.

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReadMarkerSwappedForPipeDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	rr, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	p := filepath.Join(dir, ProfileMarkerName)
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "probe"), 0o600); err != nil {
		t.Skipf("cannot make a named pipe here: %v", err)
	}
	readMarkerSeamAfterLstat = func(string) {
		os.Remove(p)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			panic(err)
		}
	}
	defer func() { readMarkerSeamAfterLstat = nil }()
	done := make(chan error, 1)
	go func() {
		_, err := readMarker(rr, ProfileMarkerName, Owner{ID: strings.Repeat("a", 32)})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a pipe was read as a marker")
		}
	case <-time.After(5 * time.Second):
		if h, err := os.OpenFile(p, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			defer h.Close()
		}
		<-done
		t.Fatal("readMarker blocked opening a named pipe")
	}
}

// A link swapped in after the type check is refused, not followed (os.Root follows links
// that stay inside the root; the identity check is what refuses this).
func TestReadMarkerSwappedForLinkIsRefused(t *testing.T) {
	dir := t.TempDir()
	rr, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	p := filepath.Join(dir, ProfileMarkerName)
	other := filepath.Join(dir, "other.json")
	for _, f := range []string{p, other} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readMarkerSeamAfterLstat = func(string) {
		os.Remove(p)
		if err := os.Symlink("other.json", p); err != nil {
			panic(err)
		}
	}
	defer func() { readMarkerSeamAfterLstat = nil }()
	_, err = readMarker(rr, ProfileMarkerName, Owner{ID: strings.Repeat("a", 32)})
	if err == nil || !strings.Contains(err.Error(), "changed while it was being read") {
		t.Errorf("err = %v, want a refusal for a swapped link", err)
	}
}
