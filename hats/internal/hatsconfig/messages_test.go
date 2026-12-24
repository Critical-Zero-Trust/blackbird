package hatsconfig

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The sentences of refusals that other tests drive only by their kind.

func TestParseEmptyAndTwoDocumentsSentences(t *testing.T) {
	_, err := Parse([]byte(""))
	if err == nil || err.Error() != "config is empty" {
		t.Errorf("empty: %v", err)
	}
	_, err = Parse([]byte("schema_version: 2\n---\nschema_version: 2\n"))
	if err == nil || err.Error() != "config: more than one YAML document" {
		t.Errorf("two documents: %v", err)
	}
	// control: one document is not refused for either reason
	if _, err := Parse([]byte("schema_version: 2\n")); err != nil && (strings.Contains(err.Error(), "config is empty") || strings.Contains(err.Error(), "more than one")) {
		t.Errorf("control: %v", err)
	}
}

func TestRecordEntryWithNulByteSentence(t *testing.T) {
	root, f := r1Setup(t)
	for name, r := range map[string]*InstallRecord{
		"folder": {Version: 1, InstallationID: r1ID, ProfilesRoot: root, Folders: []string{filepath.Join(root, "hat-a\x00b")}, Markers: []string{}},
		"marker": {Version: 1, InstallationID: r1ID, ProfilesRoot: root, Folders: []string{}, Markers: []string{filepath.Join(root, "x\x00")}},
	} {
		err := r.Matches(f, "/h")
		if err == nil || !strings.Contains(err.Error(), "which holds a NUL byte") {
			t.Errorf("%s: %v", name, err)
		}
	}
	ok := &InstallRecord{Version: 1, InstallationID: r1ID, ProfilesRoot: root, Folders: []string{filepath.Join(root, "hat-keep")}, Markers: []string{}}
	if err := ok.Matches(f, "/h"); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestLockTimeoutSentenceEndsWithTryAgain(t *testing.T) {
	rec := filepath.Join(t.TempDir(), InstallRecordName)
	un, err := LockInstallRecord(rec)
	if err != nil {
		t.Fatal(err)
	}
	defer un()
	shortWait(t, 50*time.Millisecond)
	_, err = LockInstallRecord(rec)
	if !errors.Is(err, ErrInstallRecordLocked) || err.Error() != "another blackbird hats command is changing the install record; try again in a moment" {
		t.Fatalf("sentence: %v", err)
	}
}
