package hats

// Uninstall at the command level: the install record is replaced or removed
// only while it is still the file that was read; the message for an interrupted run
// names the way to finish it, and that way works. Every test uses the temporary tree
// and temporary HOME of applyEnv.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func withRecordSeam(t *testing.T, f func(string)) {
	t.Helper()
	old := recordBeforeCheck
	recordBeforeCheck = f
	t.Cleanup(func() { recordBeforeCheck = old })
}

// A foreign file or a link put at the record's path after the last check on it (the
// instant before the record's rewrite) is not replaced: it survives, the run exits 1.
func TestUninstallRecordRewriteLeavesAForeignFileAtItsPath(t *testing.T) {
	for _, kind := range []string{"file", "link"} {
		t.Run(kind, func(t *testing.T) {
			e, _ := uninstallEnv(t)
			e.applied()
			swapped := false
			withRecordSeam(t, func(p string) {
				if swapped {
					return
				}
				swapped = true
				if err := os.Rename(p, p+".aside"); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "file" {
					err = os.WriteFile(p, []byte("FOREIGN FILE"), 0o600)
				} else {
					err = os.Symlink(p+".aside", p)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			rc, out, er := e.run("uninstall", "--config", e.cfgPath)
			if rc != 1 {
				t.Errorf("rc=%d out=%q err=%q", rc, out, er)
			}
			fi, err := os.Lstat(e.recPath())
			if err != nil {
				t.Fatalf("the foreign entry at the record's path was destroyed: %v", err)
			}
			if kind == "file" {
				if b, _ := os.ReadFile(e.recPath()); string(b) != "FOREIGN FILE" {
					t.Errorf("foreign file changed: %q", b)
				}
			} else if fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link replaced")
			}
			if !strings.Contains(out+er, "left as found") {
				t.Errorf("the output must name the record and say it was left as found:\n%s%s", out, er)
			}
		})
	}
}

// The same at the record's removal (an empty record: only finishRecord acts).
func TestUninstallRecordRemovalLeavesAForeignFileAtItsPath(t *testing.T) {
	for _, kind := range []string{"file", "link"} {
		t.Run(kind, func(t *testing.T) {
			e, _ := uninstallEnv(t)
			e.applied()
			e.writeRecord(func(r *hatsconfig.InstallRecord) { r.Folders, r.Markers = []string{}, []string{} })
			withRecordSeam(t, func(p string) {
				if err := os.Rename(p, p+".aside"); err != nil {
					t.Fatal(err)
				}
				var err error
				if kind == "file" {
					err = os.WriteFile(p, []byte("FOREIGN FILE"), 0o600)
				} else {
					err = os.Symlink(p+".aside", p)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			rc, out, er := e.run("uninstall", "--config", e.cfgPath)
			if rc != 1 {
				t.Errorf("rc=%d out=%q err=%q", rc, out, er)
			}
			fi, err := os.Lstat(e.recPath())
			if err != nil {
				t.Fatalf("the foreign entry at the record's path was destroyed: %v", err)
			}
			if kind == "file" {
				if b, _ := os.ReadFile(e.recPath()); string(b) != "FOREIGN FILE" {
					t.Errorf("foreign file changed: %q", b)
				}
			} else if fi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("link replaced")
			}
			if strings.Contains(out, "install record "+e.recPath()+": removed") {
				t.Errorf("says the record was removed:\n%s", out)
			}
		})
	}
}

// The guarded rewrite writes exactly the bytes hatsconfig.WriteInstallRecord writes.
func TestRecordGuardReplaceWritesWhatApplyWrites(t *testing.T) {
	dir := t.TempDir()
	rec := &hatsconfig.InstallRecord{Version: hatsconfig.InstallRecordVersion, InstallationID: "id", ProfilesRoot: "/x", Folders: []string{"/x/a"}, Markers: []string{"/x/a/m"}}
	a := filepath.Join(dir, "a", hatsconfig.InstallRecordName)
	b := filepath.Join(dir, "b", hatsconfig.InstallRecordName)
	os.MkdirAll(filepath.Dir(a), 0o700)
	os.MkdirAll(filepath.Dir(b), 0o700)
	if err := hatsconfig.WriteInstallRecord(a, rec); err != nil {
		t.Fatal(err)
	}
	if err := hatsconfig.WriteInstallRecord(b, &hatsconfig.InstallRecord{Version: hatsconfig.InstallRecordVersion, InstallationID: "id", ProfilesRoot: "/x"}); err != nil {
		t.Fatal(err)
	}
	g, _, err := openRecordGuard(b)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	if err := g.replace(rec); err != nil {
		t.Fatal(err)
	}
	ba, _ := os.ReadFile(a)
	bb, _ := os.ReadFile(b)
	if !bytes.Equal(ba, bb) {
		t.Errorf("bytes differ:\n%s\n%s", ba, bb)
	}
	if fi, _ := os.Stat(b); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// no temporary file is left
	ents, _ := os.ReadDir(filepath.Dir(b))
	if len(ents) != 1 {
		t.Errorf("leftovers: %v", ents)
	}
}

// A kill between the removal of a marker and of its folder leaves an empty, unmarked
// folder. The message says that `blackbird hats apply` then `blackbird hats uninstall` finishes it, and it
// does: the second run ends at the start listing. Both windows: a hat folder, and the
// profiles root itself.
func TestUninstallInterruptedRunIsFinishedByApplyThenUninstall(t *testing.T) {
	t.Run("hat folder", func(t *testing.T) {
		e, _ := uninstallEnv(t)
		before := e.applied()
		os.Remove(filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName))
		rc, out, er := e.run("uninstall", "--config", e.cfgPath)
		if rc != 1 || !strings.Contains(out, "`blackbird hats apply`") || !strings.Contains(out, "`blackbird hats uninstall` finishes it") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
		}
		if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("apply: rc=%d %q %q", rc, out, er)
		}
		if rc, out, er := e.run("uninstall", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("uninstall after apply: rc=%d %q %q", rc, out, er)
		}
		if after := treeState(t, e.base()); after != before {
			t.Errorf("not finished:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
	t.Run("profiles root", func(t *testing.T) {
		e, _ := uninstallEnv(t)
		before := e.applied()
		for _, n := range []string{"hat-keep", "hat-tmp"} {
			os.Remove(filepath.Join(e.root, n, browser.ProfileMarkerName))
			os.Remove(filepath.Join(e.root, n))
		}
		os.Remove(filepath.Join(e.root, browser.RootMarkerName)) // killed before the root's own removal
		rc, out, er := e.run("uninstall", "--config", e.cfgPath)
		if rc != 1 || !strings.Contains(out, "`blackbird hats apply`") || !strings.Contains(out, "`blackbird hats uninstall` finishes it") {
			t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
		}
		if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("apply: rc=%d %q %q", rc, out, er)
		}
		if rc, out, er := e.run("uninstall", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("uninstall after apply: rc=%d %q %q", rc, out, er)
		}
		if after := treeState(t, e.base()); after != before {
			t.Errorf("not finished:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}

// A file with the same size and the same modification time as the record, but another
// file, is not the record: the identity check, not only size and time, decides.
func TestUninstallRecordReplacedBySameSizeSameTimeFileIsLeft(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	withRecordSeam(t, func(p string) {
		fi, _ := os.Stat(p)
		b, _ := os.ReadFile(p)
		os.Rename(p, p+".aside")
		os.WriteFile(p, b, 0o600)
		os.Chtimes(p, fi.ModTime(), fi.ModTime())
	})
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out+er, "left as found") {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
	if _, err := os.Stat(e.recPath() + ".aside"); err != nil {
		t.Errorf("the original record was moved or lost: %v", err)
	}
}

// The record rewritten in place (same file, changed content) while uninstall ran is
// not replaced by a rewrite made from what was read before.
func TestUninstallRecordRewrittenInPlaceIsLeft(t *testing.T) {
	e, _ := uninstallEnv(t)
	e.applied()
	var after []byte
	withRecordSeam(t, func(p string) {
		b, _ := os.ReadFile(p)
		after = append(b, []byte("\n\n")...)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(after)
		f.Close()
	})
	rc, out, er := e.run("uninstall", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out+er, "replaced or changed") {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
	if b, _ := os.ReadFile(e.recPath()); !bytes.Equal(b, after) {
		t.Errorf("the record changed under the run was overwritten")
	}
}
