package browser

// Deleting by identity: put-back never replaces, the legacy path
// is tied to the handle, and the sweep reports.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenameNoReplace_NeverReplaces(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	writeF(t, filepath.Join(d, "src"), "SRC")
	writeF(t, filepath.Join(d, "taken-file"), "FILE")
	os.Mkdir(filepath.Join(d, "taken-dir"), 0o700)
	for _, to := range []string{"taken-file", "taken-dir"} {
		if err := renameNoReplace(r, "src", to); err == nil {
			t.Fatalf("renamed over %s", to)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(d, "taken-file")); string(b) != "FILE" {
		t.Errorf("file replaced: %q", b)
	}
	mustExist(t, filepath.Join(d, "taken-dir"), "taken-dir")
	mustExist(t, filepath.Join(d, "src"), "source")
	if err := renameNoReplace(r, "src", "free"); err != nil {
		t.Fatalf("free name: %v", err)
	}
	mustExist(t, filepath.Join(d, "free"), "renamed file")
}

// Deterministic: a new file appears at the original name while the refused file is
// being put back. It is not replaced; the refused file stays at the tombstone name and
// the error names it.
func TestRemoveFileIfSame_PutBackNameTaken_NothingReplaced(t *testing.T) {
	d := t.TempDir()
	r := mustRoot(t, d)
	defer r.Close()
	writeF(t, filepath.Join(d, "m"), "checked")
	want, _ := r.Lstat("m")
	var tombPath string
	FileRemoveAfterRename = func(tomb string) {
		tombPath = filepath.Join(d, tomb)
		os.Rename(tombPath, filepath.Join(d, "checked-aside"))
		os.WriteFile(tombPath, []byte("refused"), 0o600)
		os.WriteFile(filepath.Join(d, "m"), []byte("NEWCOMER"), 0o600) // created after the move
	}
	t.Cleanup(func() { FileRemoveAfterRename = nil })
	err := RemoveFileIfSame(r, "m", want)
	if err == nil || !strings.Contains(err.Error(), filepath.Base(tombPath)) {
		t.Fatalf("want an error naming the tombstone, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "m")); string(b) != "NEWCOMER" {
		t.Errorf("the file at the original name was replaced: %q", b)
	}
	if b, _ := os.ReadFile(tombPath); string(b) != "refused" {
		t.Errorf("the refused file was lost: %q", b)
	}
}

type recLog struct{ events []string }

func (l *recLog) Info(e string, f map[string]any)  { l.events = append(l.events, "info:"+e) }
func (l *recLog) Warn(e string, f map[string]any)  { l.events = append(l.events, "warn:"+e) }
func (l *recLog) Error(e string, f map[string]any) { l.events = append(l.events, "error:"+e) }

func TestLogSweep_ReportsRemovedSkippedAndErrors(t *testing.T) {
	l := &recLog{}
	logSweep(Config{}, l)([]string{"a"}, []string{"b"}, []error{os.ErrPermission})
	got := strings.Join(l.events, ",")
	for _, w := range []string{"info:hats.sweep.removed", "warn:hats.sweep.skipped", "warn:hats.sweep.error"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %s in %s", w, got)
		}
	}
}

// The purge hands the sweep's outcome to the report: a finished tombstone and a skipped one.
func TestPurgeManagedLog_ReportsSweep(t *testing.T) {
	f := newTombFixture(t)
	good := tombstonePrefix + strings.Repeat("a", 32)
	plantTombData(filepath.Join(f.root, good))
	writeF(t, filepath.Join(f.root, good, ProfileMarkerName), string(mustRead(t, filepath.Join(f.g, ProfileMarkerName))))
	skip := tombstonePrefix + strings.Repeat("b", 32)
	plantTombData(filepath.Join(f.root, skip)) // content, no marker
	var removed, skipped []string
	if _, err := purgeManagedLog(f.g, f.root, "g", testOwner, func(r, s []string, e []error) { removed, skipped = r, s }); err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != good || len(skipped) != 1 || skipped[0] != skip {
		t.Errorf("removed=%v skipped=%v", removed, skipped)
	}
}

// renameNoReplace takes one path component only : nothing leaves the folder.
func TestRenameNoReplace_RefusesPathsAndDots(t *testing.T) {
	base := t.TempDir()
	d := filepath.Join(base, "d")
	os.Mkdir(d, 0o700)
	os.Mkdir(filepath.Join(d, "sub"), 0o700)
	writeF(t, filepath.Join(d, "a"), "A")
	r := mustRoot(t, d)
	defer r.Close()
	for _, c := range [][2]string{
		{"a", "../escaped"}, {"a", "sub/in"}, {"a", "/abs"}, {"a", ""}, {"a", "."}, {"a", ".."},
		{"", "x"}, {".", "x"}, {"..", "x"}, {"sub/a", "x"}, {"a", "n\x00ul"},
	} {
		if err := renameNoReplace(r, c[0], c[1]); err == nil {
			t.Errorf("renameNoReplace(%q, %q) accepted", c[0], c[1])
		}
	}
	mustExist(t, filepath.Join(d, "a"), "the source")
	mustNotExist(t, filepath.Join(base, "escaped"), "a file outside the folder")
	mustNotExist(t, filepath.Join(d, "sub", "in"), "a file in a subfolder")
}
