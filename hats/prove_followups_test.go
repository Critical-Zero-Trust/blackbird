package hats

// Follow-ups of `blackbird hats prove`. Temporary folders only; the
// fake browser; nothing is started.

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// A folder whose name differs from a recorded or declared hat folder only by the
// folding a volume may apply (not just ASCII lower-casing) is a finding.
func TestProveFoldedTwins(t *testing.T) {
	for _, c := range []struct{ name, recorded, twin string }{
		{"the prefix in capitals", "hat-keep", "HAT-keep"},
		{"the Kelvin sign", "hat-keep", "hat-Keep"},
		{"the long s", "hat-pass", "hat-paſſ"},
		{"sharp s for ss", "hat-pass", "hat-paß"},
		{"an f-ligature", "hat-office", "hat-oﬃce"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := proveEnv(t)
			rec := filepath.Join(e.root, c.recorded)
			e.writeRecord(func(r *hatsconfig.InstallRecord) {
				r.Add([]string{rec}, []string{filepath.Join(rec, browser.ProfileMarkerName)})
			})
			if err := os.MkdirAll(filepath.Join(e.root, c.twin), 0o700); err != nil {
				t.Skipf("cannot make the folder here: %v", err)
			}
			if ents, _ := os.ReadDir(e.root); !hasEntry(ents, c.twin) {
				t.Skip("the volume treats the two names as one folder")
			}
			rc, out, got := proveLoose(t, e)
			onlyFailing(t, rc, out, got, "install-record")
			if l := lineOf(out, "install-record"); !strings.Contains(l, c.twin) {
				t.Errorf("the folder is not named:\n%s", out)
			}
		})
	}
	// Documented limit: names are not normalized, so a composed and a decomposed spelling
	// of the same letter in a recorded name are not twins (hats writes no such name).
	t.Run("normalization is not applied (documented)", func(t *testing.T) {
		e := proveEnv(t)
		rec := filepath.Join(e.root, "hat-café")
		e.writeRecord(func(r *hatsconfig.InstallRecord) {
			r.Add([]string{rec}, []string{filepath.Join(rec, browser.ProfileMarkerName)})
		})
		if err := os.MkdirAll(filepath.Join(e.root, "hat-café"), 0o700); err != nil {
			t.Skipf("cannot make the folder here: %v", err)
		}
		if ents, _ := os.ReadDir(e.root); !hasEntry(ents, "hat-café") {
			t.Skip("the volume treats the two names as one folder")
		}
		rc, out, got := proveLoose(t, e)
		if got["install-record"] == "FAIL" && strings.Contains(lineOf(out, "install-record"), "differs from") {
			t.Errorf("rc=%d: a normalization twin was reported; the documented limit changed:\n%s", rc, out)
		}
	})
}

func hasEntry(ents []os.DirEntry, name string) bool {
	for _, en := range ents {
		if en.Name() == name {
			return true
		}
	}
	return false
}

// In an undeclared folder a marker that is not a regular file is "not checked", not a pass.
func TestProveStrayMarkerNotRegular(t *testing.T) {
	for _, kind := range []string{"pipe", "link", "folder"} {
		t.Run(kind, func(t *testing.T) {
			e := proveEnv(t)
			d := filepath.Join(e.root, "hat-stray")
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
			mp := filepath.Join(d, browser.ProfileMarkerName)
			switch kind {
			case "pipe":
				if err := syscall.Mkfifo(mp, 0o600); err != nil {
					t.Skipf("no pipe here: %v", err)
				}
			case "link":
				if err := os.Symlink(filepath.Join(e.base(), "nowhere"), mp); err != nil {
					t.Fatal(err)
				}
			case "folder":
				if err := os.Mkdir(mp, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			rc, out := proveWithDeadline(t, e, mp)
			l := lineOf(out, "install-record")
			want := map[string]string{"pipe": "a named pipe", "link": "a link", "folder": "a folder"}[kind]
			if rc == 0 || !strings.HasPrefix(l, "not checked ") || !strings.Contains(l, mp+" is "+want+", not a regular file; it was not opened") {
				t.Errorf("rc=%d line %q\n%s", rc, l, out)
			}
		})
	}
}

// foldName is checked on its own as well, because a case-insensitive volume cannot hold
// two of these names at once and the folder tests above skip there.
func TestFoldName(t *testing.T) {
	same := [][2]string{{"hat-keep", "HAT-keep"}, {"hat-keep", "hat-Keep"}, {"hat-pass", "hat-paſſ"}, {"hat-pass", "hat-paß"}, {"hat-pass", "HAT-PAẞ"}, {"hat-office", "hat-oﬃce"}}
	for _, p := range same {
		if foldName(p[0]) != foldName(p[1]) {
			t.Errorf("%q and %q should fold alike: %q %q", p[0], p[1], foldName(p[0]), foldName(p[1]))
		}
	}
	if foldName("hat-kite") == foldName("hat-k\u0131te") || foldName("hat-kite") == foldName("hat-k\u0130te") {
		t.Error("dotted and dotless i fold to i")
	}
	if foldName("hat-keep") == foldName("hat-keeq") || foldName("hat-a") == foldName("hat-b") {
		t.Error("different names fold alike")
	}
}
