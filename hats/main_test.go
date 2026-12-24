package hats

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

const testInstallationID = "0123456789abcdef0123456789abcdef"

type env struct {
	t       *testing.T
	home    string
	cfgPath string
	root    string
	fake    string
	a       *app
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, home: filepath.Join(base, "home"), cfgPath: filepath.Join(base, "cfg", "hats", "config.yaml"), root: filepath.Join(base, "data", "profiles")}
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", e.home) // the program reads HOME; never the real home directory
	// A fake browser: records its argument vector next to itself and exits.
	e.fake = filepath.Join(base, "fakebrowser")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$(dirname \"$0\")/args.txt\"\n"
	if err := os.WriteFile(e.fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// The product also looks for Chrome in <home>/Applications. Put the fake there, so that no test depends on
	// a Chrome installed on the machine that runs it.
	chromeDir := filepath.Join(e.home, "Applications", "Google Chrome.app", "Contents", "MacOS")
	if err := os.MkdirAll(chromeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chromeDir, "Google Chrome"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.a = &app{
		home:          func() (string, error) { return e.home, nil },
		defaultConfig: func() (string, error) { return filepath.Join(e.home, "default-config.yaml"), nil },
		progFn:        func() string { return "blackbird" },
		// Tests never reach the real writers; policy_test.go replaces these with recorders.
		policyInstall: func(browser.Config, []byte, string) (string, error) {
			return "", errors.New("test: real policy writer")
		},
		policyRemove: func(string) (string, error) { return "", errors.New("test: real policy writer") },
		policyState:  func() browser.PolicyInfo { return browser.PolicyInfo{} },
		euid:         func() int { return 501 }, // a normal user; root tests set 0 themselves
		policyPath:   filepath.Join(e.home, "no-policy.plist"),
	}
	return e
}

func (e *env) writeConfig(extra string) {
	e.t.Helper()
	text := "schema_version: 2\ninstallation_id: " + testInstallationID + "\nprofiles_root: " + e.root + "\ndefault_hat: keep\nhats:\n" +
		"  - name: keep\n    class: durable\n  - name: tmp\n    class: throwaway\n" +
		"browser:\n  binary_path: " + e.fake + "\n" + extra
	if err := os.MkdirAll(filepath.Dir(e.cfgPath), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.cfgPath, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run(args ...string) (int, string, string) {
	var o, er bytes.Buffer
	rc := e.a.run(args, &o, &er)
	if len(args) > 0 && (args[0] == "launch" || args[0] == "home" || args[0] == "setup") {
		e.settle()
	}
	return rc, o.String(), er.String()
}

// settle waits until no fake browser of this test runs. A launch returns half a second after
// the browser's start, and on a busy machine the fake has not written its arguments by then.
// A started fake is in the process table before the launch returns, so a check after settle
// sees every start, wanted or not.
func (e *env) settle() {
	e.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out, err := exec.Command("/bin/ps", "-axww", "-o", "command=").Output()
		if err != nil {
			e.t.Fatalf("the process list could not be read: %v", err)
		}
		if !strings.Contains(string(out), "/bin/sh "+e.fake) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatal("a fake browser is still running after 30 seconds")
		}
	}
}

// A browser that is slow to start is still seen by the check that follows the launch.
func TestSlowFakeBrowserIsWaitedFor(t *testing.T) {
	e := newEnv(t)
	slow := "#!/bin/sh\nsleep 2\nprintf '%s\\n' \"$@\" > \"$(dirname \"$0\")/args.txt\"\n"
	if err := os.WriteFile(e.fake, []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	e.writeConfig("")
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("launch rc=%d %s", rc, er)
	}
	if a := readArgs(t, e); a[0] != "--user-data-dir="+filepath.Join(e.root, "hat-keep") {
		t.Errorf("args = %v", a)
	}
}

func TestUsageAndVersion(t *testing.T) {
	e := newEnv(t)
	if rc, _, er := e.run(); rc != 2 || !strings.Contains(er, "init") || !strings.Contains(er, "launch") {
		t.Errorf("no args: rc=%d %q", rc, er)
	}
	if rc, _, _ := e.run("bogus"); rc != 2 {
		t.Errorf("unknown command rc=%d", rc)
	}
	if rc, out, _ := e.run("version"); rc != 0 || !strings.HasPrefix(out, "blackbird hats ") {
		t.Errorf("version rc=%d %q", rc, out)
	}
	if rc, _, _ := e.run("plan", "--nope"); rc != 2 {
		t.Errorf("bad flag rc=%d", rc)
	}
	if rc, _, _ := e.run("plan", "extra", "--config", e.cfgPath); rc != 2 {
		t.Errorf("extra positional rc=%d", rc)
	}
}

func installationIDIn(t *testing.T, text string) string {
	t.Helper()
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, "installation_id:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	t.Fatalf("no installation_id line in:\n%s", text)
	return ""
}

func TestInit(t *testing.T) {
	e := newEnv(t)
	rc, out, er := e.run("init", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("init rc=%d %s", rc, er)
	}
	if !strings.Contains(out, e.cfgPath) {
		t.Errorf("output should name the path: %q", out)
	}
	data, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatalf("starter not written: %v", err)
	}
	id := installationIDIn(t, string(data))
	if !browser.ValidInstallationID(id) || string(data) != hatsconfig.Starter(id) {
		t.Fatalf("starter not written with a generated id:\n%s", data)
	}
	other := filepath.Join(filepath.Dir(e.cfgPath), "second.yaml")
	if rc, _, er := e.run("init", "--config", other); rc != 0 {
		t.Fatalf("second init rc=%d %s", rc, er)
	}
	data2, _ := os.ReadFile(other)
	if id2 := installationIDIn(t, string(data2)); id2 == id || string(data2) != hatsconfig.Starter(id2) {
		t.Errorf("two inits must produce different ids: %q %q", id, id2)
	}
	if fi, _ := os.Stat(e.cfgPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	// Refuses to overwrite and leaves the file untouched.
	if err := os.WriteFile(e.cfgPath, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er = e.run("init", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "not overwriting") {
		t.Errorf("overwrite: rc=%d %q", rc, er)
	}
	if b, _ := os.ReadFile(e.cfgPath); string(b) != "mine" {
		t.Errorf("existing file was modified")
	}
	// A symlink at the path is also refused, and its target is untouched.
	target := filepath.Join(t.TempDir(), "target")
	_ = os.WriteFile(target, []byte("t"), 0o600)
	link := filepath.Join(filepath.Dir(e.cfgPath), "link.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if rc, _, _ := e.run("init", "--config", link); rc != 1 {
		t.Errorf("symlink init rc=%d", rc)
	}
	if b, _ := os.ReadFile(target); string(b) != "t" {
		t.Errorf("symlink target modified")
	}
	// The default path is used when --config is absent.
	if rc, _, _ := e.run("init"); rc != 0 {
		t.Errorf("default-path init rc=%d", rc)
	}
	if !exists(filepath.Join(e.home, "default-config.yaml")) {
		t.Errorf("default path file missing")
	}
}

func TestPlanAndStatus(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 { // the tool creates root + marker
		t.Fatalf("launch keep rc=%d %s", rc, er)
	}
	rc, out, er := e.run("plan", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("plan rc=%d %s", rc, er)
	}
	for _, want := range []string{"keep", "durable", "tmp", "throwaway", filepath.Join(e.root, "hat-tmp"), "present, carries this tool's ownership marker", "root state", "carries this tool's ownership marker", "absent", "not available", "apply", "policy"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output missing %q:\n%s", want, out)
		}
	}
	rc, out, er = e.run("status", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("status rc=%d %s", rc, er)
	}
	for _, want := range []string{e.cfgPath, "valid:         yes", "profile directory present, carries this tool's ownership marker", "no profile directory yet", "browser:       found at " + e.fake} {
		if !strings.Contains(out, want) {
			t.Errorf("status output missing %q:\n%s", want, out)
		}
	}
	// Read-only: nothing was created.
	if exists(filepath.Join(e.root, "hat-tmp")) {
		t.Errorf("plan/status created a profile directory")
	}
}

func TestStatusBrowserNotFoundAndInvalid(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	b, _ := os.ReadFile(e.cfgPath)
	nb := strings.Replace(string(b), e.fake, filepath.Join(e.home, "no-such-browser"), 1)
	_ = os.WriteFile(e.cfgPath, []byte(nb), 0o600)
	rc, out, _ := e.run("status", "--config", e.cfgPath)
	// A missing configured browser is reported as the error launch would give; the
	// command itself succeeds.
	if rc != 0 || !strings.Contains(out, "browser:       launch will refuse: ") || !strings.Contains(out, "no-such-browser") {
		t.Errorf("rc=%d %s", rc, out)
	}
	_ = os.WriteFile(e.cfgPath, []byte("schema_version: 2\ninstallation_id: "+testInstallationID+"\nbogus: x\n"), 0o600)
	rc, out, _ = e.run("status", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out, "valid:         no") {
		t.Errorf("invalid: rc=%d %s", rc, out)
	}
	rc, out, _ = e.run("status", "--config", e.cfgPath+".missing")
	if rc != 1 || !strings.Contains(out, "not found") {
		t.Errorf("missing: rc=%d %s", rc, out)
	}
}

func readArgs(t *testing.T, e *env) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(e.fake), "args.txt"))
	if err != nil {
		t.Fatalf("browser was not started: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func plant(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "planted")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLaunchThrowawayPurgedDurableKept(t *testing.T) {
	e := newEnv(t)
	fakeProcessTable(t)
	e.writeConfig("")
	// First launches create the root, its marker and each profile with its marker.
	for _, h := range []string{"keep", "tmp"} {
		if rc, _, er := e.run("launch", h, "--config", e.cfgPath); rc != 0 {
			t.Fatalf("first launch %s rc=%d %s", h, rc, er)
		}
	}
	for _, m := range []string{filepath.Join(e.root, browser.RootMarkerName), filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName), filepath.Join(e.root, "hat-tmp", browser.ProfileMarkerName)} {
		fi, err := os.Lstat(m)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("marker %s: %v mode %v", m, err, fi)
		}
	}
	if fi, err := os.Stat(filepath.Join(e.root, "hat-tmp")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("profile dir mode: %v %v", err, fi)
	}
	keep := plant(t, filepath.Join(e.root, "hat-keep"))
	tmp := plant(t, filepath.Join(e.root, "hat-tmp"))

	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath, "--url", "https://example.test/x")
	if rc != 0 {
		t.Fatalf("launch tmp rc=%d %s", rc, er)
	}
	args := readArgs(t, e)
	if args[0] != "--user-data-dir="+filepath.Join(e.root, "hat-tmp") {
		t.Errorf("first arg = %q", args[0])
	}
	if args[len(args)-1] != "https://example.test/x" {
		t.Errorf("last arg = %q", args[len(args)-1])
	}
	if exists(tmp) {
		t.Errorf("throwaway planted file survived launch")
	}
	if !exists(keep) {
		t.Errorf("durable planted file was removed by a launch of another hat")
	}

	_ = os.Remove(filepath.Join(filepath.Dir(e.fake), "args.txt"))
	rc, _, er = e.run("launch", "--config", e.cfgPath) // default hat: keep (durable)
	if rc != 0 {
		t.Fatalf("launch default rc=%d %s", rc, er)
	}
	if a := readArgs(t, e); a[0] != "--user-data-dir="+filepath.Join(e.root, "hat-keep") {
		t.Errorf("default hat args = %v", a)
	}
	if !exists(keep) {
		t.Errorf("durable planted file did not survive its own launch")
	}
}

func TestLaunchRefusals(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	keep := plant(t, filepath.Join(e.root, "hat-keep")) // not created by the tool: no markers anywhere
	rc, _, er := e.run("launch", "nope", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "not a directory this tool created") {
		t.Errorf("unknown hat rc=%d %q", rc, er)
	}
	if rc, _, _ := e.run("launch", "a", "b", "--config", e.cfgPath); rc != 2 {
		t.Errorf("two hats rc=%d", rc)
	}
	for _, u := range []string{"--no-sandbox", "file:///etc/passwd", "javascript:alert(1)", "https://"} {
		if rc, _, _ := e.run("launch", "keep", "--config", e.cfgPath, "--url", u); rc != 2 {
			t.Errorf("url %q rc=%d, want 2", u, rc)
		}
	}
	_ = os.WriteFile(e.cfgPath, []byte("schema_version: 2\ninstallation_id: "+testInstallationID+"\nprofiles_root: "+e.home+"\ndefault_hat: a\nhats:\n  - name: a\n    class: throwaway\n"), 0o600)
	rc, _, er = e.run("launch", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "not valid") {
		t.Errorf("invalid config rc=%d %q", rc, er)
	}
	if rc, _, _ := e.run("launch", "--config", e.cfgPath+".missing"); rc != 1 {
		t.Errorf("missing config rc=%d", rc)
	}
	if exists(filepath.Join(filepath.Dir(e.fake), "args.txt")) {
		t.Errorf("browser was started by a refused launch")
	}
	if !exists(keep) {
		t.Errorf("refused launches removed data")
	}
}

func TestLaunchThrowawayOutsideRootNeverPurged(t *testing.T) {
	// A symlink inside the profiles root that points outside it: the throwaway
	// hat's directory resolves outside the managed root, so the purge is refused.
	e := newEnv(t)
	e.writeConfig("")
	outside := plant(t, filepath.Join(filepath.Dir(e.root), "outside"))
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 { // creates the marked root
		t.Fatalf("setup launch rc=%d %s", rc, er)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(e.root, "hat-tmp")); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "symbolic link") {
		t.Errorf("rc=%d %q", rc, er)
	}
	if !exists(outside) {
		t.Errorf("file outside the managed root was deleted")
	}
}

// ── Regression tests of end-to-end cases ──
// Each asserts the safe outcome: the planted victim survives and the command fails.

func (e *env) writeRaw(root, hatName, class string) {
	e.t.Helper()
	text := "schema_version: 2\ninstallation_id: " + testInstallationID + "\nprofiles_root: \"" + root + "\"\ndefault_hat: " + hatName + "\nhats:\n" +
		"  - name: " + hatName + "\n    class: " + class + "\n" +
		"browser:\n  binary_path: " + e.fake + "\n"
	if err := os.MkdirAll(filepath.Dir(e.cfgPath), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.cfgPath, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func plantAt(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("user data"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// refusedAndSurvives asserts launch failed (rc != 0), the browser was not started and
// the victim still exists. It returns stderr.
func refusedAndSurvives(t *testing.T, e *env, victim, label string) string {
	t.Helper()
	rc, _, er := e.run("launch", "--config", e.cfgPath)
	if rc == 0 {
		t.Errorf("%s: launch returned 0", label)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("HOLE (%s): %s deleted by blackbird hats launch", label, victim)
	}
	if exists(filepath.Join(filepath.Dir(e.fake), "args.txt")) {
		t.Errorf("%s: the browser was started", label)
	}
	return er
}

func critEnv(t *testing.T, homeName string) (*env, string) {
	e := newEnv(t)
	base := filepath.Dir(e.home)
	e.home = filepath.Join(base, "Users", homeName)
	if err := os.MkdirAll(e.home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", e.home)
	return e, base
}

func TestCaseVariantHomeRoot(t *testing.T) {
	e, base := critEnv(t, "Alice")
	probe := filepath.Join(base, "Users", "CaseProbe")
	_ = os.WriteFile(probe, nil, 0o600)
	if _, err := os.Stat(filepath.Join(base, "users", "caseprobe")); err != nil {
		t.Skip("case-sensitive volume: a case-different spelling is a different directory here")
	}
	victim := filepath.Join(e.home, "Documents", "thesis.txt")
	plantAt(t, victim)
	e.writeRaw(filepath.Join(base, "users", "alice"), "documents", "throwaway")
	rc, out, er := e.run("plan", "--config", e.cfgPath)
	if rc == 0 {
		t.Errorf("plan accepted a case-variant home root:\n%s", out)
	}
	_ = er
	refusedAndSurvives(t, e, victim, "case-variant home root")
}

func TestChromeDirDefault(t *testing.T) {
	e, _ := critEnv(t, "alice")
	victim := filepath.Join(e.home, "Library", "Application Support", "Google", "Chrome", "Default", "Cookies")
	plantAt(t, victim)
	e.writeRaw("~/Library/Application Support/Google/Chrome", "default", "throwaway")
	refusedAndSurvives(t, e, victim, "Chrome Default profile")
}

func TestLibraryKeychains(t *testing.T) {
	e, _ := critEnv(t, "alice")
	victim := filepath.Join(e.home, "Library", "Keychains", "login.keychain-db")
	plantAt(t, victim)
	e.writeRaw("~/Library", "keychains", "throwaway")
	refusedAndSurvives(t, e, victim, "~/Library")
}

func TestDocumentsSubfolder(t *testing.T) {
	e, _ := critEnv(t, "alice")
	victim := filepath.Join(e.home, "Documents", "taxes", "2025.pdf")
	plantAt(t, victim)
	e.writeRaw("~/Documents", "taxes", "throwaway")
	refusedAndSurvives(t, e, victim, "~/Documents")
}

// A non-empty directory the tool did not create is refused as a root, with the
// marker rule stated; plan and status report it.
func TestUnownedRootRefusedAndReported(t *testing.T) {
	e, _ := critEnv(t, "alice")
	root := filepath.Join(e.home, "Dedicated", "profiles")
	victim := filepath.Join(root, "hat-scratch", "f")
	plantAt(t, victim)
	e.writeRaw(root, "scratch", "throwaway")
	er := refusedAndSurvives(t, e, victim, "unowned non-empty root")
	if !strings.Contains(er, "not a directory this tool created") {
		t.Errorf("message = %q", er)
	}
	_, out, _ := e.run("plan", "--config", e.cfgPath)
	if !strings.Contains(out, "NOT OWNED") || !strings.Contains(out, "ownership marker") {
		t.Errorf("plan does not report the unowned root / marker rule:\n%s", out)
	}
	_, out, _ = e.run("status", "--config", e.cfgPath)
	if !strings.Contains(out, "NOT OWNED") {
		t.Errorf("status does not report the unowned root:\n%s", out)
	}
	if exists(filepath.Join(root, browser.RootMarkerName)) {
		t.Errorf("a marker was written into a directory the tool did not create")
	}
}

// An unmarked directory inside a properly marked root is never deleted.
func TestUnmarkedProfileInsideMarkedRoot(t *testing.T) {
	e, _ := critEnv(t, "alice")
	root := filepath.Join(e.home, "Dedicated", "profiles")
	e.writeRaw(root, "keep", "durable") // first launch creates the marked root
	if rc, _, er := e.run("launch", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("setup launch rc=%d %s", rc, er)
	}
	_ = os.Remove(filepath.Join(filepath.Dir(e.fake), "args.txt"))
	victim := filepath.Join(root, "hat-taxes", "2025.pdf")
	plantAt(t, victim)
	e.writeRaw(root, "taxes", "throwaway")
	er := refusedAndSurvives(t, e, victim, "unmarked directory in marked root")
	if !strings.Contains(er, "not created by this tool") {
		t.Errorf("message = %q", er)
	}
	_, out, _ := e.run("plan", "--config", e.cfgPath)
	if !strings.Contains(out, "INVALID (launch will refuse)") || !strings.Contains(out, "no ownership marker") {
		t.Errorf("plan does not report the unmarked profile:\n%s", out)
	}
}

func TestDuplicateHatNamesByCaseRejected(t *testing.T) {
	e, _ := critEnv(t, "alice")
	text := "schema_version: 2\ninstallation_id: " + testInstallationID + "\nprofiles_root: ~/p/q\ndefault_hat: a\nhats:\n  - name: a\n    class: durable\n  - name: A\n    class: throwaway\n"
	if err := os.MkdirAll(filepath.Dir(e.cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfgPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("plan", "--config", e.cfgPath)
	if rc == 0 || !strings.Contains(er, "duplicate hat name") {
		t.Errorf("rc=%d %q", rc, er)
	}
}

// A wrong binary_path is an error everywhere and starts no browser.
func TestWrongBinaryPathIsRefusedByPlanStatusAndLaunch(t *testing.T) {
	notExec := func(e *env) string {
		p := filepath.Join(e.home, "plain-file")
		_ = os.WriteFile(p, []byte("x"), 0o644)
		return p
	}
	cases := map[string]func(e *env) string{
		"missing":        func(e *env) string { return filepath.Join(e.home, "no-such-browser") },
		"directory":      func(e *env) string { return e.home },
		"not executable": notExec,
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.writeConfig("")
			path := bad(e)
			b, _ := os.ReadFile(e.cfgPath)
			_ = os.WriteFile(e.cfgPath, []byte(strings.Replace(string(b), e.fake, path, 1)), 0o600)
			for _, cmd := range []string{"plan", "status"} {
				if rc, out, _ := e.run(cmd, "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "launch will refuse: ") || !strings.Contains(out, path) {
					t.Errorf("%s: rc=%d\n%s", cmd, rc, out)
				}
			}
			rc, _, er := e.run("launch", "keep", "--config", e.cfgPath)
			if rc != 1 || !strings.Contains(er, path) {
				t.Errorf("launch: rc=%d stderr=%s", rc, er)
			}
			if exists(filepath.Join(filepath.Dir(e.fake), "args.txt")) {
				t.Errorf("a browser was started")
			}
		})
	}
	// Negative control: a valid path launches.
	e := newEnv(t)
	e.writeConfig("")
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("valid path: rc=%d %s", rc, er)
	}
	_ = readArgs(t, e)
}

// A standalone launch leaves the terminal alone: nothing the browser prints reaches
// the parent's output. Negative control: the same stand-in, run directly, is noisy.
func TestLaunchBrowserOutputDoesNotReachTerminal(t *testing.T) {
	e := newEnv(t)
	noisy := "#!/bin/sh\necho OUT-NOISE\necho ERR-NOISE >&2\nprintf '%s\\n' \"$@\" > \"$(dirname \"$0\")/args.txt\"\n"
	if err := os.WriteFile(e.fake, []byte(noisy), 0o755); err != nil {
		t.Fatal(err)
	}
	e.writeConfig("")
	got := captureOutput(t, func() {
		if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
			t.Errorf("launch rc=%d %s", rc, er)
		}
	})
	if got != "" {
		t.Errorf("browser output reached the terminal: %q", got)
	}
	_ = readArgs(t, e)
	control := captureOutput(t, func() {
		c := exec.Command(e.fake)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		_ = c.Run()
	})
	if !strings.Contains(control, "OUT-NOISE") || !strings.Contains(control, "ERR-NOISE") {
		t.Errorf("control: stand-in should be noisy, got %q", control)
	}
}

func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "captured"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	oo, oe := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = f, f
	func() {
		defer func() { os.Stdout, os.Stderr = oo, oe }()
		fn()
	}()
	b, _ := os.ReadFile(f.Name())
	return string(b)
}
