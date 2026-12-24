package hatsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

const home = "/data/people/example"

const testID = "0123456789abcdef0123456789abcdef"

func valid() *File {
	f, err := Parse([]byte(Starter(testID)))
	if err != nil {
		panic(err)
	}
	return f
}

func TestStarterRoundTrip(t *testing.T) {
	f, err := Parse([]byte(Starter(testID)))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Validate(home); err != nil {
		t.Fatalf("starter does not validate: %v", err)
	}
	if len(f.Hats) != 2 || f.Hats[0].Class != ClassDurable || f.Hats[1].Class != ClassThrowaway {
		t.Fatalf("starter should hold one hat of each class: %+v", f.Hats)
	}
	cfg := f.ToBrowserConfig(home)
	if cfg.InstallationID != testID || f.Owner(false).ID != testID || f.Owner(false).AdoptLegacy || !f.Owner(true).AdoptLegacy {
		t.Fatalf("installation id not carried: %+v %+v", cfg, f.Owner(true))
	}
	if !cfg.Configured || cfg.DefaultHat != "everyday" || len(cfg.Hats) != 2 {
		t.Fatalf("bad conversion: %+v", cfg)
	}
	if !cfg.QuietBrowserOutput || !cfg.StrictBinaryPath {
		t.Fatalf("standalone configuration must be quiet and strict: %+v", cfg)
	}
	if cfg.ManagedRoot != "/data/people/example/Library/Application Support/blackbird/hats/profiles" {
		t.Fatalf("ManagedRoot = %q", cfg.ManagedRoot)
	}
	if cfg.Hats[1].ProfileDir != cfg.ManagedRoot+"/hat-scratch" || cfg.Hats[1].Durability != ClassThrowaway {
		t.Fatalf("hat conversion wrong: %+v", cfg.Hats[1])
	}
}

func TestParseStrict(t *testing.T) {
	cases := map[string]string{
		"unknown top key": "schema_version: 2\nbogus: 1\n",
		"unknown hat key": "schema_version: 2\nhats:\n  - name: a\n    nope: 1\n",
		"unknown browser": "schema_version: 2\nbrowser:\n  proxy: x\n",
		"empty":           "",
		"two documents":   "schema_version: 2\n---\nschema_version: 2\n",
		"wrong type":      "schema_version: one\n",
	}
	for n, in := range cases {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: expected error", n)
		}
	}
}

func TestValidateRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*File)
		want   string
	}{
		{"bad schema version", func(f *File) { f.SchemaVersion = 3 }, "schema_version"},
		{"schema version 1 names installation_id", func(f *File) { f.SchemaVersion = 1 }, "installation_id"},
		{"missing installation id", func(f *File) { f.InstallationID = "" }, "installation_id"},
		{"upper-case installation id", func(f *File) { f.InstallationID = strings.ToUpper(testID[:30] + "ab") }, "installation_id"},
		{"short installation id", func(f *File) { f.InstallationID = testID[:31] }, "installation_id"},
		{"long installation id", func(f *File) { f.InstallationID = testID + "0" }, "installation_id"},
		{"non-hex installation id", func(f *File) { f.InstallationID = testID[:31] + "g" }, "installation_id"},
		{"missing root", func(f *File) { f.ProfilesRoot = "" }, "profiles_root is required"},
		{"relative root", func(f *File) { f.ProfilesRoot = "profiles/x" }, "absolute"},
		{"root is home", func(f *File) { f.ProfilesRoot = "~" }, "home directory"},
		{"root is home abs", func(f *File) { f.ProfilesRoot = home }, "home directory"},
		{"root is slash", func(f *File) { f.ProfilesRoot = "/" }, "must not be /"},
		{"root parent of home", func(f *File) { f.ProfilesRoot = "/data/people" }, "parent of the home"},
		{"root dotdot", func(f *File) { f.ProfilesRoot = "~/a/../b" }, ".."},
		{"root too shallow", func(f *File) { f.ProfilesRoot = "/profiles" }, "shallow"},
		{"no hats", func(f *File) { f.Hats = nil }, "at least one hat"},
		{"empty name", func(f *File) { f.Hats[0].Name = "" }, "name is required"},
		{"duplicate name", func(f *File) { f.Hats[1].Name = f.Hats[0].Name }, "duplicate"},
		{"name slash", func(f *File) { f.Hats[0].Name = "a/b" }, "name must be"},
		{"name dotdot", func(f *File) { f.Hats[0].Name = ".." }, "name must be"},
		{"name uppercase", func(f *File) { f.Hats[0].Name = "Work" }, "name must be"},
		{"name leading dash", func(f *File) { f.Hats[0].Name = "-x" }, "name must be"},
		{"name too long", func(f *File) { f.Hats[0].Name = strings.Repeat("a", 33) }, "name must be"},
		{"class other", func(f *File) { f.Hats[0].Class = "ephemeral" }, "class must be exactly"},
		{"class empty", func(f *File) { f.Hats[0].Class = "" }, "class must be exactly"},
		{"bad color", func(f *File) { f.Hats[0].ThemeColor = "red" }, "theme_color"},
		{"color out of range", func(f *File) { f.Hats[0].ThemeColor = "1,2,300" }, "theme_color"},
		{"hat flag no dashes", func(f *File) { f.Hats[0].LaunchFlags = []string{"nodashes"} }, "launch_flags"},
		{"hat flag user-data-dir", func(f *File) { f.Hats[0].LaunchFlags = []string{"--user-data-dir=/x"} }, "--user-data-dir"},
		{"browser flag whitespace", func(f *File) { f.Browser.LaunchFlags = []string{"--a b"} }, "browser.launch_flags"},
		{"binary relative", func(f *File) { f.Browser.BinaryPath = "chrome" }, "binary_path"},
		{"default missing", func(f *File) { f.DefaultHat = "" }, "default_hat is required"},
		{"default unknown", func(f *File) { f.DefaultHat = "nope" }, "not one of"},
	}
	for _, c := range cases {
		f := valid()
		c.mutate(f)
		err := f.Validate(home)
		if err == nil {
			t.Errorf("%s: expected error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.name, err, c.want)
		}
	}
}

func TestValidateAccepts(t *testing.T) {
	f := valid()
	f.Hats[0].ThemeColor = "10,20,30"
	f.Hats[0].LaunchFlags = []string{"--lang=en-US"}
	f.Browser.BinaryPath = "/opt/browser/bin"
	f.ProfilesRoot = "/var/lib/example/profiles"
	if err := f.Validate(home); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndDefaultPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(Starter(testID)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p + ".missing"); err == nil {
		t.Fatal("expected error for missing file")
	}
	d, err := DefaultPath()
	if err != nil || !strings.HasSuffix(d, filepath.Join("blackbird", "hats", "config.yaml")) {
		t.Fatalf("DefaultPath = %q, %v", d, err)
	}
}

// Root identity: a case-different spelling of home is refused, and hat
// names differing only by case are duplicates.
func TestRootIdentityAndFoldedDuplicates(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := filepath.Join(base, "Users", "Alice")
	if err := os.MkdirAll(h, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "Users", "CaseProbe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := valid()
	if _, err := os.Stat(filepath.Join(base, "users", "caseprobe")); err == nil {
		f.ProfilesRoot = filepath.Join(base, "users", "alice")
		if f.Validate(h) == nil {
			t.Errorf("case-variant home accepted as profiles_root")
		}
		f.ProfilesRoot = filepath.Join(base, "USERS")
		if f.Validate(h) == nil {
			t.Errorf("case-variant parent of home accepted as profiles_root")
		}
	} else {
		t.Log("case-sensitive volume: skipping the case-variant root checks")
	}
	link := filepath.Join(base, "lnk")
	if err := os.Symlink(h, link); err != nil {
		t.Fatal(err)
	}
	f.ProfilesRoot = link
	if f.Validate(h) == nil {
		t.Errorf("symlink to home accepted as profiles_root")
	}
	f.ProfilesRoot = filepath.Join(base, "Users")
	if f.Validate(h) == nil {
		t.Errorf("parent of home accepted as profiles_root")
	}
	f = valid()
	f.Hats = append(f.Hats, Hat{Name: "Everyday", Class: ClassDurable})
	if err := f.Validate(home); err == nil || !strings.Contains(err.Error(), "duplicate hat name") {
		t.Errorf("case-duplicate hat not reported as duplicate: %v", err)
	}
}

// The same checks at the loader: the same validation launch uses.
func TestValidateRejectsNestedAndApplicationRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := filepath.Join(base, "home")
	outer := filepath.Join(base, "data", "profiles")
	if err := os.MkdirAll(filepath.Join(outer, "hat-tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outer, browser.RootMarkerName), []byte(`{"tool":"hats-managed","version":1,"kind":"root"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{
		"nested in a root":        filepath.Join(outer, "hat-tmp", "inner"),
		"nested deep, absent":     filepath.Join(outer, "hat-tmp", "a", "b", "c"),
		"chrome data directory":   h + "/Library/Application Support/Google/Chrome",
		"keychains":               h + "/Library/Keychains",
		"iCloud drive":            h + "/Library/Mobile Documents/com~apple~CloudDocs/x",
		"documents subfolder":     h + "/Documents/hats",
		"homebrew":                "/opt/homebrew/hats",
		"usr local":               "/usr/local/hats",
		"application support dir": h + "/Library/Application Support",
	} {
		f := valid()
		f.ProfilesRoot = root
		if err := f.Validate(h); err == nil {
			t.Errorf("%s: accepted %s", name, root)
		}
	}
	f := valid()
	f.ProfilesRoot = h + "/Library/Application Support/blackbird/hats/profiles"
	if err := f.Validate(h); err != nil {
		t.Errorf("default root refused: %v", err)
	}
}

// The loader refuses anything that is not a regular file before it
// reads, reads with a bound, and still loads a normal file.
func TestLoadRefusesNonRegularAndOversize(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.yaml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no mkfifo:", err)
	}
	type res struct{ err error }
	ch := make(chan res, 1)
	go func() { _, err := Load(fifo); ch <- res{err} }()
	select {
	case r := <-ch:
		if r.err == nil || !strings.Contains(r.err.Error(), "not a regular file") {
			t.Errorf("named pipe: err %v", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Load hung on a named pipe")
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("directory: err %v", err)
	}
	big := filepath.Join(dir, "big.yaml")
	if err := os.WriteFile(big, []byte(strings.Repeat("#", MaxConfigBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("oversize: err %v", err)
	}
	ok := filepath.Join(dir, "ok.yaml")
	if err := os.WriteFile(ok, []byte("schema_version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err := Load(ok); err != nil || f.SchemaVersion != 2 {
		t.Errorf("normal file: %v %v", f, err)
	}
}

// One test per defense of Load, each driven through the seam that runs
// between the Stat and the open. Each fails when its defense is removed.
func loadWithSwap(t *testing.T, path string, swap func()) error {
	t.Helper()
	loadAfterStat = func(string) { swap() }
	t.Cleanup(func() { loadAfterStat = nil })
	ch := make(chan error, 1)
	go func() { _, err := Load(path); ch <- err }()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Load hung")
		return nil
	}
}

// (a) O_NONBLOCK: a FIFO swapped in after the Stat does not block the open.
func TestLoadSwappedToFifoAfterStat_NoHang(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("schema_version: 2\n"), 0o600)
	err := loadWithSwap(t, p, func() {
		os.Remove(p)
		if e := syscall.Mkfifo(p, 0o600); e != nil {
			t.Fatal(e)
		}
	})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err %v", err)
	}
}

// (b) the handle re-check: a non-regular file swapped in after the Stat is refused by name.
func TestLoadSwappedToDirAfterStat_RefusedByHandleCheck(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("schema_version: 2\n"), 0o600)
	err := loadWithSwap(t, p, func() {
		os.Remove(p)
		os.Mkdir(p, 0o700)
	})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err %v", err)
	}
}

// (c) the post-read size check: a file grown past the limit after the Stat is refused,
// never parsed from a truncated read.
func TestLoadGrownAfterStat_RefusedNotTruncated(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("schema_version: 2\n"), 0o600)
	err := loadWithSwap(t, p, func() {
		fh, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		fh.WriteString("#" + strings.Repeat("x", MaxConfigBytes) + "\n")
		fh.Close()
	})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err %v", err)
	}
}

// A file written for a newer schema version, with a key this program does not know, is
// reported as an unsupported version, not as an unknown key. A file with the current
// version and an unknown key is still an unknown key (negative control).
func TestParse_NewerVersionReportedAsVersion(t *testing.T) {
	_, err := Parse([]byte("schema_version: 3\ninstallation_id: x\nnew_section:\n  a: 1\n"))
	if err == nil || !strings.Contains(err.Error(), "schema_version 3 is newer") {
		t.Fatalf("newer version: got %v", err)
	}
	if strings.Contains(err.Error(), "new_section") {
		t.Errorf("the error names the unknown key instead of the version: %v", err)
	}
	_, err = Parse([]byte("schema_version: 2\nnew_section:\n  a: 1\n"))
	if err == nil || !strings.Contains(err.Error(), "new_section") {
		t.Fatalf("negative control: current version with an unknown key: got %v", err)
	}
}
