package hats

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// stateCase builds one earlier state of an installation and names the steps a user takes
// after setup's advice.
type stateCase struct {
	name  string
	build func(t *testing.T, e *env)
	steps func(t *testing.T, e *env)
}

func (e *env) mustRun(t *testing.T, args ...string) {
	t.Helper()
	if rc, out, er := e.run(args...); rc != 0 {
		t.Fatalf("%v: rc=%d\n%s\n%s", args, rc, out, er)
	}
}

func mvAside(t *testing.T, p, suffix string) {
	t.Helper()
	if err := os.Rename(p, p+suffix); err != nil {
		t.Fatal(err)
	}
}

// Property: in every earlier state, setup names a step, the step is taken, and setup then
// ends with exit 0 without naming the same step again.
func TestSetupAdviceConvergesInEveryState(t *testing.T) {
	cases := []stateCase{
		{"launch before any record", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
			e.mustRun(t, "launch", "keep", "--config", e.cfgPath)
		}, func(t *testing.T, e *env) { e.mustRun(t, "apply", "--config", e.cfgPath) }},
		{"apply never ran", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
		}, func(t *testing.T, e *env) { e.mustRun(t, "apply", "--config", e.cfgPath) }},
		{"damaged record", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
			e.mustRun(t, "apply", "--config", e.cfgPath)
			_ = os.WriteFile(hatsconfig.InstallRecordPath(e.cfgPath), []byte("{not json"), 0o600)
		}, func(t *testing.T, e *env) {
			mvAside(t, hatsconfig.InstallRecordPath(e.cfgPath), ".damaged")
			e.mustRun(t, "apply", "--config", e.cfgPath)
		}},
		{"record of another installation", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
			e.mustRun(t, "apply", "--config", e.cfgPath)
			rp := hatsconfig.InstallRecordPath(e.cfgPath)
			b, _ := os.ReadFile(rp)
			_ = os.WriteFile(rp, []byte(strings.ReplaceAll(string(b), testInstallationID, strings.Repeat("b", 32))), 0o600)
		}, func(t *testing.T, e *env) {
			mvAside(t, hatsconfig.InstallRecordPath(e.cfgPath), ".old")
			e.mustRun(t, "apply", "--config", e.cfgPath)
		}},
		{"a hat folder lost after apply", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
			e.mustRun(t, "apply", "--config", e.cfgPath)
			if err := os.RemoveAll(filepath.Join(e.root, "hat-keep")); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, e *env) { e.mustRun(t, "apply", "--config", e.cfgPath) }},
		{"after uninstall", func(t *testing.T, e *env) {
			e.writeConfig("")
			_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
			e.mustRun(t, "apply", "--config", e.cfgPath)
			e.mustRun(t, "uninstall", "--config", e.cfgPath)
		}, func(t *testing.T, e *env) { e.mustRun(t, "apply", "--config", e.cfgPath) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.build(t, e)
			rc1, out1, _ := e.run("setup", "--config", e.cfgPath)
			c.steps(t, e)
			rc2, out2, er2 := e.run("setup", "--config", e.cfgPath)
			if rc2 != 0 || strings.Contains(out2, "what is missing") {
				t.Fatalf("after the step: rc=%d\nfirst (rc=%d):\n%s\nsecond:\n%s\n%s", rc2, rc1, out1, out2, er2)
			}
			// A third run says the same and still ends with 0.
			if rc3, _, _ := e.run("setup", "--config", e.cfgPath); rc3 != 0 {
				t.Errorf("third run rc=%d", rc3)
			}
		})
	}
}

// folders that were there before the record are this installation's but unlisted:
// setup says the hats work, names them, says uninstall leaves them, exits 0, and does not name apply.
func TestSetupUnrecordedFoldersExitZero(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
	e.mustRun(t, "launch", "keep", "--config", e.cfgPath)
	e.mustRun(t, "apply", "--config", e.cfgPath)
	rc, out, _ := e.run("setup", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "the hats work") || !strings.Contains(out, "uninstall will leave them") || !strings.Contains(out, e.root) || strings.Contains(out, "blackbird hats apply") || strings.Contains(out, "what is missing") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// A record of another installation: setup names the record and a move that works, not apply alone.
func TestSetupForeignRecordNamesAWay(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
	e.mustRun(t, "apply", "--config", e.cfgPath)
	rp := hatsconfig.InstallRecordPath(e.cfgPath)
	b, _ := os.ReadFile(rp)
	_ = os.WriteFile(rp, []byte(strings.ReplaceAll(string(b), testInstallationID, strings.Repeat("b", 32))), 0o600)
	rc, out, _ := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out, "belongs to another installation") || !strings.Contains(out, "mv "+shellQuote(rp)) {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// the folder named is the one the record lists; the default folder only when its marker carries the record's id.
func TestSetupLostSecondConfigurationNamesItsOwnFolder(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.mustRun(t, "setup", "--config", filepath.Join(e.home, "main", "config.yaml"))
	defaultRoot := filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles")
	if _, err := os.Stat(defaultRoot); err != nil {
		t.Fatalf("the main installation has no folder: %v", err)
	}
	other := filepath.Join(e.home, "second", "config.yaml")
	otherRoot := filepath.Join(e.home, "second-profiles")
	if err := os.MkdirAll(otherRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"installation_id":"` + strings.Repeat("c", 32) + `","profiles_root":"` + otherRoot + `","folders":[],"markers":[]}`
	if err := os.WriteFile(hatsconfig.InstallRecordPath(other), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("setup", "--config", other)
	if rc != 1 || !strings.Contains(er, otherRoot) || strings.Contains(er, defaultRoot) || strings.Contains(er, "delete") {
		t.Errorf("rc=%d\n%s", rc, er)
	}
	if !strings.Contains(er, "setup again with --config") {
		t.Errorf("setup again without its --config:\n%s", er)
	}
}

// every printed command carries --config when it is not the default.
func TestPrintedCommandsCarryConfig(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
	rc, out, _ := e.run("add", "play", "--class", "durable", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "open it: blackbird hats launch play --config "+shellQuote(e.cfgPath)) {
		t.Errorf("add: rc=%d\n%s", rc, out)
	}
	e2 := newEnv(t)
	e2.freshMac()
	_, out, _ = e2.run("setup", "--config", e2.cfgPath)
	if !strings.Contains(out, "blackbird hats launch --config "+shellQuote(e2.cfgPath)) || !strings.Contains(out, "blackbird hats home --config "+shellQuote(e2.cfgPath)) {
		t.Errorf("setup's last line:\n%s", out)
	}
}

// the full path when the program's folder is not on PATH.
func TestProgramName(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "blackbird")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "blackbird")
	_ = os.WriteFile(other, []byte("y"), 0o755)
	link := filepath.Join(t.TempDir(), "blackbird")
	_ = os.Symlink(exe, link)
	getExe := func() (string, error) { return exe, nil }
	cases := []struct {
		name string
		look func(string) (string, error)
		want string
	}{
		{"on PATH", func(string) (string, error) { return exe, nil }, "blackbird"},
		{"on PATH by a link", func(string) (string, error) { return link, nil }, "blackbird"},
		{"not on PATH", func(string) (string, error) { return "", exec.ErrNotFound }, exe},
		{"another program of that name", func(string) (string, error) { return other, nil }, exe},
	}
	for _, c := range cases {
		if got := programName(getExe, c.look); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := programName(func() (string, error) { return "/o p/blackbird", nil }, func(string) (string, error) { return "", exec.ErrNotFound }); got != "'/o p/blackbird'" {
		t.Errorf("a path with a space: %q", got)
	}
}

// the command on the page keeps a path that works when pasted.
func TestPageCommandPathWorksPasted(t *testing.T) {
	e := newEnv(t)
	for _, rel := range []string{"My files/c.yaml", `we"ird $x` + "`" + `y/c.yaml`, "plain/c.yaml"} {
		p := filepath.Join(e.home, rel)
		arg := e.a.cfgArgForPage(p)
		if strings.Contains(arg, "~") || !strings.Contains(arg, `"$HOME/`) {
			t.Errorf("%q: %q", rel, arg)
		}
		c := exec.Command("/bin/sh", "-c", `set -- `+arg+`; printf %s "$2"`)
		c.Env = append(os.Environ(), "HOME="+e.home)
		out, err := c.Output()
		if err != nil || string(out) != p {
			t.Errorf("%q pasted gives %q (%v)", rel, out, err)
		}
	}
	if got := e.a.cfgArgForPage(filepath.Join(e.home, "default-config.yaml")); got != "" {
		t.Errorf("default: %q", got)
	}
	if got := e.a.cfgArgForPage("/elsewhere/a b/c.yaml"); got != " --config '/elsewhere/a b/c.yaml'" {
		t.Errorf("outside home: %q", got)
	}
}

// And on the page itself: the notice keeps $HOME after the server cleans it.
func TestPageNoticeCommandSurvivesTheServer(t *testing.T) {
	e := newEnv(t)
	e.cfgPath = filepath.Join(e.home, "My files", "hats", "c.yaml")
	e.writeConfig("")
	_ = os.MkdirAll(filepath.Dir(e.root), 0o700)
	e.mustRun(t, "apply", "--config", e.cfgPath)
	rp := hatsconfig.InstallRecordPath(e.cfgPath)
	_ = os.WriteFile(rp, []byte("{not json"), 0o600)
	c := serveRealBackend(t, e)
	_, st := c.do("GET", "/api/state", nil)
	rev, _ := st["revision"].(string)
	code, ans := c.do("POST", "/api/hats", map[string]any{"revision": rev, "name": "play", "class": "durable", "label": "Play", "color": "#112233"})
	ns, _ := ans["notices"].([]any)
	if code != 200 || len(ns) == 0 || !strings.Contains(ns[0].(string), `--config "$HOME/My files/hats/c.yaml"`) || !strings.Contains(ns[0].(string), "hats doctor") {
		t.Errorf("%d %v", code, ans)
	}
}

var _ = context.Background
