package browser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences of inspection and of the database copy, reached with ordinary inputs.

func TestInspectStatRefusalSentence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(file, "profile") // a file where a folder is needed
	_, err := testConfig().InspectProfile(dir)
	if err == nil || !strings.HasPrefix(err.Error(), "inspect: stat "+dir+": ") {
		t.Errorf("got %v", err)
	}
	// control: a folder that is simply absent is not an error
	res, err := testConfig().InspectProfile(filepath.Join(t.TempDir(), "absent"))
	if err != nil || res.Exists {
		t.Errorf("control: %+v %v", res, err)
	}
}

func TestCopyDBSentences(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "absent.db")
	if _, err := copyDBToTemp(missing, "x-*.db"); err == nil || !strings.HasPrefix(err.Error(), "copy db: open "+missing+": ") {
		t.Errorf("open: %v", err)
	}
	good := filepath.Join(dir, "good.db")
	if err := os.WriteFile(good, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := copyDBToTemp(good, "a/b-*.db"); err == nil || !strings.HasPrefix(err.Error(), "copy db: create temp: ") {
		t.Errorf("create temp: %v", err)
	}
	// a folder where the database file should be: it opens, but cannot be read as a file
	if _, err := copyDBToTemp(dir, "x-*.db"); err == nil || !strings.HasPrefix(err.Error(), "copy db: copy: ") {
		t.Errorf("copy: %v", err)
	}
	// control: a real file is copied
	p, err := copyDBToTemp(good, "x-*.db")
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	os.Remove(p)
}

// The copy is closed before it is used; a failing close is reported and the temporary
// file is removed. The close is made to fail by the test (the closer runs, then reports
// an error), because a real disk write error at close cannot be caused on the test host.
func TestCopyDBCloseFailureSentenceAndCleanup(t *testing.T) {
	tmpdir := t.TempDir()
	t.Setenv("TMPDIR", tmpdir)
	good := filepath.Join(t.TempDir(), "good.db")
	if err := os.WriteFile(good, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := closeCopy
	t.Cleanup(func() { closeCopy = orig })
	closeCopy = func(f *os.File) error {
		f.Close()
		return errors.New("injected: disk full")
	}
	p, err := copyDBToTemp(good, "x-*.db")
	if err == nil || err.Error() != "copy db: close: injected: disk full" || p != "" {
		t.Fatalf("path %q err %v", p, err)
	}
	if es, _ := os.ReadDir(tmpdir); len(es) != 0 {
		t.Errorf("the temporary copy was left behind: %v", es)
	}
	// control: with the real closer the copy is made and is left for the caller
	closeCopy = orig
	p, err = copyDBToTemp(good, "x-*.db")
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	if _, serr := os.Stat(p); serr != nil {
		t.Errorf("control: the copy is missing: %v", serr)
	}
	os.Remove(p)
}

// A file that is not a database makes the sqlite3 program fail; the sentence says so.
func TestSqliteQueryOfANonDatabaseSentence(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sqlite3"); err != nil {
		t.Skip("no sqlite3 program on this system")
	}
	notdb := filepath.Join(t.TempDir(), "notdb")
	if err := os.WriteFile(notdb, []byte("this is plain text, not a database file at all......"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := realSqliteQuery(notdb, "select count(*) from cookies")
	if err == nil || !strings.HasPrefix(err.Error(), "sqlite3 exec: exit status ") {
		t.Errorf("got %v", err)
	}
}
