package hatsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newRec() *InstallRecord {
	return &InstallRecord{Version: InstallRecordVersion, InstallationID: "0123456789abcdef0123456789abcdef", ProfilesRoot: "/x/y", Folders: []string{}, Markers: []string{}}
}

func TestInstallRecordRoundTripAndAdd(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, InstallRecordName)
	r := newRec()
	if !r.Add([]string{"/x/y"}, []string{"/x/y/.m"}) {
		t.Fatal("Add of new items reported no change")
	}
	if r.Add([]string{"/x/y"}, []string{"/x/y/.m"}) {
		t.Error("Add of listed items reported a change")
	}
	if err := WriteInstallRecord(p, r); err != nil {
		t.Fatal(err)
	}
	got, err := LoadInstallRecord(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Folders) != 1 || got.Folders[0] != "/x/y" || got.Markers[0] != "/x/y/.m" || got.ProfilesRoot != "/x/y" {
		t.Errorf("got %+v", got)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("temporary file left behind: %v", ents)
	}
}

func TestInstallRecordStrictLoad(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"unknown key":   `{"version":1,"installation_id":"a","profiles_root":"/x","folders":[],"markers":[],"extra":1}`,
		"wrong version": `{"version":2,"installation_id":"a","profiles_root":"/x","folders":[],"markers":[]}`,
		"two values":    `{"version":1,"folders":[],"markers":[]} {}`,
		"not json":      `nope`,
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o600)
		if _, err := LoadInstallRecord(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := LoadInstallRecord(filepath.Join(dir, "absent")); !os.IsNotExist(err) {
		t.Errorf("absent: %v", err)
	}
}

func TestInstallRecordRefusesSymlinkAndMismatch(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("keep"), 0o600)
	link := filepath.Join(dir, InstallRecordName)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteInstallRecord(link, newRec()); err == nil {
		t.Error("wrote through a symbolic link")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("the link target was changed: %q", b)
	}
	if _, err := LoadInstallRecord(link); err == nil {
		t.Error("loaded a symbolic link")
	}
	f := &File{InstallationID: "0123456789abcdef0123456789abcdef", ProfilesRoot: "/x/y"}
	if err := newRec().Matches(f, "/home/u"); err != nil {
		t.Errorf("matching record refused: %v", err)
	}
	f.InstallationID = "fedcba9876543210fedcba9876543210"
	if err := newRec().Matches(f, "/home/u"); err == nil || !strings.Contains(err.Error(), "another installation") {
		t.Errorf("other installation: %v", err)
	}
	f.InstallationID = "0123456789abcdef0123456789abcdef"
	f.ProfilesRoot = "/x/z"
	if err := newRec().Matches(f, "/home/u"); err == nil {
		t.Error("other root accepted")
	}
}

func TestInstallRecordPathIsBesideTheConfiguration(t *testing.T) {
	if got := InstallRecordPath("/c/hats/config.yaml"); got != "/c/hats/"+InstallRecordName {
		t.Errorf("got %s", got)
	}
}
