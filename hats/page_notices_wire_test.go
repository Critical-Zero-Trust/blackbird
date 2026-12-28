package hats

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"
)

// serveRealBackend runs the real page server in this process over the real backend and
// returns a signed-in client.
func serveRealBackend(t *testing.T, e *env) *pageClient {
	t.Helper()
	lns, err := hatshome.Listen()
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	port, _ := hatshome.Port(lns)
	name, _ := hatshome.NewName()
	ticket, _ := hatshome.NewTicket()
	srv, err := hatshome.New(hatshome.Options{Listeners: lns, Name: name, Ticket: ticket, Hat: "keep", Backend: newPageBackend(e.a, e.cfgPath)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	host := name + ".localhost:" + itoa(port)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp4", "127.0.0.1:"+itoa(port))
	}}
	t.Cleanup(tr.CloseIdleConnections)
	c := &pageClient{t: t, hc: &http.Client{Transport: tr, Timeout: 20 * time.Second}, origin: "http://" + host, host: host}
	code, sess := c.do("POST", "/api/session", map[string]string{"ticket": ticket})
	if code != 200 {
		t.Fatalf("session %d %v", code, sess)
	}
	c.key, _ = sess["key"].(string)
	return c
}

func itoa(n int) string { return strconv.Itoa(n) }

// A kept throwaway hat's message is in the answer to the launch, once, as plain text; opening
// another hat does not lose it and it is not shown again.
func TestPageLaunchAnswerCarriesTheKeptNotice(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	const msg = "The throwaway hat tmp was not emptied: its last window is still open. It opens with the data of the previous session <b>x</b>."
	e.a.launchFn = func(_ context.Context, _ browser.Config, d browser.Deps, hat, _ string) error {
		if hat == "tmp" && d.Notice != nil {
			d.Notice(msg)
		}
		return nil
	}
	c := serveRealBackend(t, e)
	code, ans := c.do("POST", "/api/launch", map[string]string{"hat": "tmp"})
	ns, _ := ans["notices"].([]any)
	if code != 200 || len(ns) != 1 || !strings.Contains(ns[0].(string), "was not emptied") || !strings.Contains(ns[0].(string), "<b>x</b>") {
		t.Fatalf("launch answer %d %v", code, ans)
	}
	// Opening another hat: no notice, and the state has none either.
	code, ans = c.do("POST", "/api/launch", map[string]string{"hat": "keep"})
	if _, has := ans["notices"]; code != 200 || has {
		t.Errorf("second launch %d %v", code, ans)
	}
	_, st := c.do("GET", "/api/state", nil)
	if _, has := st["notices"]; has {
		t.Errorf("state repeats the notice: %v", st)
	}
}

// Two launches at the same moment each get their own notices, and a failed launch has none.
func TestBackendLaunchReturnsItsOwnNotices(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.a.launchFn = func(_ context.Context, _ browser.Config, d browser.Deps, hat, _ string) error {
		time.Sleep(20 * time.Millisecond)
		d.Notice("kept " + hat)
		if hat == "bad" {
			return os.ErrPermission
		}
		return nil
	}
	b := newPageBackend(e.a, e.cfgPath)
	res := make(chan string, 2)
	for _, h := range []string{"tmp", "keep"} {
		go func(h string) {
			n, err := b.Launch(context.Background(), h)
			res <- h + "=" + strings.Join(n, "|") + " " + strconv.FormatBool(err == nil)
		}(h)
	}
	got := []string{<-res, <-res}
	if !(strings.Contains(strings.Join(got, ","), "tmp=kept tmp true") && strings.Contains(strings.Join(got, ","), "keep=kept keep true")) {
		t.Errorf("notices %v", got)
	}
}

// the first message names the record and the profiles folder, and doing what it says works in one pass.
func TestSetupLostConfigurationOnePass(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.run("setup", "--config", e.cfgPath)
	if err := os.Remove(e.cfgPath); err != nil {
		t.Fatal(err)
	}
	rec := hatsconfig.InstallRecordPath(e.cfgPath)
	root := filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles")
	rc, _, er := e.run("setup", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, rec) || !strings.Contains(er, root) || !strings.Contains(er, "mv ") || !strings.Contains(er, "Nothing was written") {
		t.Fatalf("rc=%d\n%s", rc, er)
	}
	for _, p := range []string{rec, root} {
		if err := os.Rename(p, p+".old"); err != nil {
			t.Fatal(err)
		}
	}
	if rc, out, er := e.run("setup", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("one pass failed: rc=%d\n%s\n%s", rc, out, er)
	}
}

// after a failed apply the list holds the command, and it carries --config.
func TestSetupMissingListHoldsApplyWithConfig(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.run("setup", "--config", e.cfgPath)
	root := filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles")
	if err := os.RemoveAll(filepath.Join(root, "hat-everyday")); err != nil {
		t.Fatal(err)
	}
	rc, out, _ := e.run("setup", "--config", e.cfgPath)
	i := strings.Index(out, "what is missing")
	if rc != 1 || i < 0 || !strings.Contains(out[i:], "blackbird hats apply --config "+shellQuote(e.cfgPath)) {
		t.Errorf("rc=%d\n%s", rc, out)
	}
	// Without a start page asked for, no start-page command is printed.
	if strings.Contains(out, "blackbird hats start-page") {
		t.Errorf("a start page the user did not ask for:\n%s", out)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"/a/b-c.yaml": "/a/b-c.yaml", "/a b/c": "'/a b/c'", "/it's": `'/it'\''s'`, "": "''"} {
		if got := shellQuote(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	e := newEnv(t)
	if got := e.a.cfgArg(filepath.Join(e.home, "default-config.yaml")); got != "" {
		t.Errorf("default path: %q", got)
	}
	if got := e.a.cfgArg("/x y/c.yaml"); got != " --config '/x y/c.yaml'" {
		t.Errorf("%q", got)
	}
}

// a damaged record: the advice names doctor and the move that lets apply work, and it works.
func TestDamagedRecordAdviceWorks(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	e.run("setup", "--config", e.cfgPath)
	rec := hatsconfig.InstallRecordPath(e.cfgPath)
	if err := os.WriteFile(rec, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := e.run("setup", "--config", e.cfgPath)
	if !strings.Contains(out, "damaged") || !strings.Contains(out, "mv "+shellQuote(rec)) || !strings.Contains(out, "blackbird hats doctor --config") {
		t.Errorf("setup:\n%s", out)
	}
	rc, _, er := e.run("add", "play", "--class", "durable", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "blackbird hats doctor --config") || !strings.Contains(er, "move it aside") || strings.Contains(er, "run: blackbird hats apply\n") {
		t.Errorf("add rc=%d\n%s", rc, er)
	}
	if err := os.Rename(rec, rec+".damaged"); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Errorf("apply after moving the record aside: %s", er)
	}
}

// pages are found whatever spelling the configuration path has.
func TestRunningPagesFoundForARelativePath(t *testing.T) {
	e := newEnv(t)
	abs, _ := filepath.Abs("rel-config.yaml")
	e.a.psFn = func() ([]string, error) {
		return []string{"  4242 /bin/blackbird hats serve-page --config " + abs}, nil
	}
	p, known := e.a.runningPages("rel-config.yaml")
	if !known || len(p) != 1 || p[0] != 4242 {
		t.Errorf("pids %v known %v", p, known)
	}
	if p, _ := e.a.runningPages("other.yaml"); len(p) != 0 {
		t.Errorf("another configuration's page: %v", p)
	}
}

// the page is started with an absolute path whatever the user typed.
func TestStartPageHandsOverAnAbsolutePath(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	var got string
	e.a.pageCmdFn = func(cfgPath string) (*exec.Cmd, error) {
		got = cfgPath
		return exec.Command("/usr/bin/true"), nil
	}
	e.a.readyTimeout = 200 * time.Millisecond
	f, _ := hatsconfig.Load(e.cfgPath)
	home, _ := e.a.home()
	_, _ = e.a.startPage("some/relative.yaml", f.ToBrowserConfig(home), "keep")
	if got == "" || !filepath.IsAbs(got) || !strings.HasSuffix(got, "some/relative.yaml") {
		t.Errorf("the page was handed %q", got)
	}
}

// install.sh: its last step passes no start page of its own and does not say to run setup again.
func TestInstallerSetupStep(t *testing.T) {
	b, err := os.ReadFile(installScript())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "# ---- 9. setup")
	if i < 0 {
		t.Fatal("step 9 not found")
	}
	step := s[i:]
	if strings.Contains(step, "--start-page") {
		t.Error("the installer passes a start page the user did not give")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "args.txt")
	fake := filepath.Join(dir, "blackbird")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> '"+log+"'\n[ \"$FAKE_RC\" = 1 ] && exit 1\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(yes, rc string) (string, string, error) {
		script := "say() { echo \"$@\"; }\nerr() { echo \"$@\" >&2; }\nBIN=" + dir + "\nPROG=blackbird\nNO_SETUP=0\nYES=" + yes + "\n" + step
		c := exec.Command("/bin/sh", "-c", script)
		c.Env = append(os.Environ(), "FAKE_RC="+rc)
		var o, er strings.Builder
		c.Stdout, c.Stderr = &o, &er
		err := c.Run()
		return o.String(), er.String(), err
	}
	if _, _, err := run("1", "0"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	if strings.TrimSpace(string(got)) != "hats setup --yes" {
		t.Errorf("--yes ran %q", got)
	}
	_ = os.Remove(log)
	if _, _, err := run("0", "0"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(log)
	if strings.TrimSpace(string(got)) != "hats setup" {
		t.Errorf("plain run ran %q", got)
	}
	_, er, err := run("0", "1")
	if err == nil || !strings.Contains(er, "Read what setup printed above") || strings.Contains(er, "run: "+dir+"/blackbird hats setup") || !strings.Contains(er, dir+"/blackbird\" hats doctor") {
		t.Errorf("failure text: err=%v\n%s", err, er)
	}
}
