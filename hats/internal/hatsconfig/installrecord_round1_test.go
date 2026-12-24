package hatsconfig

// Regression tests on the install record: a record that is read is checked
// entry by entry, has a size limit, is replaced atomically, and a record
// carrying a pending field is refused.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

const r1ID = "0123456789abcdef0123456789abcdef"

func r1Setup(t *testing.T) (root string, f *File) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(base, "profiles")
	if err := os.MkdirAll(filepath.Join(root, "hat-keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root, &File{InstallationID: r1ID, ProfilesRoot: root}
}

func TestRound1_MatchesChecksEveryEntry(t *testing.T) {
	root, f := r1Setup(t)
	outside := filepath.Join(filepath.Dir(root), "Documents")
	os.MkdirAll(outside, 0o700)
	os.Symlink(outside, filepath.Join(root, "hat-link"))
	for name, mutate := range map[string]func(r *InstallRecord){
		"slash":           func(r *InstallRecord) { r.Folders = []string{"/"} },
		"parent of root":  func(r *InstallRecord) { r.Folders = []string{filepath.Dir(root)} },
		"sibling folder":  func(r *InstallRecord) { r.Folders = []string{outside} },
		"prefix sibling":  func(r *InstallRecord) { r.Folders = []string{root + "-other"} },
		"relative":        func(r *InstallRecord) { r.Folders = []string{"relative/path"} },
		"not clean":       func(r *InstallRecord) { r.Folders = []string{root + "/hat-keep/../hat-keep"} },
		"marker outside":  func(r *InstallRecord) { r.Markers = []string{filepath.Join(outside, "thesis.txt")} },
		"nul in folder":   func(r *InstallRecord) { r.Folders = []string{filepath.Join(root, "hat-a\x00b")} },
		"nul in marker":   func(r *InstallRecord) { r.Markers = []string{filepath.Join(root, "x\x00")} },
		"link below root": func(r *InstallRecord) { r.Folders = []string{filepath.Join(root, "hat-link")} },
		"through a link": func(r *InstallRecord) {
			r.Markers = []string{filepath.Join(root, "hat-link", browser.ProfileMarkerName)}
		},
		"trailing slash":    func(r *InstallRecord) { r.Folders = []string{root + "/"} },
		"home style tilde":  func(r *InstallRecord) { r.Folders = []string{"~/x"} },
		"empty string path": func(r *InstallRecord) { r.Markers = []string{""} },
	} {
		r := &InstallRecord{Version: 1, InstallationID: r1ID, ProfilesRoot: root, Folders: []string{}, Markers: []string{}}
		mutate(r)
		if err := r.Matches(f, "/h"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// negative control: the root itself, a hat folder and the markers are accepted.
	r := &InstallRecord{Version: 1, InstallationID: r1ID, ProfilesRoot: root,
		Folders: []string{root, filepath.Join(root, "hat-keep")},
		Markers: []string{filepath.Join(root, browser.RootMarkerName), filepath.Join(root, "hat-keep", browser.ProfileMarkerName)}}
	if err := r.Matches(f, "/h"); err != nil {
		t.Errorf("a valid record refused: %v", err)
	}
}

func TestRound1_RootThatIsALinkIsRefused(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(base, "real")
	os.Mkdir(real, 0o700)
	root := filepath.Join(base, "profiles")
	os.Symlink(real, root)
	f := &File{InstallationID: r1ID, ProfilesRoot: root}
	r := &InstallRecord{Version: 1, InstallationID: r1ID, ProfilesRoot: root, Folders: []string{root}, Markers: []string{}}
	if err := r.Matches(f, "/h"); err == nil {
		t.Error("a root that is a link accepted")
	}
}

func TestRound1_LoadHasASizeLimit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, InstallRecordName)
	body := `{"version":1,"installation_id":"` + r1ID + `","profiles_root":"/x","folders":[],"markers":[]}`
	os.WriteFile(p, []byte(body+strings.Repeat(" ", MaxInstallRecordBytes)), 0o600)
	if _, err := LoadInstallRecord(p); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("an oversized record: %v", err)
	}
	os.WriteFile(p, []byte(body+strings.Repeat(" ", 1000)), 0o600)
	if _, err := LoadInstallRecord(p); err != nil {
		t.Errorf("a small record: %v", err)
	}
}

// A link whose target is a valid record is still refused (not read through).
func TestRound1_LoadRefusesALinkToAValidRecord(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := WriteInstallRecord(target, newRec()); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, InstallRecordName)
	os.Symlink(target, link)
	if _, err := LoadInstallRecord(link); err == nil {
		t.Error("read through a link")
	}
	if _, err := LoadInstallRecord(target); err != nil {
		t.Errorf("the control record: %v", err)
	}
}

// Replacing a record is a rename of a new file, never a write into the old one.
func TestRound1_WriteReplacesAtomically(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, InstallRecordName)
	r := newRec()
	if err := WriteInstallRecord(p, r); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(p)
	f, _ := os.Open(p) // an open handle on the old file keeps seeing the old bytes
	defer f.Close()
	r.Add([]string{"/x/y/added-folder"}, nil)
	if err := WriteInstallRecord(p, r); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	if os.SameFile(before, after) {
		t.Error("the record was rewritten in place, not replaced")
	}
	old := make([]byte, 4096)
	n, _ := f.Read(old)
	if strings.Contains(string(old[:n]), "added-folder") {
		t.Error("the old file was written into")
	}
}

// A record with a pending field (the mechanism of the first versions) is refused, as
// is any record with an unknown field.
func TestRound2_LoadRefusesAPendingField(t *testing.T) {
	root, _ := r1Setup(t)
	for _, v := range []string{`["` + root + `"]`, `null`, `[]`} {
		p := filepath.Join(t.TempDir(), "r.json")
		raw := `{"version":1,"installation_id":"` + r1ID + `","profiles_root":"` + root + `","folders":[],"markers":[],"pending":` + v + `}`
		os.WriteFile(p, []byte(raw), 0o600)
		if _, err := LoadInstallRecord(p); err == nil || !strings.Contains(err.Error(), "does not accept") {
			t.Errorf("pending=%s: err=%v", v, err)
		}
	}
	p := filepath.Join(t.TempDir(), "ok.json")
	os.WriteFile(p, []byte(`{"version":1,"installation_id":"`+r1ID+`","profiles_root":"`+root+`","folders":[],"markers":[]}`), 0o600)
	if _, err := LoadInstallRecord(p); err != nil {
		t.Errorf("a record without the field refused: %v", err)
	}
}

// The limit is exact: 1 MiB is read, one byte more is refused.
func TestRound2_LoadSizeLimitBoundary(t *testing.T) {
	p := filepath.Join(t.TempDir(), InstallRecordName)
	body := `{"version":1,"installation_id":"` + r1ID + `","profiles_root":"/x","folders":[],"markers":[]}`
	os.WriteFile(p, []byte(body+strings.Repeat(" ", MaxInstallRecordBytes-len(body))), 0o600)
	if _, err := LoadInstallRecord(p); err != nil {
		t.Errorf("a record of exactly the limit: %v", err)
	}
	os.WriteFile(p, []byte(body+strings.Repeat(" ", MaxInstallRecordBytes-len(body)+1)), 0o600)
	if _, err := LoadInstallRecord(p); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("a record one byte over the limit: %v", err)
	}
}
