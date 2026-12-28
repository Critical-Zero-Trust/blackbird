package hats

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// ---------------------------------------------------------------- setup

// A configuration that is there is never written by setup, starter or not, applied or not.
func TestSetupNeverWritesOverAnExistingFile(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	if rc, _, er := e.run("init", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("init %s", er)
	}
	_ = os.MkdirAll(filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats"), 0o700)
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("apply %s", er)
	}
	before := mustRead(t, e.cfgPath)
	rc, out, _ := e.run("setup", "--start-page", "hats", "--config", e.cfgPath)
	if mustRead(t, e.cfgPath) != before {
		t.Fatal("setup rewrote an unedited starter that was applied")
	}
	if !strings.Contains(out, "changes nothing") || !strings.Contains(out, "blackbird hats start-page hats") || strings.Contains(out, "earlier setup") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
	// An interactive run that would answer yes does not ask and does not write.
	e.a.isTerminal = func() bool { return true }
	e.a.stdin = strings.NewReader("y\n")
	_, out, _ = e.run("setup", "--config", e.cfgPath)
	if strings.Contains(out, "[y/N]") || mustRead(t, e.cfgPath) != before {
		t.Errorf("setup asked or wrote on a second run:\n%s", out)
	}
	// After uninstall setup does not make the folders and the record again.
	if rc, _, er := e.run("uninstall", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("uninstall %s", er)
	}
	rc, out, _ = e.run("setup", "--yes", "--config", e.cfgPath)
	if exists(hatsconfig.InstallRecordPath(e.cfgPath)) || exists(filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles", "hat-everyday")) {
		t.Error("setup recreated what uninstall removed")
	}
	if rc != 1 || !strings.Contains(out, "blackbird hats apply") || mustRead(t, e.cfgPath) != before {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// The interrupted-setup case now is: the file is there, apply never ran. Setup prints the command.
func TestSetupExistingStarterWithoutRecordNamesApply(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	id, _ := browser.NewInstallationID()
	_ = os.MkdirAll(filepath.Dir(e.cfgPath), 0o700)
	_ = os.WriteFile(e.cfgPath, []byte(hatsconfig.Starter(id)), 0o600)
	rc, out, _ := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out, "blackbird hats apply") || mustRead(t, e.cfgPath) != hatsconfig.Starter(id) || exists(hatsconfig.InstallRecordPath(e.cfgPath)) {
		t.Errorf("rc=%d\n%s", rc, out)
	}
	// A damaged record is named as such.
	_ = os.WriteFile(hatsconfig.InstallRecordPath(e.cfgPath), []byte("{not json"), 0o600)
	_, out, _ = e.run("setup", "--config", e.cfgPath)
	if !strings.Contains(out, "damaged") {
		t.Errorf("a damaged record was not named:\n%s", out)
	}
}

// The file is created complete, start page included, in one step.
func TestSetupCreatesTheCompleteFileInOneStep(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.run("setup", "--start-page", "hats", "--config", e.cfgPath)
	f, err := hatsconfig.Load(e.cfgPath)
	if err != nil || f.StartPage != "hats" || f.DefaultHat != "everyday" {
		t.Fatalf("%v %+v", err, f)
	}
	if left, _ := filepath.Glob(e.cfgPath + ".new-*"); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	// writeNewAtomic never overwrites.
	if err := writeNewAtomic(e.cfgPath, "other"); !errors.Is(err, os.ErrExist) {
		t.Errorf("overwrite: %v", err)
	}
	if mustRead(t, e.cfgPath) == "other" {
		t.Error("overwritten")
	}
}

// With the configuration lost and the record kept, setup writes nothing and says what is there.
func TestSetupLostConfigurationWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.run("setup", "--config", e.cfgPath)
	id := installationIDIn(t, mustRead(t, e.cfgPath))
	if err := os.Remove(e.cfgPath); err != nil {
		t.Fatal(err)
	}
	rc, out, er := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || exists(e.cfgPath) || !strings.Contains(er, id) || !strings.Contains(er, "put your old configuration back") || strings.Contains(out+er, "run setup again to continue") {
		t.Errorf("rc=%d\n%s\n%s", rc, out, er)
	}
}

// A profiles folder that is not ours is found before anything is written.
func TestSetupForeignProfilesFolderWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	root := filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "someone-elses"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || exists(e.cfgPath) || !strings.Contains(er, "Nothing was written") || !strings.Contains(er, "mv ") {
		t.Errorf("rc=%d\n%s", rc, er)
	}
	// The step it names works.
	if err := os.Rename(root, root+".old"); err != nil {
		t.Fatal(err)
	}
	if rc, out, er := e.run("setup", "--config", e.cfgPath); rc != 0 {
		t.Errorf("after the move: rc=%d\n%s\n%s", rc, out, er)
	}
}

func TestSetupDanglingLink(t *testing.T) {
	e := newEnv(t)
	_ = os.MkdirAll(filepath.Dir(e.cfgPath), 0o700)
	if err := os.Symlink(filepath.Join(e.home, "nowhere"), e.cfgPath); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "link to nothing") || exists(filepath.Join(e.home, "nowhere")) {
		t.Errorf("rc=%d %q", rc, er)
	}
}

// ---------------------------------------------------------------- notices and failures

// apply fails after add (the record belongs to another installation) while a leftover
// file is there: both notices arrive whole, the failure first, on the page; the terminal fails.
func TestAddApplyFailureAndLeftoverReachTheUser(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatal(er)
	}
	rec := hatsconfig.InstallRecordPath(e.cfgPath)
	_ = os.WriteFile(rec, []byte(strings.ReplaceAll(mustRead(t, rec), testInstallationID, strings.Repeat("a", 32))), 0o600)
	_ = os.WriteFile(e.cfgPath+".tmp-mine", []byte("x"), 0o600)

	b := newPageBackend(e.a, e.cfgPath)
	st, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	st, err = b.Add(st.Revision, hatshomeNewHat("work", "durable"))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Notices) != 2 || !strings.HasPrefix(st.Notices[0], "The hat was added, but its folder could not be made") || !strings.Contains(st.Notices[0], "Run `blackbird hats apply --config ") || !strings.Contains(st.Notices[0], "` in a terminal. Reason: ") || !strings.HasPrefix(st.Notices[1], "Files beside the configuration may be") {
		t.Fatalf("notices %q", st.Notices)
	}
	for _, n := range st.Notices {
		if len([]rune(strings.ReplaceAll(n, e.cfgPath, "CFG"))) > 300 || strings.Contains(n, "terminal for details") {
			t.Errorf("notice too long or points at a terminal the page has not: %q", n)
		}
	}
	if !strings.HasSuffix(st.Notices[1], "config.yaml.tmp-mine.") {
		t.Errorf("the leftover's name was cut: %q", st.Notices[1])
	}

	rc, _, er := e.run("add", "play", "--class", "durable", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "folder could not be prepared") || !strings.Contains(er, "blackbird hats apply") {
		t.Errorf("terminal: rc=%d %q", rc, er)
	}
}

func TestAddWithDamagedRecordSaysSo(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
	_ = os.WriteFile(hatsconfig.InstallRecordPath(e.cfgPath), []byte("{not json"), 0o600)
	rc, _, er := e.run("add", "play", "--class", "durable", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "damaged") {
		t.Errorf("rc=%d %q", rc, er)
	}
}

// An edit that fails on file permissions reaches the page as a plain reason, not "check the terminal".
func TestPageUnwritableConfigurationGivesAReason(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	b := newPageBackend(e.a, e.cfgPath)
	st, _ := b.List()
	if err := os.Chmod(filepath.Dir(e.cfgPath), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(e.cfgPath), 0o700)
	if f, err := os.CreateTemp(filepath.Dir(e.cfgPath), "probe"); err == nil {
		f.Close()
		os.Remove(f.Name())
		t.Skip("the folder is writable despite mode 500")
	}
	_, err := b.SetDefault(st.Revision, "tmp")
	if err == nil || !isKind(err, "refused") || strings.Contains(err.Error(), "terminal") || !strings.Contains(err.Error(), "could not be changed") {
		t.Errorf("err %v", err)
	}
}

// ---------------------------------------------------------------- properties of the page process

// The browser that the page's process starts inherits no descriptor but the null ones.
func TestPageBrowserInheritsNoListener(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	if rc, _, er := e.run("home", "--config", e.cfgPath); rc != 0 {
		t.Fatal(er)
	}
	c, ticket, _ := newPageClient(t, pe.openers[0])
	_, sess := c.do("POST", "/api/session", map[string]string{"ticket": ticket})
	c.key, _ = sess["key"].(string)
	if code, st := c.do("POST", "/api/launch", map[string]string{"hat": "keep"}); code != 200 {
		t.Fatalf("launch %d %v", code, st)
	}
	e.settle()
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(e.fake), "fds-*.txt"))
	// The first browser start belongs to the parent, which does not hold the listeners
	// either (it closed them); the second is the page process's.
	args, _ := filepath.Glob(filepath.Join(filepath.Dir(e.fake), "args-*.txt"))
	if len(args) != 2 {
		t.Fatalf("expected two browser starts, got %d", len(args))
	}
	if len(files) != 0 {
		for _, f := range files {
			t.Errorf("a browser start inherited descriptors: %s\n%s", f, mustRead(t, f))
		}
	}
	// The page's process is in a session of its own.
	if pg, err := syscall.Getpgid(pe.pids[0]); err != nil || pg != pe.pids[0] {
		t.Errorf("the page process is not a session leader: pgid=%d err=%v", pg, err)
	}
}

// The page's Launch does not hand the request's context to the browser: the context ends
// with the request, and the browser must outlive it.
func TestBackendLaunchIgnoresTheRequestContext(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	var got context.Context
	e.a.launchFn = func(ctx context.Context, _ browser.Config, _ browser.Deps, _, _ string) error {
		got = ctx
		return nil
	}
	b := newPageBackend(e.a, e.cfgPath)
	req, cancel := context.WithCancel(context.Background())
	if _, err := b.Launch(req, "keep"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if got == nil || got.Err() != nil {
		t.Errorf("the browser's context ended with the request: %v", got)
	}
}

// An invalid configuration (valid YAML, fails Validate) is used by neither List nor Launch.
func TestBackendRefusesAnInvalidConfiguration(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	bad := strings.Replace(mustRead(t, e.cfgPath), "default_hat: keep", "default_hat: nosuch", 1)
	if err := os.WriteFile(e.cfgPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	e.a.launchFn = func(context.Context, browser.Config, browser.Deps, string, string) error { called = true; return nil }
	b := newPageBackend(e.a, e.cfgPath)
	if _, err := b.List(); err == nil || !isKind(err, "refused") {
		t.Errorf("List: %v", err)
	}
	if _, err := b.Launch(context.Background(), "keep"); err == nil || called {
		t.Errorf("Launch used an invalid configuration: %v called=%v", err, called)
	}
}

// The real start command is this program, the words hats serve-page and the configuration.
func TestDefaultPageCommand(t *testing.T) {
	c, err := defaultPageCommand("/some/c.yaml")
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if c.Path != exe || strings.Join(c.Args[1:], " ") != "hats serve-page --config /some/c.yaml" {
		t.Errorf("%q %q", c.Path, c.Args)
	}
	if strings.Join(c.Args[1:], " ") != "hats "+pageWord+" --config /some/c.yaml" {
		t.Error("the word differs from pageWord")
	}
}

// serve-page refuses root and a terminal.
func TestServePageRefusals(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.a.euid = func() int { return 0 }
	if rc, _, er := e.run(pageWord, "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "root") {
		t.Errorf("root: rc=%d %q", rc, er)
	}
	e.a.euid = func() int { return 501 }
	e.a.isTerminal = func() bool { return true }
	if rc, _, er := e.run(pageWord, "--config", e.cfgPath); rc != 2 || !strings.Contains(er, "not for people") {
		t.Errorf("terminal: rc=%d %q", rc, er)
	}
	e.a.isTerminal = func() bool { return false }
	e.a.stdin = strings.NewReader("")
	if rc, _, er := e.run(pageWord, "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "no startup data") {
		t.Errorf("no data: rc=%d %q", rc, er)
	}
}

// ---------------------------------------------------------------- smaller cases

// The browser failing with start_page hats is reported once and the browser is started once.
func TestLaunchBrowserFailureIsReportedOnce(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("start_page: hats\n")
	n := 0
	e.a.launchFn = func(context.Context, browser.Config, browser.Deps, string, string) error {
		n++
		return errors.New("exec format error")
	}
	rc, _, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 1 || n != 1 || strings.Count(er, "exec format error") != 1 || strings.Contains(er, "hats page could not be started") {
		t.Errorf("rc=%d n=%d\n%s", rc, n, er)
	}
	if len(pe.pids) == 1 {
		waitGone(t, pe.pids[0])
	}
}

// ps failing is "not known", never "none running".
func TestPageStateNotKnownWhenPsFails(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.a.psFn = func() ([]string, error) { return nil, errors.New("no ps") }
	_, out, _ := e.run("status", "--config", e.cfgPath)
	if !strings.Contains(out, "not known") || strings.Contains(out, "none running") {
		t.Errorf("status:\n%s", out)
	}
	_, out, _ = e.run("doctor", "--config", e.cfgPath)
	if !strings.Contains(out, "not known: the process list") {
		t.Errorf("doctor:\n%s", out)
	}
	_, out, _ = e.run("uninstall", "--config", e.cfgPath)
	if !strings.Contains(out, "cannot tell whether a hats page is running") {
		t.Errorf("uninstall:\n%s", out)
	}
}

var _ = bytes.NewBuffer
var _ = exec.Command
