package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type nameRec struct{ events []string }

func (r *nameRec) Info(e string, _ map[string]any)  { r.events = append(r.events, e) }
func (r *nameRec) Warn(e string, _ map[string]any)  { r.events = append(r.events, e) }
func (r *nameRec) Error(e string, _ map[string]any) { r.events = append(r.events, e) }

// With no Names (the standalone hats command) events take the neutral prefix, a nil
// logger emits nothing, and no legacy folder is recognised.
func TestZeroNames_NeutralPrefixAndNoLegacyFolder(t *testing.T) {
	tempHome(t)
	root := t.TempDir()
	// The folder name is the full-names legacy folder, taken from the neutral names
	// file, not written out here: zero Names must not fall back to it.
	d := filepath.Join(root, fullTestNames().LegacyFolder, "tw")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Hats: []Hat{{Name: "tw", Durability: "throwaway", ProfileDir: d}}}
	rec := &nameRec{}
	ReapThrowaway(cfg, Deps{Log: rec}, func(string) bool { return false })
	if len(rec.events) != 1 || rec.events[0] != "hats.reap.skip_unsafe" {
		t.Fatalf("events = %v, want [hats.reap.skip_unsafe]", rec.events)
	}
	if _, err := os.Stat(d); err != nil {
		t.Error("zero Names must not treat the legacy folder as a purgeable folder")
	}
	ReapThrowaway(cfg, Deps{}, func(string) bool { return false }) // nil logger: must not panic
}

// The plist comments come from Names; a changed banner changes the output, and a
// comment line that would end the XML comment early is refused.
func TestPlistComment_FromNamesAndRefusesDashes(t *testing.T) {
	cfg := testConfig()
	base, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Names.PlistBanner = []string{"changed banner"}
	changed, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(base) == string(changed) || !strings.Contains(string(changed), "changed banner") {
		t.Fatal("negative control: banner change did not reach the plist")
	}
	cfg.Names.PlistBanner = []string{"bad -- line"}
	if _, err := ChromePlistEmitter(cfg); err == nil {
		t.Fatal("a comment line containing -- must be refused")
	}
}

func TestChromePlistEmitter_UnconfiguredHint(t *testing.T) {
	_, err := ChromePlistEmitter(Config{Names: Names{EmitCommand: "tool emit"}})
	want := "browser: the configuration has no browser block — run `tool emit` only when browser: is configured"
	if err == nil || err.Error() != want {
		t.Fatalf("with an emit command: got %v, want %q", err, want)
	}
	_, err = ChromePlistEmitter(Config{})
	if err == nil || err.Error() != "browser: the configuration has no browser block" {
		t.Fatalf("with empty names: got %v", err)
	}
}
