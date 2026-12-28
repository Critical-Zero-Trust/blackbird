package browser

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences the policy writer gives when a step of writing the machine-wide file fails.
// Every path is under a temporary folder through policySeams; nothing touches /Library.

func TestPolicyEmitSentences(t *testing.T) {
	// a key that the policy must never carry, spelled with a character reference
	err := refuseDataDestroyingKeys([]byte("<plist><dict><key>&#70;orceEphemeralProfiles</key></dict></plist>"))
	want := `browser policy: refusing to emit the policy: a <key> element decodes to "ForceEphemeralProfiles", which the policy must never carry (it acts on every profile that reads the file); the text spells it in an encoded form (character reference, entity, CDATA or split text) — remove it from the browser: policy strings`
	if err == nil || err.Error() != want {
		t.Errorf("encoded key: %v", err)
	}
	// a comment line that holds two hyphens would end the comment early
	cfg := testConfig()
	cfg.Names.PlistBanner = []string{"managed -- by hand"}
	if _, err := ChromePlistEmitter(cfg); err == nil || err.Error() != `browser policy: build plist data: browser policy: plist comment line contains "--"` {
		t.Errorf("comment: %v", err)
	}
	// control: the same configuration without the hyphens emits
	cfg.Names.PlistBanner = []string{"managed by hand"}
	if _, err := ChromePlistEmitter(cfg); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestPolicyInstallStepSentences(t *testing.T) {
	needNotRoot(t)
	// the folder takes no new file
	path, _ := policySeams(t, 0)
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.Chmod(filepath.Dir(path), 0o500))
	_, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	must(t, os.Chmod(filepath.Dir(path), 0o755))
	if err == nil || !strings.HasPrefix(err.Error(), "write temp: ") {
		t.Errorf("temp file: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("a policy file was installed after the refusal")
	}

	// the ownership change fails
	path, _ = policySeams(t, 0)
	installChown = func(*os.File, int, int) error { return errors.New("not permitted") }
	_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err == nil || err.Error() != "chown temp: not permitted" {
		t.Errorf("chown: %v", err)
	}

	// the mode change fails: the file is closed under the writer in the ownership step
	path, _ = policySeams(t, 0)
	installChown = func(f *os.File, _, _ int) error { return f.Close() }
	_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err == nil || !strings.HasPrefix(err.Error(), "chmod temp: ") {
		t.Errorf("chmod: %v", err)
	}

	// the temporary file goes away before it is linked into place
	path, _ = policySeams(t, 0)
	policyBeforePlace = func() {
		tmps, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".com.google.Chrome.plist.tmp-*"))
		for _, p := range tmps {
			os.Remove(p)
		}
	}
	t.Cleanup(func() { policyBeforePlace = func() {} })
	_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	policyBeforePlace = func() {}
	if err == nil || !strings.HasPrefix(err.Error(), "put into place (exclusive): ") || !strings.HasSuffix(err.Error(), "; nothing was installed") {
		t.Errorf("exclusive: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("a policy file was installed after the refusal")
	}

	// the installed file is replaced by a folder with content after the checks
	path, _ = policySeams(t, 0)
	put(t, path, []byte(ownedByHats))
	policyBeforePlace = func() {
		os.Remove(path)
		os.MkdirAll(filepath.Join(path, "x"), 0o755)
	}
	_, err = ReplaceOwned(Config{}, []byte(bodyPlist), "integration", io.Discard)
	policyBeforePlace = func() {}
	if err == nil || !strings.HasPrefix(err.Error(), "rename into place: ") {
		t.Errorf("rename: %v", err)
	}

	// the written file cannot be examined after it is in place
	path, _ = policySeams(t, 0)
	var written *os.File
	installChown = func(f *os.File, _, _ int) error { written = f; return nil }
	policyAfterRename = func() { written.Close() }
	t.Cleanup(func() { policyAfterRename = func() {} })
	_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	policyAfterRename = func() {}
	if err == nil || !strings.HasPrefix(err.Error(), "installed "+path+" but could not confirm it: ") {
		t.Errorf("confirm: %v", err)
	}

	// the flag on the installed file cannot be cleared
	path, _ = policySeams(t, 0)
	put(t, path, []byte(ownedByHats))
	flagSetErr = errors.New("flag refused")
	_, err = ReplaceOwned(Config{}, []byte(bodyPlist), "integration", io.Discard)
	flagSetErr = nil
	if err == nil || err.Error() != "clear immutable flag: flag refused" {
		t.Errorf("clear flag: %v", err)
	}

	// control: with nothing failing the install succeeds
	path, _ = policySeams(t, 0)
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Errorf("control: %v", err)
	}
}

// The template step of the emitter reports a template that does not parse and a template
// that cannot run on its data, each with its own sentence. The program's own template is
// replaced here by wrong ones, because the real one parses and runs.
func TestRenderPlistSentences(t *testing.T) {
	if _, err := renderPlist("<plist>{{.Open</plist>", struct{ Open string }{"x"}); err == nil || !strings.HasPrefix(err.Error(), "browser policy: parse plist template: ") {
		t.Errorf("parse: %v", err)
	}
	// a field the data does not have
	if _, err := renderPlist("<plist>{{.NoSuchField}}</plist>", struct{ Open string }{"x"}); err == nil || !strings.HasPrefix(err.Error(), "browser policy: execute plist template: ") {
		t.Errorf("execute: %v", err)
	}
	// control: a right template on right data renders
	out, err := renderPlist("<plist>{{.Open}}</plist>", struct{ Open string }{"x"})
	if err != nil || string(out) != "<plist>x</plist>" {
		t.Errorf("control: %q %v", out, err)
	}
}

// With no policy file the remover without a root answers with its own sentence. The
// internal marker value (errNoPolicy, text "no policy file installed") is caught by
// errors.Is and never reaches the user: neither the message nor an error holds its text.
func TestRemoveWithNoPolicyFileNeverShowsTheInternalMarker(t *testing.T) {
	path, _ := policySeams(t, 0)
	// the marker value is what the check returns for an absent file
	if _, _, _, err := checkPolicy("hats:zzz", true, false); !errors.Is(err, errNoPolicy) || err.Error() != "no policy file installed" {
		t.Fatalf("the check of an absent file: %v", err)
	}
	msg, err := Remove("hats:zzz")
	if err != nil {
		t.Fatalf("an absent file is not an error: %v", err)
	}
	if want := "no policy file at " + path + "; nothing to remove"; msg != want {
		t.Errorf("message %q, want %q", msg, want)
	}
	if strings.Contains(msg, "no policy file installed") {
		t.Errorf("the internal marker text reached the user: %q", msg)
	}
	// control: with a file present the same remover does not answer "nothing to remove"
	put(t, path, []byte(installedStates["marked by hats"]))
	// (that file is marked by an owner other than hats:zzz, so it is refused, not reported absent)
	if msg, err := Remove("hats:zzz"); err == nil || strings.Contains(msg, "nothing to remove") {
		t.Errorf("control: %q %v", msg, err)
	}
}
