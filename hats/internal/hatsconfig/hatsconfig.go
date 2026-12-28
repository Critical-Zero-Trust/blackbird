// Package hatsconfig is the standalone configuration file for the hats command:
// schema types, strict loader, validation, conversion to browser.Config, and the
// commented starter file written by `blackbird hats init`.
package hatsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

// SchemaVersion is the only schema version this package reads.
const SchemaVersion = 2

// Hat classes (the only two).
const (
	ClassDurable    = "durable"
	ClassThrowaway  = "throwaway"
	maxHatNameBytes = 32
)

// Start page values. An absent start_page means StartPageBrowser.
const (
	StartPageBrowser = "browser"
	StartPageHats    = "hats"
)

// File is the on-disk configuration. Unknown keys are an error.
type File struct {
	SchemaVersion  int     `yaml:"schema_version"`
	InstallationID string  `yaml:"installation_id"`
	ProfilesRoot   string  `yaml:"profiles_root"`
	DefaultHat     string  `yaml:"default_hat"`
	StartPage      string  `yaml:"start_page"`
	Hats           []Hat   `yaml:"hats"`
	Browser        Browser `yaml:"browser"`
	Proxy          Proxy   `yaml:"proxy"`

	// proxyPresent is set by Parse when the document has a `proxy` key at all, so a
	// section that is there but holds nothing can be told from an absent one.
	proxyPresent bool
}

// Hat is one managed profile.
type Hat struct {
	Name        string   `yaml:"name"`
	Class       string   `yaml:"class"`
	DisplayName string   `yaml:"display_name"`
	ThemeColor  string   `yaml:"theme_color"`
	LaunchFlags []string `yaml:"launch_flags"`
}

// Browser holds browser-wide settings.
type Browser struct {
	BinaryPath  string   `yaml:"binary_path"`
	LaunchFlags []string `yaml:"launch_flags"`
}

var (
	hatNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	colorRe   = regexp.MustCompile(`^(#?[0-9A-Fa-f]{6}|[0-9]{1,3},[0-9]{1,3},[0-9]{1,3})$`)
)

// Parse decodes configuration text strictly (unknown keys are an error; a second
// YAML document is an error).
func Parse(data []byte) (*File, error) {
	// Read the schema version first, so that a file written for a newer version of
	// this program is reported as an unsupported version and not as an unknown key.
	var ver struct {
		SchemaVersion int `yaml:"schema_version"`
	}
	if err := yaml.Unmarshal(data, &ver); err == nil && ver.SchemaVersion > SchemaVersion {
		return nil, fmt.Errorf("config: schema_version %d is newer than this program reads (it reads version %d); update the program or use a configuration written for version %d", ver.SchemaVersion, SchemaVersion, SchemaVersion)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("config is empty")
		}
		return nil, fmt.Errorf("config: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("config: more than one YAML document")
	}
	// Is there a proxy key at all (even `proxy:`, `proxy: ~` or `proxy: {}`)?
	var probe struct {
		Proxy yaml.Node `yaml:"proxy"`
	}
	if err := yaml.Unmarshal(data, &probe); err == nil && probe.Proxy.Kind != 0 {
		f.proxyPresent = true
	}
	return &f, nil
}

// Load reads and parses the file at path (it does not validate).
func Load(path string) (*File, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("configuration %s is not a regular file (a named pipe, socket, device or directory is refused)", path)
	}
	if fi.Size() > MaxConfigBytes {
		return nil, fmt.Errorf("configuration %s is larger than %d bytes", path, MaxConfigBytes)
	}
	if loadAfterStat != nil {
		loadAfterStat(path)
	}
	// O_NONBLOCK so a path swapped for a named pipe after the check cannot hang the open.
	fh, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	if st, err := fh.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("configuration %s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxConfigBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("configuration %s is larger than %d bytes", path, MaxConfigBytes)
	}
	return Parse(data)
}

// loadAfterStat is a test seam called between Load's Stat and its open: the instant in
// which another program can swap or grow the file. Nil in production.
var loadAfterStat func(path string)

// MaxConfigBytes is the largest configuration file that is read.
const MaxConfigBytes = 1 << 20

// ExpandRoot expands a leading "~/" (or a bare "~") using home.
func ExpandRoot(root, home string) string {
	if root == "~" {
		return home
	}
	if strings.HasPrefix(root, "~/") {
		return filepath.Join(home, root[2:])
	}
	return root
}

// Validate checks every rule and returns all problems joined, or nil. home is the
// user's home directory (used for "~" expansion and to refuse unsafe roots).
func (f *File) Validate(home string) error {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	if f.SchemaVersion != SchemaVersion {
		if f.SchemaVersion == 1 {
			add("schema_version 1 has no installation_id; set schema_version: %d and add an installation_id line (run `blackbird hats init --config <new path>` to see one generated)", SchemaVersion)
		} else {
			add("schema_version must be %d (got %d)", SchemaVersion, f.SchemaVersion)
		}
	}
	if !browser.ValidInstallationID(f.InstallationID) {
		add("installation_id must be 32 lowercase hexadecimal characters (it ties the ownership markers to this installation; do not copy it to another installation)")
	}
	if msg := checkRoot(f.ProfilesRoot, home); msg != "" {
		add("%s", msg)
	}
	if len(f.Hats) == 0 {
		add("hats: at least one hat is required")
	}
	seen := map[string]bool{}
	seenFold := map[string]string{}
	for i, h := range f.Hats {
		where := fmt.Sprintf("hats[%d]", i)
		if h.Name != "" {
			where = fmt.Sprintf("hats[%d] (%s)", i, h.Name)
		}
		switch {
		case h.Name == "":
			add("%s: name is required", where)
		case len(h.Name) > maxHatNameBytes || !hatNameRe.MatchString(h.Name):
			add("%s: name must be 1-%d characters of a-z, 0-9, '-' or '_', starting with a letter or digit", where, maxHatNameBytes)
		case seen[h.Name]:
			add("%s: duplicate hat name", where)
		}
		// Names that differ only by letter case are the same directory on a
		// case-insensitive volume. (Names are ASCII-only, so Unicode normalisation
		// forms cannot differ; any non-ASCII name is rejected above.)
		if h.Name != "" {
			fold := strings.ToLower(h.Name)
			if prev, ok := seenFold[fold]; ok && prev != h.Name {
				add("%s: duplicate hat name (differs from %q only by letter case)", where, prev)
			}
			seenFold[fold] = h.Name
		}
		seen[h.Name] = true
		if h.Class != ClassDurable && h.Class != ClassThrowaway {
			add("%s: class must be exactly %q or %q (got %q)", where, ClassDurable, ClassThrowaway, h.Class)
		}
		if h.ThemeColor != "" && !validColor(h.ThemeColor) {
			add("%s: theme_color must be \"R,G,B\" (0-255) or \"#RRGGBB\"", where)
		}
		for _, fl := range h.LaunchFlags {
			if m := checkFlag(fl); m != "" {
				add("%s: launch_flags: %s", where, m)
			}
		}
	}
	if f.DefaultHat == "" {
		add("default_hat is required")
	} else if !seen[f.DefaultHat] {
		add("default_hat %q is not one of the declared hats", f.DefaultHat)
	}
	switch f.StartPage {
	case "", StartPageBrowser, StartPageHats:
	default:
		add("start_page must be %q or %q (got %q)", StartPageBrowser, StartPageHats, f.StartPage)
	}
	for _, fl := range f.Browser.LaunchFlags {
		if m := checkFlag(fl); m != "" {
			add("browser.launch_flags: %s", m)
		}
	}
	if bp := f.Browser.BinaryPath; bp != "" && !filepath.IsAbs(bp) {
		add("browser.binary_path must be an absolute path")
	}
	for _, m := range f.proxyProblems() {
		add("%s", m)
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "\n"))
}

func validColor(s string) bool {
	if !colorRe.MatchString(s) {
		return false
	}
	if strings.Contains(s, ",") {
		for _, p := range strings.Split(s, ",") {
			n := 0
			for _, c := range p {
				n = n*10 + int(c-'0')
			}
			if n > 255 {
				return false
			}
		}
	}
	return true
}

// checkFlag rejects flags that are not "--name[=value]" or that would override the
// profile isolation the launcher sets itself.
func checkFlag(fl string) string {
	if !strings.HasPrefix(fl, "--") || len(fl) < 3 || strings.ContainsAny(fl, " \t\r\n") {
		return fmt.Sprintf("%q must look like --flag or --flag=value without whitespace", fl)
	}
	key := fl
	if i := strings.Index(fl, "="); i >= 0 {
		key = fl[:i]
	}
	if key == "--user-data-dir" {
		return "--user-data-dir is set by the launcher from the hat; it cannot be overridden"
	}
	return ""
}

// checkRoot returns a problem description for an unusable profiles_root, or "".
func checkRoot(root, home string) string {
	if root == "" {
		return "profiles_root is required"
	}
	exp := ExpandRoot(root, home)
	if !filepath.IsAbs(exp) {
		return "profiles_root must be absolute (a leading ~/ is allowed)"
	}
	for _, el := range strings.Split(root, string(filepath.Separator)) {
		if el == ".." {
			return "profiles_root must not contain .. elements"
		}
	}
	c := filepath.Clean(exp)
	if c == "/" {
		return "profiles_root must not be /"
	}
	if home != "" {
		h := filepath.Clean(home)
		if c == h {
			return "profiles_root must not be the home directory"
		}
		if strings.HasPrefix(h+string(filepath.Separator), c+string(filepath.Separator)) {
			return "profiles_root must not be a parent of the home directory"
		}
	}
	if strings.Count(c, string(filepath.Separator)) < 2 {
		return "profiles_root is too shallow to be a dedicated directory"
	}
	// Identity, not text: the same directory spelled with another letter case or
	// Unicode form, or reached through a symlink, is caught here.
	if err := browser.ValidateManagedRoot(c, home); err != nil {
		return "profiles_root: " + strings.TrimPrefix(err.Error(), "managed root ")
	}
	return ""
}

// EffectiveStartPage returns the start page, StartPageBrowser when the key is absent.
func (f *File) EffectiveStartPage() string {
	if f.StartPage == "" {
		return StartPageBrowser
	}
	return f.StartPage
}

// RootDir returns the expanded, cleaned profiles root.
func (f *File) RootDir(home string) string {
	return filepath.Clean(ExpandRoot(f.ProfilesRoot, home))
}

// ProfileDir returns the profile directory of a hat: <profiles_root>/hat-<name>.
func (f *File) ProfileDir(name, home string) string {
	return filepath.Join(f.RootDir(home), browser.ManagedProfileDirName(name))
}

// ToBrowserConfig converts a validated file to a browser.Config. The profiles
// root becomes browser.Config.ManagedRoot, so throwaway purges are confined to it.
func (f *File) ToBrowserConfig(home string) browser.Config {
	cfg := browser.Config{
		Configured:     true,
		BinaryPath:     f.Browser.BinaryPath,
		DefaultHat:     f.DefaultHat,
		LaunchFlags:    append([]string(nil), f.Browser.LaunchFlags...),
		ManagedRoot:    f.RootDir(home),
		InstallationID: f.InstallationID,
		// A standalone launch must not write on the user's terminal, and a
		// mistyped binary_path must not start some other browser.
		QuietBrowserOutput: true,
		StrictBinaryPath:   true,
	}
	for _, h := range f.Hats {
		cfg.Hats = append(cfg.Hats, browser.Hat{
			Name:        h.Name,
			Durability:  h.Class,
			ProfileDir:  f.ProfileDir(h.Name, home),
			DisplayName: h.DisplayName,
			ThemeColor:  h.ThemeColor,
			LaunchFlags: append([]string(nil), h.LaunchFlags...),
		})
	}
	return cfg
}

// Owner returns the installation identity used for ownership markers. Adopt says
// whether version 1 markers are accepted (the explicit adoption step).
func (f *File) Owner(adopt bool) browser.Owner {
	return browser.Owner{ID: f.InstallationID, AdoptLegacy: adopt}
}

// DefaultPath returns the default configuration file path under the user's
// configuration directory.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "blackbird", "hats", "config.yaml"), nil
}

// Starter returns the commented starter file written by `blackbird hats init` for the
// installation id (see browser.NewInstallationID): two hats, one of each class.
func Starter(installationID string) string {
	return strings.Replace(starterTemplate, installationIDPlaceholder, installationID, 1)
}

const installationIDPlaceholder = "@INSTALLATION_ID@"

const starterTemplate = `# hats configuration. Edit, then run: blackbird hats plan
#
# schema_version: the only supported value is 2.
schema_version: 2

# installation_id: names this installation in every ownership marker it writes, and
# is the only id whose markers it will use or delete. Generated by blackbird hats init; keep it,
# and do not copy it to another installation or change it (profiles marked with the
# old id would stop being usable). If you lost this file and ran blackbird hats init again, set
# this to the id in the root marker of your existing profiles_root to use it again.
installation_id: ` + installationIDPlaceholder + `

# profiles_root: the one directory under which every hat's browser profile lives
# (each hat gets <profiles_root>/hat-<hat name>). Throwaway profiles are deleted at
# launch. This tool creates the directory (with an ownership marker file) if it does
# not exist or is empty, and refuses a non-empty directory it did not create. It
# deletes a profile only if that profile directory carries this tool's own marker.
# It must not be your home directory, a parent of it, or a system directory.
profiles_root: ~/Library/Application Support/blackbird/hats/profiles

# default_hat: the hat that "blackbird hats launch" opens when you name none.
default_hat: everyday

# hats: each hat is a separate browser profile with its own colour.
#   name          lowercase letters, digits, '-' or '_' (used as a directory name)
#   class         durable   = the profile is kept between launches; only
#                             "blackbird hats remove" deletes it
#                 throwaway = the profile is deleted and recreated at each launch
#   display_name  optional label shown in the browser's profile chip
#   theme_color   optional "R,G,B" or "#RRGGBB" browser frame colour
#   launch_flags  optional extra browser flags for this hat only
hats:
  - name: everyday
    class: durable
    display_name: Everyday
    theme_color: "#2850C8"
  - name: scratch
    class: throwaway
    display_name: Scratch
    theme_color: "200,40,40"

# browser: optional. binary_path is the browser executable; leave it empty to
# search the standard locations. launch_flags apply to every hat.
browser:
  binary_path: ""
  launch_flags: []
`

// InstallRecordName is the file `blackbird hats apply` keeps in the configuration folder, next
// to the configuration file: the input of an uninstall.
const InstallRecordName = "install-record.json"

// InstallRecordVersion is the only install record version this package reads.
const InstallRecordVersion = 1

// InstallRecord lists what `blackbird hats apply` created: the profiles root and every folder
// and marker it made. It never lists anything that existed before apply.
type InstallRecord struct {
	Version        int      `json:"version"`
	InstallationID string   `json:"installation_id"`
	ProfilesRoot   string   `json:"profiles_root"`
	Folders        []string `json:"folders"`
	Markers        []string `json:"markers"`
}

// MaxInstallRecordBytes is the largest install record that is read.
const MaxInstallRecordBytes = 1 << 20

// InstallRecordPath returns where the record for the configuration file at
// configPath lives: in the same folder.
func InstallRecordPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), InstallRecordName)
}

// NewInstallRecord returns an empty record for this configuration.
func (f *File) NewInstallRecord(home string) *InstallRecord {
	return &InstallRecord{Version: InstallRecordVersion, InstallationID: f.InstallationID, ProfilesRoot: f.RootDir(home), Folders: []string{}, Markers: []string{}}
}

// LoadInstallRecord reads the record at path strictly (unknown keys, a second JSON
// value or another version are errors). A missing file returns an error satisfying
// errors.Is(err, os.ErrNotExist).
func LoadInstallRecord(path string) (*InstallRecord, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("install record %s is not a regular file", path)
	}
	if fi.Size() > MaxInstallRecordBytes {
		return nil, fmt.Errorf("install record %s is larger than %d bytes", path, MaxInstallRecordBytes)
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxInstallRecordBytes+1))
	fh.Close()
	if err != nil {
		return nil, err
	}
	if len(data) > MaxInstallRecordBytes {
		return nil, fmt.Errorf("install record %s is larger than %d bytes", path, MaxInstallRecordBytes)
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(data, &keys) == nil {
		if _, ok := keys["pending"]; ok {
			return nil, fmt.Errorf("install record %s: it carries a \"pending\" field, which this version never writes and does not accept", path)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r InstallRecord
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("install record %s: %w", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("install record %s: more than one JSON value", path)
	}
	if r.Version != InstallRecordVersion {
		return nil, fmt.Errorf("install record %s: version must be %d (got %d)", path, InstallRecordVersion, r.Version)
	}
	if r.Folders == nil {
		r.Folders = []string{}
	}
	if r.Markers == nil {
		r.Markers = []string{}
	}
	return &r, nil
}

// Matches returns an error unless the record belongs to this configuration (same
// installation id and profiles root) and every entry (folders, markers) is
// an absolute, clean path inside the configured root (the root itself included) that
// is not a link, nor reached through one below the root.
func (r *InstallRecord) Matches(f *File, home string) error {
	if r.InstallationID != f.InstallationID {
		return errors.New("it belongs to another installation (its installation_id differs from the configuration's)")
	}
	root := f.RootDir(home)
	if r.ProfilesRoot != root {
		return fmt.Errorf("it records the profiles root %s, not %s", r.ProfilesRoot, root)
	}
	for _, l := range [][]string{r.Folders, r.Markers} {
		for _, p := range l {
			if err := checkRecordEntry(root, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkRecordEntry refuses an entry that is not absolute, not clean, not the root or
// inside it, or that is (or lies below the root through) a symbolic link.
func checkRecordEntry(root, p string) error {
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("it lists %q, which holds a NUL byte", p)
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return fmt.Errorf("it lists %q, which is not an absolute, clean path", p)
	}
	if p != root && !strings.HasPrefix(p, root+string(filepath.Separator)) {
		return fmt.Errorf("it lists %q, which is not inside the profiles root %s", p, root)
	}
	for q := p; q != root; q = filepath.Dir(q) {
		if fi, err := os.Lstat(q); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("it lists %q, which is or lies below a symbolic link", p)
		}
	}
	if fi, err := os.Lstat(root); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("the profiles root %s is a symbolic link", root)
	}
	return nil
}

// Add records folders and markers not already listed and reports whether it added any.
func (r *InstallRecord) Add(folders, markers []string) bool {
	changed := false
	add := func(dst *[]string, items []string) {
		have := map[string]bool{}
		for _, x := range *dst {
			have[x] = true
		}
		for _, x := range items {
			if !have[x] {
				*dst = append(*dst, x)
				have[x] = true
				changed = true
			}
		}
	}
	add(&r.Folders, folders)
	add(&r.Markers, markers)
	return changed
}

// WriteInstallRecord writes the record to path atomically (a temporary file beside
// it, renamed into place, mode 0600). It replaces only a regular file at path and
// refuses anything else, a symbolic link included. A failed write leaves its temporary
// file (named <record>.tmp-*) in place: the error paths never delete by name, because
// whatever sits at that name by then may not be the file this call created.
func WriteInstallRecord(path string, r *InstallRecord) error {
	if fi, err := os.Lstat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("install record %s exists and is not a regular file", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), InstallRecordName+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return nil
}
