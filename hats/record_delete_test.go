package hats

// Deleting by identity: the install record is removed by the identity the guard holds, and no
// error path of the guarded rewrite deletes by name.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func newGuard(t *testing.T) (string, *recordGuard) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, hatsconfig.InstallRecordName)
	rec := &hatsconfig.InstallRecord{Version: hatsconfig.InstallRecordVersion, InstallationID: "id", ProfilesRoot: "/x"}
	if err := hatsconfig.WriteInstallRecord(p, rec); err != nil {
		t.Fatal(err)
	}
	g, _, err := openRecordGuard(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.close)
	return p, g
}

func TestRecordGuardRemove_NormalPath(t *testing.T) {
	p, g := newGuard(t)
	if err := g.remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatalf("record still there: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 0 {
		t.Errorf("leftovers: %v", ents)
	}
}

// A file swapped in after the last check, while the record is moved aside, is put back
// at the record's name and never deleted; the record that was moved is kept.
func TestRecordGuardRemove_SwappedAfterCheck_ForeignSurvives(t *testing.T) {
	p, g := newGuard(t)
	browser.FileRemoveAfterRename = func(tomb string) {
		tp := filepath.Join(filepath.Dir(p), tomb)
		os.Rename(tp, filepath.Join(filepath.Dir(p), "moved-record"))
		os.WriteFile(tp, []byte("USER DATA"), 0o600)
	}
	t.Cleanup(func() { browser.FileRemoveAfterRename = nil })
	if err := g.remove(); err == nil {
		t.Fatal("accepted")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "USER DATA" {
		t.Fatalf("foreign file lost or changed: %v %q", err, b)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(p), "moved-record")); err != nil {
		t.Errorf("moved record lost: %v", err)
	}
}

// A link at the record's name is refused before anything is moved.
func TestRecordGuardRemove_LinkAtName_TargetSurvives(t *testing.T) {
	p, g := newGuard(t)
	target := filepath.Join(filepath.Dir(p), "target")
	os.WriteFile(target, []byte("keep"), 0o600)
	os.Rename(p, filepath.Join(filepath.Dir(p), "moved-record"))
	os.Symlink(target, p)
	if err := g.remove(); err == nil {
		t.Fatal("accepted")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("target changed")
	}
}

// replace: a failure after the temporary file was created never deletes by name. The
// temporary name is replaced by a foreign file just before the check fails; it stays.
func TestRecordGuardReplace_FailedCheck_DoesNotDeleteByName(t *testing.T) {
	p, g := newGuard(t)
	dir := filepath.Dir(p)
	old := recordBeforeCheck
	recordBeforeCheck = func(string) {
		// the record changes under the guard: the check fails
		os.WriteFile(p, []byte("changed by someone else"), 0o600)
		// and a foreign file is put at the temporary name
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			if len(e.Name()) > len(hatsconfig.InstallRecordName)+4 && e.Name()[:len(hatsconfig.InstallRecordName)+4] == hatsconfig.InstallRecordName+".tmp" {
				os.Remove(filepath.Join(dir, e.Name()))
				os.WriteFile(filepath.Join(dir, e.Name()), []byte("FOREIGN"), 0o600)
			}
		}
	}
	t.Cleanup(func() { recordBeforeCheck = old })
	rec := &hatsconfig.InstallRecord{Version: hatsconfig.InstallRecordVersion, InstallationID: "id", ProfilesRoot: "/x"}
	if err := g.replace(rec); err == nil {
		t.Fatal("accepted")
	}
	found := false
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if b, _ := os.ReadFile(filepath.Join(dir, e.Name())); string(b) == "FOREIGN" {
			found = true
		}
	}
	if !found {
		t.Error("the foreign file at the temporary name was deleted")
	}
}
