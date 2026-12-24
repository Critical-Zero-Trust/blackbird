package hats

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// A program path with a space, shown on the page, is a command a shell finds: the page
// shows the home folder as "~", so a path under it is written "$HOME/..." in double quotes.
func TestPageProgramPathWithASpaceWorksWhenPasted(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.home, "My Tools")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "blackbird")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho found\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.a.progFn = func() string { return shellQuote(prog) }
	got := e.a.progForPage()
	if got != `"$HOME/My Tools/blackbird"` {
		t.Fatalf("page program = %s", got)
	}
	out, err := exec.Command("/bin/sh", "-c", got).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "found") {
		t.Fatalf("pasted command did not run: %v %s", err, out)
	}
	// A program outside the home folder, or a short name, is left as it is.
	e.a.progFn = func() string { return "blackbird" }
	if g := e.a.progForPage(); g != "blackbird" {
		t.Errorf("short name changed to %s", g)
	}
	e.a.progFn = func() string { return shellQuote("/opt/my tools/blackbird") }
	if g := e.a.progForPage(); g != "'/opt/my tools/blackbird'" {
		t.Errorf("outside path changed to %s", g)
	}
}

// A changed profiles_root (same installation id) is named as a changed folder, apply is
// not offered while the record disagrees, and the mv never replaces an older .old record.
func TestSetupNamesAChangedProfilesRoot(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	e.mustRun(t, "apply", "--config", e.cfgPath)
	b, _ := os.ReadFile(e.cfgPath)
	if err := os.WriteFile(e.cfgPath, []byte(strings.Replace(string(b), e.root, e.root+"2", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	rp := hatsconfig.InstallRecordPath(e.cfgPath)
	if err := os.WriteFile(rp+".old", []byte("an older record"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out, _ := e.run("setup", "--config", e.cfgPath)
	if rc == 0 {
		t.Errorf("rc = 0, want a failure\n%s", out)
	}
	missing := out[strings.Index(out, "what is missing"):]
	if strings.Contains(missing, "another installation") {
		t.Errorf("a changed root is called another installation:\n%s", missing)
	}
	if !strings.Contains(missing, "profiles_root") || !strings.Contains(missing, e.root+"2") || !strings.Contains(missing, "lists "+e.root) {
		t.Errorf("the changed folder is not named:\n%s", missing)
	}
	if strings.Contains(missing, "creates the folders or markers") {
		t.Errorf("apply is offered first while the record disagrees:\n%s", missing)
	}
	if strings.Contains(missing, shellQuote(rp+".old")+")") {
		t.Errorf("mv would replace the older record:\n%s", missing)
	}
	if !strings.Contains(missing, shellQuote(rp+".old.2")) {
		t.Errorf("mv target is not a free name:\n%s", missing)
	}
}

func TestFreeAsideNeverNamesAnExistingFile(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "rec")
	if g := freeAside(p, ".old"); g != p+".old" {
		t.Errorf("free name = %s", g)
	}
	_ = os.WriteFile(p+".old", nil, 0o600)
	_ = os.WriteFile(p+".old.2", nil, 0o600)
	if g := freeAside(p, ".old"); g != p+".old.3" {
		t.Errorf("next free name = %s", g)
	}
}

// A lost second configuration beside a live main installation: the message that follows
// the first moves still does not ask for the main installation's folder to be moved
// without the alternative of another profiles_root.
func TestSetupLostSecondConfigurationOffersAnotherRoot(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	def := filepath.Join(e.home, "default-config.yaml")
	e.mustRun(t, "setup", "--yes", "--config", def)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	e.mustRun(t, "apply", "--config", e.cfgPath)
	if err := os.Remove(e.cfgPath); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("setup", "--config", e.cfgPath)
	if rc == 0 || !strings.Contains(er, e.root) {
		t.Fatalf("first message rc=%d: %s", rc, er)
	}
	rp := hatsconfig.InstallRecordPath(e.cfgPath)
	if err := os.Rename(rp, rp+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.root, e.root+".old"); err != nil {
		t.Fatal(err)
	}
	rc, _, er = e.run("setup", "--config", e.cfgPath)
	if rc == 0 {
		t.Fatalf("second message rc=0: %s", er)
	}
	if !strings.Contains(er, "hats init") || !strings.Contains(er, "profiles_root") || !strings.Contains(er, "another folder") {
		t.Errorf("the alternative (init, another profiles_root) is missing:\n%s", er)
	}
	if !strings.Contains(er, "belongs to an installation you still use") {
		t.Errorf("the message does not say the folder may be another installation's:\n%s", er)
	}
}

// A configuration made by init, whose default profiles folder belongs to another installation:
// setup does not offer apply as the fix (apply refuses that folder too); it names the way out.
func TestSetupDoesNotOfferApplyForAnotherInstallationsFolder(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	def := filepath.Join(e.home, "default-config.yaml")
	e.mustRun(t, "setup", "--yes", "--config", def)
	second := filepath.Join(e.home, "second", "config.yaml")
	e.mustRun(t, "init", "--config", second)
	rc, out, _ := e.run("setup", "--config", second)
	if rc == 0 {
		t.Fatalf("rc = 0\n%s", out)
	}
	missing := out[strings.Index(out, "what is missing"):]
	if strings.Contains(missing, "creates the folders or markers") {
		t.Errorf("apply is offered although it refuses:\n%s", missing)
	}
	if !strings.Contains(missing, "profiles_root") || !strings.Contains(missing, "is not this installation's") {
		t.Errorf("the way out is not named:\n%s", missing)
	}
	// And apply does refuse, as the advice says.
	if rc, _, _ := e.run("apply", "--config", second); rc == 0 {
		t.Error("apply accepted the other installation's folder")
	}
}
