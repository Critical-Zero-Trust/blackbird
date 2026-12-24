package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A marker is created and then filled, so another process can find it empty for a moment.
// The reader waits for the content, and judges it as it judges any marker.

func emptyMarkerIn(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, ProfileMarkerName)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rh, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rh.Close() })
	return rh, p
}

func fillMarkerSoon(t *testing.T, p string, content []byte) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		time.Sleep(60 * time.Millisecond)
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err == nil {
			_, err = f.Write(content)
			f.Close()
		}
		done <- err
	}()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestMarker_FoundEmptyIsReadAgainOnceFilled(t *testing.T) {
	rh, p := emptyMarkerIn(t)
	b, err := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: testOwner.ID, Kind: "profile", Hat: "a", Class: "durable"})
	if err != nil {
		t.Fatal(err)
	}
	fillMarkerSoon(t, p, b)
	m, err := readMarker(rh, ProfileMarkerName, testOwner)
	if err != nil || m.Hat != "a" || m.Class != "durable" {
		t.Fatalf("marker=%+v err=%v", m, err)
	}
}

func TestMarker_ThatStaysEmptyIsRefused(t *testing.T) {
	rh, p := emptyMarkerIn(t)
	old := markerEmptyWait
	markerEmptyWait = time.Millisecond
	t.Cleanup(func() { markerEmptyWait = old })
	if _, err := readMarker(rh, ProfileMarkerName, testOwner); err == nil || !strings.Contains(err.Error(), "is not a valid marker") {
		t.Fatalf("err=%v", err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() != 0 {
		t.Fatalf("the empty marker was changed: %v %v", fi, err)
	}
}

func TestMarker_FilledWithAnotherInstallationsIsStillRefused(t *testing.T) {
	rh, p := emptyMarkerIn(t)
	b, err := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: strings.Repeat("e", len(testOwner.ID)), Kind: "profile", Hat: "a", Class: "durable"})
	if err != nil {
		t.Fatal(err)
	}
	fillMarkerSoon(t, p, b)
	if _, err := readMarker(rh, ProfileMarkerName, testOwner); err == nil || !strings.Contains(err.Error(), errForeignInstallation.Error()) {
		t.Fatalf("err=%v", err)
	}
}

func TestMarker_OldEmptyMarkerIsRefusedAtOnce(t *testing.T) {
	rh, p := emptyMarkerIn(t)
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	wait := markerEmptyWait
	markerEmptyWait = time.Hour // a single wait would hang the test
	t.Cleanup(func() { markerEmptyWait = wait })
	if _, err := readMarker(rh, ProfileMarkerName, testOwner); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("err=%v", err)
	}
}

// onMarkerMissing runs f the first n times a marker was looked for and not found, before
// the folder's entries are read.
func onMarkerMissing(t *testing.T, n int, f func()) *int {
	t.Helper()
	calls := 0
	afterMarkerMissing = func() {
		if calls++; calls <= n {
			f()
		}
	}
	t.Cleanup(func() { afterMarkerMissing = nil })
	return &calls
}

// A marker that appears between the look for it and the look at the folder's entries: the
// folder is judged again, in each of the three places that look twice.
func TestMarker_AppearingBetweenTheTwoLooksIsJudgedAgain(t *testing.T) {
	setup := func(t *testing.T) (root, hatDir string, rh *managedRoot, ph *os.Root) {
		root = t.TempDir()
		hatDir = filepath.Join(root, ManagedProfileDirName("a"))
		if err := os.Mkdir(hatDir, 0o700); err != nil {
			t.Fatal(err)
		}
		r, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		p, err := os.OpenRoot(hatDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close(); r.Close() })
		return root, hatDir, &managedRoot{Root: r, own: testOwner}, p
	}
	hatMarker := marker{Kind: "profile", Hat: "a", Class: "durable"}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Error(err)
		}
	}
	t.Run("profile by name", func(t *testing.T) {
		_, _, rh, ph := setup(t)
		onMarkerMissing(t, 1, func() { must(t, writeMarker(ph, ProfileMarkerName, hatMarker, testOwner)) })
		if st, err := profileState(rh, "a", "durable"); err != nil || st != profOwned {
			t.Fatalf("state=%q err=%v", st, err)
		}
	})
	t.Run("profile by handle", func(t *testing.T) {
		_, _, _, ph := setup(t)
		onMarkerMissing(t, 1, func() { must(t, writeMarker(ph, ProfileMarkerName, hatMarker, testOwner)) })
		if st, err := profileStateIn(ph, testOwner, "a", "durable"); err != nil || st != profOwned {
			t.Fatalf("state=%q err=%v", st, err)
		}
	})
	t.Run("root", func(t *testing.T) {
		root, _, rh, _ := setup(t)
		onMarkerMissing(t, 1, func() { must(t, writeMarker(rh.Root, RootMarkerName, marker{Kind: "root"}, testOwner)) })
		if st, err := ManagedRootState(root, testOwner); err != nil || st != RootMarked {
			t.Fatalf("state=%q err=%v", st, err)
		}
	})
	// Negative: what appears is another installation's marker, or no marker at all.
	t.Run("another installation's marker is refused", func(t *testing.T) {
		_, _, rh, ph := setup(t)
		other := Owner{ID: strings.Repeat("e", len(testOwner.ID))}
		onMarkerMissing(t, 1, func() { must(t, writeMarker(ph, ProfileMarkerName, hatMarker, other)) })
		if st, err := profileState(rh, "a", "durable"); err == nil || !strings.Contains(err.Error(), errForeignInstallation.Error()) {
			t.Fatalf("state=%q err=%v", st, err)
		}
	})
	t.Run("another file is refused", func(t *testing.T) {
		_, hatDir, rh, ph := setup(t)
		calls := onMarkerMissing(t, 1, func() { must(t, os.WriteFile(filepath.Join(hatDir, "notes.txt"), []byte("mine"), 0o600)) })
		for name, f := range map[string]func() (string, error){
			"name":   func() (string, error) { return profileState(rh, "a", "durable") },
			"handle": func() (string, error) { return profileStateIn(ph, testOwner, "a", "durable") },
		} {
			if st, err := f(); err == nil || !strings.Contains(err.Error(), errNotOurs) {
				t.Fatalf("%s: state=%q err=%v", name, st, err)
			}
		}
		if *calls != 2 {
			t.Errorf("judged %d times, want once each", *calls)
		}
	})
}

// The same with a real writer beside the readers: nothing is refused while a folder and its
// marker are being made.
func TestMarker_ReadersBesideAWriterNeverRefuse(t *testing.T) {
	root := t.TempDir()
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rh := &managedRoot{Root: r, own: testOwner}
	for i := 0; i < 200; i++ {
		hat := "h" + strings.Repeat("x", i%40) + string(rune('a'+i%26)) + string(rune('a'+i/26))
		stop := make(chan struct{})
		errs := make(chan error, 4)
		for j := 0; j < 4; j++ {
			go func() {
				for {
					select {
					case <-stop:
						errs <- nil
						return
					default:
					}
					if _, err := profileState(rh, hat, "durable"); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		dir := ManagedProfileDirName(hat)
		if err := r.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		werr := writeMarker(r, dir+"/"+ProfileMarkerName, marker{Kind: "profile", Hat: hat, Class: "durable"}, testOwner)
		close(stop)
		for j := 0; j < 4; j++ {
			if err := <-errs; err != nil {
				t.Fatalf("round %d: %v", i, err)
			}
		}
		if werr != nil {
			t.Fatal(werr)
		}
	}
}
