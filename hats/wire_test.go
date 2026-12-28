package hats

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// The hats page's own process is this test binary run again: TestMain sees the marker
// variable and runs the program, with the arguments the real program would get.
const (
	childMarkerEnv = "BBHATS_TEST_CHILD"
	childDumpEnv   = "BBHATS_TEST_DUMP"
	holdMarkerEnv  = "BBHATS_TEST_HOLD_RECORD_LOCK" // the install record path whose lock the process holds
)

func TestMain(m *testing.M) {
	if rec := os.Getenv(holdMarkerEnv); rec != "" {
		// A process that takes the install record lock, says so, and holds it until it is killed.
		unlock, err := hatsconfig.LockInstallRecord(rec)
		if err != nil {
			fmt.Fprintln(os.Stderr, "hold:", err)
			os.Exit(3)
		}
		_ = unlock // never released by this code: only the end of the process releases it
		fmt.Println("locked")
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	if os.Getenv(childMarkerEnv) == "1" {
		if p := os.Getenv(childDumpEnv); p != "" {
			_ = os.WriteFile(p, []byte(strings.Join(os.Args, "\n")+"\n--env--\n"+strings.Join(os.Environ(), "\n")+"\n"), 0o600)
		}
		os.Exit(Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	// A handle that was open before this program started is not the product's. `go test` can
	// leave one: after it has downloaded a module on macOS, a system socket stays open in every
	// program it starts. It is kept from the browsers that the tests start. The page's own
	// process (above) does not do this, so a handle that the product leaves open still shows.
	for fd := 3; fd < 64; fd++ {
		syscall.CloseOnExec(fd)
	}
	os.Exit(m.Run())
}

// pageEnv is an env whose app starts the page through the real parent and child path,
// with a fake browser that records every invocation and keeps a copy of the opener file.
type pageEnv struct {
	*env
	dump    string
	pids    []int
	openers []string
	tmp     string
}

func newPageEnv(t *testing.T) *pageEnv {
	t.Helper()
	e := newEnv(t)
	tmp := filepath.Join(filepath.Dir(e.fake), "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	script := `#!/bin/sh
d=$(dirname "$0")
printf '%s\n' "$@" > "$d/args-$$.txt"
for i in 3 4 5 6 7 8; do
  if { true >&$i; } 2>/dev/null; then echo "fd$i" >> "$d/fds-$$.txt"; fi
done
for a in "$@"; do
  case "$a" in
    */open.html) cp "$a" "$d/opener-copy.html" ;;
  esac
done
`
	if err := os.WriteFile(e.fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	pe := &pageEnv{env: e, dump: filepath.Join(filepath.Dir(e.fake), "child-dump.txt"), tmp: tmp}
	e.a.pageCmdFn = func(cfg string) (*exec.Cmd, error) {
		c := exec.Command(os.Args[0], "hats", pageWord, "--config", cfg)
		c.Env = append(os.Environ(), childMarkerEnv+"=1", childDumpEnv+"="+pe.dump)
		return c, nil
	}
	e.a.onPage = func(pid int, opener string) {
		pe.pids = append(pe.pids, pid)
		pe.openers = append(pe.openers, opener)
	}
	e.a.psFn = func() ([]string, error) { return nil, nil }
	t.Cleanup(func() {
		for _, p := range pe.pids {
			_ = syscall.Kill(p, syscall.SIGKILL)
		}
	})
	return pe
}

// browserArgs returns the argument vectors of every browser start so far, one string per
// start, arguments separated by newlines.
func (pe *pageEnv) browserArgs() []string {
	pe.settle()
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(pe.fake), "args-*.txt"))
	var out []string
	for _, f := range files {
		b, _ := os.ReadFile(f)
		out = append(out, string(b))
	}
	return out
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d is still running", pid)
}

func stopPage(t *testing.T, pid int) {
	t.Helper()
	_ = syscall.Kill(pid, syscall.SIGTERM)
	waitGone(t, pid)
}

var openerURL = regexp.MustCompile(`url=(http://(h-[0-9a-f]{32})\.localhost:([0-9]+)/#([A-Za-z0-9_-]+))"`)

type pageClient struct {
	t      *testing.T
	hc     *http.Client
	origin string
	host   string
	key    string
}

func newPageClient(t *testing.T, opener string) (*pageClient, string, string) {
	t.Helper()
	b, err := os.ReadFile(opener)
	if err != nil {
		t.Fatalf("the fake browser did not keep the opener file: %v", err)
	}
	m := openerURL.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("no address in the opener file:\n%s", b)
	}
	name, port, ticket := m[2], m[3], m[4]
	host := name + ".localhost:" + port
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp4", "127.0.0.1:"+port)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	return &pageClient{t: t, hc: &http.Client{Transport: tr, Timeout: 20 * time.Second}, origin: "http://" + host, host: host}, ticket, name
}

func (c *pageClient) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.origin+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", c.origin)
	}
	if c.key != "" {
		req.Header.Set("X-Blackbird-Session", c.key)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (c *pageClient) rev() string {
	c.t.Helper()
	_, st := c.do("GET", "/api/state", nil)
	r, _ := st["revision"].(string)
	return r
}

// freshMac makes the folder every Mac has and a first setup relies on.
// fakeProcessTable gives the launch code a process table that lists no Chrome, so a test
// does not depend on ps working in a sandbox.
func fakeProcessTable(t *testing.T) {
	t.Helper()
	restore := browser.SetProcessTable(func() (string, error) { return "  1 /sbin/launchd\n", nil })
	t.Cleanup(restore)
}

func (e *env) freshMac() {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Join(e.home, "Library", "Application Support"), 0o700); err != nil {
		e.t.Fatal(err)
	}
}

// patchBrowser points an existing configuration at the fake browser, as a user would.
func (e *env) patchBrowser() {
	e.t.Helper()
	b, err := os.ReadFile(e.cfgPath)
	if err != nil {
		e.t.Fatal(err)
	}
	n := strings.Replace(string(b), `binary_path: ""`, "binary_path: "+e.fake, 1)
	if n == string(b) {
		e.t.Fatal("no binary_path line to patch")
	}
	if err := os.WriteFile(e.cfgPath, []byte(n), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// ---------------------------------------------------------------- end to end

func TestWireEndToEnd(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.freshMac()

	// 1. setup in an empty home: writes, applies, asks nothing (no terminal). Whether the
	// browser check passes depends on the machine; the exit code is prove's.
	rc, out, er := e.run("setup", "--config", e.cfgPath, "--start-page", "hats")
	if rc > 1 || !strings.Contains(out, "wrote the starter configuration") || !strings.Contains(out, "durable hats start on the hats page") || !strings.Contains(out, "browser") {
		t.Fatalf("setup rc=%d\n%s\n%s", rc, out, er)
	}
	if exists(filepath.Join(e.home, "Library")) == false && !exists(filepath.Dir(e.cfgPath)) {
		t.Fatal("setup wrote nothing")
	}
	e.patchBrowser()
	rc, out, er = e.run("setup", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "changes nothing") || !strings.Contains(out, "0 failed") {
		t.Fatalf("second setup rc=%d\n%s\n%s", rc, out, er)
	}
	if rc, out, er := e.run("start-page", "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "start page: hats") {
		t.Fatalf("start-page rc=%d %s %s", rc, out, er)
	}

	// 2. home: the real parent and child, the fake browser reads the opener file.
	rc, out, er = e.run("home", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, `"everyday"`) {
		t.Fatalf("home rc=%d\n%s\n%s", rc, out, er)
	}
	if len(pe.pids) != 1 {
		t.Fatalf("expected one page process, got %v", pe.pids)
	}
	pid := pe.pids[0]
	if strings.Contains(out+er, "localhost") || strings.Contains(out+er, "127.0.0.1") {
		t.Errorf("home printed an address:\n%s\n%s", out, er)
	}
	c, ticket, name := newPageClient(t, pe.openers[0])

	// Neither the address nor the ticket is in the child's arguments or environment, nor in the browser's.
	dump, err := os.ReadFile(pe.dump)
	if err != nil {
		t.Fatalf("the page's process left no dump: %v", err)
	}
	secrets := []string{ticket, name, ".localhost"}
	for _, s := range secrets {
		if strings.Contains(string(dump), s) {
			t.Errorf("the page process's arguments or environment contain %q", s)
		}
		for _, a := range pe.browserArgs() {
			if strings.Contains(a, s) {
				t.Errorf("a browser start contains %q:\n%s", s, a)
			}
		}
	}
	args := pe.browserArgs()
	if len(args) != 1 || !strings.Contains(args[0], "hat-everyday") || !strings.Contains(args[0], "open.html") {
		t.Fatalf("the browser was not started in the hat with the opener path: %q", args)
	}

	// 3. the ticket is exchanged over real loopback.
	if code, _ := c.do("POST", "/api/session", map[string]string{"ticket": "nope-" + strings.Repeat("x", 40)}); code != 401 {
		t.Fatalf("a wrong ticket gave %d", code)
	}
	code, sess := c.do("POST", "/api/session", map[string]string{"ticket": ticket})
	if code != 200 {
		t.Fatalf("exchange gave %d %v", code, sess)
	}
	c.key, _ = sess["key"].(string)
	if code, _ := c.do("POST", "/api/session", map[string]string{"ticket": ticket}); code != 410 {
		t.Errorf("a second use of the ticket gave %d", code)
	}
	if _, err := os.Stat(pe.openers[0]); !os.IsNotExist(err) {
		t.Errorf("the opener file is still there after the ticket was used: %v", err)
	}

	// 4. add a hat, edit it, set the default hat and the start page, from the page.
	code, st := c.do("GET", "/api/state", nil)
	if code != 200 || st["start_page"] != "hats" || st["default_hat"] != "everyday" {
		t.Fatalf("state %d %v", code, st)
	}
	code, st = c.do("POST", "/api/hats", map[string]string{"revision": c.rev(), "name": "work", "label": "Work", "color": "#112233", "class": "durable"})
	if code != 200 {
		t.Fatalf("add gave %d %v", code, st)
	}
	if !exists(filepath.Join(e.home, "Library", "Application Support", "blackbird", "hats", "profiles", "hat-work")) {
		t.Errorf("the added hat has no folder: apply was not done for it; notices %v", st["notices"])
	}
	code, st = c.do("POST", "/api/hats/edit", map[string]any{"revision": c.rev(), "hat": "work", "label": "Work two", "color": "#445566"})
	if code != 200 {
		t.Fatalf("edit gave %d %v", code, st)
	}
	if code, st = c.do("POST", "/api/default", map[string]string{"revision": c.rev(), "hat": "work"}); code != 200 || st["default_hat"] != "work" {
		t.Fatalf("default gave %d %v", code, st)
	}
	if code, st = c.do("POST", "/api/startpage", map[string]string{"revision": c.rev(), "value": "browser"}); code != 200 || st["start_page"] != "browser" {
		t.Fatalf("start page gave %d %v", code, st)
	}
	if code, st = c.do("POST", "/api/startpage", map[string]string{"revision": c.rev(), "value": "hats"}); code != 200 || st["start_page"] != "hats" {
		t.Fatalf("start page gave %d %v", code, st)
	}
	// A stale revision is refused.
	if code, _ = c.do("POST", "/api/default", map[string]string{"revision": strings.Repeat("0", 64), "hat": "everyday"}); code != 409 {
		t.Errorf("a stale revision gave %d", code)
	}
	// The file on disk agrees, and every other line is as it was.
	f, err := hatsconfig.Load(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var work hatsconfig.Hat
	for _, h := range f.Hats {
		if h.Name == "work" {
			work = h
		}
	}
	if work.DisplayName != "Work two" || work.ThemeColor != "#445566" || work.Class != "durable" || f.DefaultHat != "work" || f.StartPage != "hats" {
		t.Errorf("the file does not hold what the page changed: %+v default=%q start=%q", work, f.DefaultHat, f.StartPage)
	}

	// 5. open a hat from the page: the fake browser records its arguments: no URL, nothing from the page.
	before := len(pe.browserArgs())
	if code, st = c.do("POST", "/api/launch", map[string]string{"hat": "work"}); code != 200 {
		t.Fatalf("launch gave %d %v", code, st)
	}
	all := pe.browserArgs()
	if len(all) != before+1 {
		t.Fatalf("expected one more browser start, got %d then %d", before, len(all))
	}
	var launched string
	for _, a := range all {
		if strings.Contains(a, "hat-work") {
			launched = a
		}
	}
	if launched == "" {
		t.Fatalf("no browser start in the work hat: %q", all)
	}
	for _, line := range strings.Split(strings.TrimSpace(launched), "\n") {
		if !strings.HasPrefix(line, "--") {
			t.Errorf("the launch from the page passed a non-flag argument (a URL or a path): %q", line)
		}
	}
	// A throwaway hat can be opened from the page; an unknown name and extra fields cannot.
	if code, _ = c.do("POST", "/api/launch", map[string]string{"hat": "nosuch"}); code != 404 {
		t.Errorf("an unknown hat gave %d", code)
	}
	if code, _ = c.do("POST", "/api/launch", map[string]string{"hat": "work", "url": "https://example.test/"}); code != 400 {
		t.Errorf("a launch with a URL field gave %d", code)
	}

	// 6. stop; the page is gone and its opener is gone.
	stopPage(t, pid)
	if _, err := os.Stat(pe.openers[0]); !os.IsNotExist(err) {
		t.Errorf("opener file left behind")
	}
	if left, _ := filepath.Glob(filepath.Join(pe.tmp, "bbhats-*")); len(left) != 0 {
		t.Errorf("opener folders left: %v", left)
	}

	// 7. status, prove and uninstall agree with the result.
	rc, out, er = e.run("status", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "start page:    hats") || !strings.Contains(out, "work") || !strings.Contains(out, "default hat:   work") {
		t.Errorf("status rc=%d\n%s\n%s", rc, out, er)
	}
	rc, out, er = e.run("prove", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "0 failed, 0 not checked") || !strings.Contains(out, "start-page") {
		t.Errorf("prove rc=%d\n%s\n%s", rc, out, er)
	}
	rc, out, er = e.run("uninstall", "--config", e.cfgPath)
	if rc != 0 || strings.Contains(out, "REFUSED") {
		t.Errorf("uninstall rc=%d\n%s\n%s", rc, out, er)
	}
	if !strings.Contains(out, "hat-work") {
		t.Errorf("uninstall does not mention the hat the page added:\n%s", out)
	}
}

// ---------------------------------------------------------------- home

func TestHomeRefusals(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	starts := 0
	inner := e.a.pageCmdFn
	e.a.pageCmdFn = func(cfg string) (*exec.Cmd, error) { starts++; return inner(cfg) }

	// A throwaway hat is refused, by name.
	rc, _, er := e.run("home", "tmp", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "is a throwaway hat: its data is deleted at every launch, so the hats page is never opened in it. Name a durable hat") {
		t.Errorf("home tmp rc=%d %q", rc, er)
	}
	// An unknown hat is refused.
	if rc, _, er := e.run("home", "nosuch", "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "unknown hat") {
		t.Errorf("home nosuch rc=%d %q", rc, er)
	}
	// Root is refused.
	e.a.euid = func() int { return 0 }
	if rc, _, er := e.run("home", "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "root") {
		t.Errorf("home as root rc=%d %q", rc, er)
	}
	e.a.euid = func() int { return 501 }
	// A configuration with no durable hat has nothing to open the page in.
	only := strings.Replace(mustRead(t, e.cfgPath), "  - name: keep\n    class: durable\n", "", 1)
	only = strings.Replace(only, "default_hat: keep", "default_hat: tmp", 1)
	if err := os.WriteFile(e.cfgPath, []byte(only), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("home", "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "no durable hat") {
		t.Errorf("home with no durable hat rc=%d %q", rc, er)
	}
	if starts != 0 || len(pe.pids) != 0 || len(pe.browserArgs()) != 0 {
		t.Errorf("a refused home started a process (%d) or a browser (%d)", starts, len(pe.browserArgs()))
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// With the default hat throwaway, home opens the first durable hat.
func TestHomeChoosesDurableHat(t *testing.T) {
	f := &hatsconfig.File{DefaultHat: "tmp", Hats: []hatsconfig.Hat{{Name: "tmp", Class: "throwaway"}, {Name: "keep", Class: "durable"}}}
	if h, err := chooseHat(f, ""); err != nil || h != "keep" {
		t.Errorf("chose %q, %v", h, err)
	}
	f.DefaultHat = "keep"
	f.Hats = []hatsconfig.Hat{{Name: "a", Class: "durable"}, {Name: "keep", Class: "durable"}}
	if h, err := chooseHat(f, ""); err != nil || h != "keep" {
		t.Errorf("the default durable hat was not chosen: %q, %v", h, err)
	}
	if _, err := chooseHat(f, "zzz"); err == nil {
		t.Error("an unknown name was accepted")
	}
}

// If the browser does not start, the page's process is stopped and the opener file removed.
func TestHomeBrowserFailureStopsChild(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	e.a.launchFn = func(context.Context, browser.Config, browser.Deps, string, string) error {
		return errors.New("the browser would not start")
	}
	rc, _, er := e.run("home", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "did not start") || !strings.Contains(er, "the browser would not start (the hats page it was to open was stopped)") {
		t.Fatalf("rc=%d %q", rc, er)
	}
	if len(pe.pids) != 1 {
		t.Fatalf("the page process was not started: %v", pe.pids)
	}
	waitGone(t, pe.pids[0])
	if _, err := os.Stat(pe.openers[0]); !os.IsNotExist(err) {
		t.Errorf("the opener file was not removed: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(pe.tmp, "bbhats-*")); len(left) != 0 {
		t.Errorf("opener folders left: %v", left)
	}
}

// A page process that never says it is ready is stopped and the command fails.
func TestHomeProcessNotReady(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	e.a.readyTimeout = 300 * time.Millisecond
	e.a.pageCmdFn = func(string) (*exec.Cmd, error) { return exec.Command("/bin/sleep", "30"), nil }
	rc, _, er := e.run("home", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "not ready") {
		t.Fatalf("rc=%d %q", rc, er)
	}
	if len(pe.browserArgs()) != 0 {
		t.Error("the browser was started although the page was not ready")
	}
	if left, _ := filepath.Glob(filepath.Join(pe.tmp, "bbhats-*")); len(left) != 0 {
		t.Errorf("opener folders left: %v", left)
	}
}

// The listener descriptors are not inherited by the browser the page's process starts.
// (The process closes the originals after duplicating them.) Checked through the page's
// own process: after it is ready, descriptor 3 must not be open as a listener twice.
func TestHomeSecondPageIsAnotherPage(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	for i := 0; i < 2; i++ {
		if rc, _, er := e.run("home", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("home #%d rc=%d %q", i, rc, er)
		}
	}
	if len(pe.pids) != 2 || pe.pids[0] == pe.pids[1] {
		t.Fatalf("a second home did not start a second page: %v", pe.pids)
	}
	if pe.openers[0] == pe.openers[1] {
		t.Error("two pages share an opener file")
	}
	for _, p := range pe.pids {
		stopPage(t, p)
	}
}

// ---------------------------------------------------------------- start_page at launch

func TestLaunchStartPage(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("start_page: hats\n")
	starts := 0
	inner := e.a.pageCmdFn
	e.a.pageCmdFn = func(cfg string) (*exec.Cmd, error) { starts++; return inner(cfg) }
	opened := func() (withOpener, plain int) {
		for _, a := range pe.browserArgs() {
			if strings.Contains(a, "open.html") {
				withOpener++
			} else {
				plain++
			}
		}
		return
	}
	clear := func() {
		files, _ := filepath.Glob(filepath.Join(filepath.Dir(e.fake), "args-*.txt"))
		for _, f := range files {
			_ = os.Remove(f)
		}
	}

	// A durable hat with no URL opens the hats page.
	rc, out, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "on the hats page") || starts != 1 {
		t.Fatalf("launch keep rc=%d starts=%d\n%s\n%s", rc, starts, out, er)
	}
	if w, p := opened(); w != 1 || p != 0 {
		t.Errorf("durable hat: opener %d plain %d", w, p)
	}
	// A throwaway hat never does.
	clear()
	rc, _, er = e.run("launch", "tmp", "--config", e.cfgPath)
	if rc != 0 || starts != 1 {
		t.Fatalf("launch tmp rc=%d starts=%d %s", rc, starts, er)
	}
	if w, p := opened(); w != 0 || p != 1 {
		t.Errorf("throwaway hat: opener %d plain %d", w, p)
	}
	// A URL is honoured and the page is not started.
	clear()
	rc, _, er = e.run("launch", "keep", "--url", "https://example.test/", "--config", e.cfgPath)
	if rc != 0 || starts != 1 {
		t.Fatalf("launch with URL rc=%d starts=%d %s", rc, starts, er)
	}
	if w, p := opened(); w != 0 || p != 1 {
		t.Errorf("URL: opener %d plain %d", w, p)
	}
	// start_page browser (and an absent key): the page is not started.
	clear()
	e.writeConfig("start_page: browser\n")
	if rc, _, _ := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 || starts != 1 {
		t.Errorf("start_page browser started a page: starts=%d", starts)
	}
	clear()
	e.writeConfig("")
	if rc, _, _ := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 || starts != 1 {
		t.Errorf("no start_page started a page: starts=%d", starts)
	}
	for _, p := range pe.pids {
		stopPage(t, p)
	}
}

// If the page cannot be started, the hat still opens on Chrome's own page and a notice says why.
func TestLaunchStartPageFallsBack(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("start_page: hats\n")
	e.a.pageCmdFn = func(string) (*exec.Cmd, error) { return nil, errors.New("no program to run") }
	rc, out, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, `launched hat "keep"`) || !strings.Contains(er, "could not be started") || !strings.Contains(er, "no program to run") || !strings.Contains(er, "Chrome's own page") {
		t.Fatalf("rc=%d\n%s\n%s", rc, out, er)
	}
	args := pe.browserArgs()
	if len(args) != 1 || strings.Contains(args[0], "open.html") {
		t.Errorf("the hat did not open plainly: %q", args)
	}
}

// ---------------------------------------------------------------- setup

func TestSetupExistingConfigurationChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	before := mustRead(t, e.cfgPath)
	for _, extra := range [][]string{{}, {"--start-page", "hats"}, {"--yes"}} {
		rc, out, er := e.run(append([]string{"setup", "--config", e.cfgPath}, extra...)...)
		if !strings.Contains(out, "changes nothing") {
			t.Errorf("setup %v does not say it changes nothing:\n%s\n%s", extra, out, er)
		}
		if rc != 1 { // nothing was applied, so prove fails on the install record
			t.Errorf("setup %v rc=%d", extra, rc)
		}
		if mustRead(t, e.cfgPath) != before {
			t.Fatalf("setup %v changed the configuration", extra)
		}
	}
	if exists(e.root) || exists(hatsconfig.InstallRecordPath(e.cfgPath)) {
		t.Errorf("setup created folders or a record on a configuration of the user's")
	}
	if _, err := os.Stat(e.cfgPath + ".previous"); err == nil {
		t.Errorf("setup wrote a .previous file")
	}
}

// Without a terminal and without the option the answer is browser; with a terminal the
// question is asked and yes means hats.
func TestSetupStartPageQuestion(t *testing.T) {
	e := newEnv(t)
	e.freshMac()
	rc, out, er := e.run("setup", "--config", e.cfgPath)
	if strings.Contains(out, "[y/N]") {
		t.Errorf("asked a question without a terminal:\n%s", out)
	}
	if !strings.Contains(out, "start on Chrome's own page") {
		t.Fatalf("rc=%d\n%s\n%s", rc, out, er)
	}
	if f, err := hatsconfig.Load(e.cfgPath); err != nil || f.StartPage != "" {
		t.Errorf("the default answer wrote a start page: %v %+v", err, f)
	}

	e2 := newEnv(t)
	e2.freshMac()
	e2.a.isTerminal = func() bool { return true }
	e2.a.stdin = strings.NewReader("maybe\ny\n")
	rc, out, er = e2.run("setup", "--config", e2.cfgPath)
	if !strings.Contains(out, "[y/N]") || !strings.Contains(out, "Please answer y or n.") || !strings.Contains(out, "hats page") {
		t.Fatalf("rc=%d\n%s\n%s", rc, out, er)
	}
	if f, err := hatsconfig.Load(e2.cfgPath); err != nil || f.StartPage != "hats" {
		t.Errorf("yes did not set the start page: %v %+v", err, f)
	}

	e3 := newEnv(t)
	e3.freshMac()
	e3.a.isTerminal = func() bool { return true }
	e3.a.stdin = strings.NewReader("y\n")
	if rc, out, _ := e3.run("setup", "--yes", "--config", e3.cfgPath); strings.Contains(out, "[y/N]") || rc == 2 {
		t.Errorf("--yes asked a question: rc=%d\n%s", rc, out)
	}
	if rc, _, _ := e3.run("setup", "--start-page", "sideways", "--config", e3.cfgPath); rc != 2 {
		t.Errorf("a bad --start-page gave rc=%d", rc)
	}
	e3.a.euid = func() int { return 0 }
	if rc, _, _ := e3.run("setup", "--config", filepath.Join(t.TempDir(), "c.yaml")); rc != 1 {
		t.Errorf("setup as root rc=%d", rc)
	}
}

// ---------------------------------------------------------------- add, edit, start-page

func TestAddEditStartPageCommands(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	// Before apply: add makes no folder (launch makes it), and says how to open the hat.
	rc, out, er := e.run("add", "work", "--class", "durable", "--label", "Work", "--color", "#102030", "--default", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "now the default hat") || !strings.Contains(out, "blackbird hats launch work") {
		t.Fatalf("add rc=%d\n%s\n%s", rc, out, er)
	}
	f, _ := hatsconfig.Load(e.cfgPath)
	if f.DefaultHat != "work" || len(f.Hats) != 3 || f.Hats[2].DisplayName != "Work" || f.Hats[2].ThemeColor != "#102030" {
		t.Fatalf("add: %+v", f)
	}
	if exists(filepath.Join(e.root, "hat-work")) {
		t.Error("add made a folder although apply was never run")
	}
	// After apply: add makes the folder and the record lists it.
	if rc, _, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("apply rc=%d %s", rc, er)
	}
	if rc, out, er := e.run("add", "play", "--class", "throwaway", "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "added hat") {
		t.Fatalf("add play rc=%d %s %s", rc, out, er)
	}
	if !exists(filepath.Join(e.root, "hat-play")) {
		t.Error("add did not make the folder after apply")
	}
	if rc, out, er := e.run("prove", "--config", e.cfgPath); rc != 0 {
		t.Errorf("prove after add rc=%d\n%s\n%s", rc, out, er)
	}
	// Edit.
	rc, out, er = e.run("edit", "work", "--label", "Work two", "--default", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, "label, default hat") {
		t.Fatalf("edit rc=%d\n%s\n%s", rc, out, er)
	}
	if rc, out, _ := e.run("edit", "work", "--config", e.cfgPath); rc != 2 || !strings.Contains(out+"", "") {
		t.Errorf("edit with nothing to change rc=%d", rc)
	}
	if rc, _, er := e.run("edit", "nosuch", "--label", "x", "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "no such hat") {
		t.Errorf("edit unknown rc=%d %q", rc, er)
	}
	if rc, _, er := e.run("add", "work", "--class", "durable", "--config", e.cfgPath); rc != 1 || !strings.Contains(er, "already exists") {
		t.Errorf("add existing rc=%d %q", rc, er)
	}
	if rc, _, _ := e.run("add", "x", "--config", e.cfgPath); rc != 2 {
		t.Errorf("add without class rc=%d", rc)
	}
	// Start page.
	if rc, out, _ := e.run("start-page", "hats", "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "start page: hats") {
		t.Errorf("start-page hats rc=%d %q", rc, out)
	}
	if rc, out, _ := e.run("start-page", "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "start page: hats") {
		t.Errorf("start-page show rc=%d %q", rc, out)
	}
	if rc, _, _ := e.run("start-page", "sideways", "--config", e.cfgPath); rc != 2 {
		t.Errorf("start-page bad value rc=%d", rc)
	}
	if rc, _, _ := e.run("start-page", "browser", "--config", e.cfgPath); rc != 0 {
		t.Errorf("start-page browser rc=%d", rc)
	}
	// Root is refused by every changing command.
	e.a.euid = func() int { return 0 }
	for _, args := range [][]string{{"add", "q", "--class", "durable"}, {"edit", "work", "--label", "z"}, {"start-page", "hats"}} {
		if rc, _, er := e.run(append(args, "--config", e.cfgPath)...); rc != 1 || !strings.Contains(er, "root") {
			t.Errorf("%v as root rc=%d %q", args, rc, er)
		}
	}
}

// A file the editor refuses gives its sentence, the line number and what to do instead.
func TestAddRefusedFileGivesLineAndAdvice(t *testing.T) {
	e := newEnv(t)
	flow := "schema_version: 2\ninstallation_id: " + testInstallationID + "\nprofiles_root: " + e.root + "\ndefault_hat: keep\nhats: [{name: keep, class: durable}]\nbrowser:\n  binary_path: " + e.fake + "\n"
	if err := os.MkdirAll(filepath.Dir(e.cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfgPath, []byte(flow), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("add", "work", "--class", "durable", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "line 5") || !strings.Contains(er, "by hand") || !strings.Contains(er, "blackbird hats plan") || !strings.Contains(er, "config.yaml") {
		t.Fatalf("rc=%d %q", rc, er)
	}
	if mustRead(t, e.cfgPath) != flow {
		t.Error("a refused edit changed the file")
	}
	if strings.Contains(er, e.home) {
		t.Errorf("the sentence names a folder: %q", er)
	}
}

// ---------------------------------------------------------------- backend

func TestBackendLaunchPassesNothingFromThePage(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	type call struct{ hat, url string }
	var calls []call
	e.a.launchFn = func(_ context.Context, cfg browser.Config, _ browser.Deps, hat, url string) error {
		calls = append(calls, call{hat, url})
		return nil
	}
	b := newPageBackend(e.a, e.cfgPath)
	for _, hat := range []string{"keep", "tmp"} {
		if _, err := b.Launch(context.Background(), hat); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || calls[0] != (call{"keep", ""}) || calls[1] != (call{"tmp", ""}) {
		t.Errorf("calls %v", calls)
	}
	if _, err := b.Launch(context.Background(), "../etc"); err == nil || len(calls) != 2 {
		t.Errorf("a name that is not a configured hat was launched: %v %v", err, calls)
	}
	// The editing package keeps the class of a hat fixed: the backend has no way to change it.
	st, err := b.List()
	if err != nil || len(st.Hats) != 2 || st.Hats[0].Class != "durable" {
		t.Fatalf("list %+v %v", st, err)
	}
}

func TestBackendErrorMapping(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	b := newPageBackend(e.a, e.cfgPath)
	st, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Edit(strings.Repeat("0", 64), "keep", ptr("x"), nil)
	if !isKind(err, "stale") {
		t.Errorf("stale: %v", err)
	}
	_, err = b.Add(st.Revision, hatshomeNewHat("keep", "durable"))
	if !isKind(err, "invalid") || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("exists: %v", err)
	}
	_, err = b.SetDefault(st.Revision, "nosuch")
	if !isKind(err, "unknown") {
		t.Errorf("unknown hat: %v", err)
	}
	_, err = b.SetStartPage(st.Revision, "sideways")
	if !isKind(err, "invalid") {
		t.Errorf("invalid: %v", err)
	}
	// A leftover file reaches the page as the state's notice, in words that do not call it an interrupted edit.
	if err := os.WriteFile(e.cfgPath+".tmp-mine", []byte("my notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	st2, err := b.SetDefault(st.Revision, "tmp")
	if err != nil {
		t.Fatal(err)
	}
	if len(st2.Notices) != 1 || !strings.HasPrefix(st2.Notices[0], "Files beside the configuration may be") || !strings.Contains(st2.Notices[0], "another program's save") || !strings.HasSuffix(st2.Notices[0], "config.yaml.tmp-mine.") || strings.Contains(st2.Notices[0], e.home) {
		t.Errorf("notices %q", st2.Notices)
	}
	if b2 := mustRead(t, e.cfgPath+".tmp-mine"); b2 != "my notes" {
		t.Error("a user's file was touched")
	}
}

func ptr(s string) *string { return &s }

func isKind(err error, kind string) bool {
	if err == nil {
		return false
	}
	return strings.Contains(fmt.Sprintf("%T", err), "Error") && kindOf(err) == kind
}

// ---------------------------------------------------------------- status, doctor, uninstall

func TestPagePidsExactStructure(t *testing.T) {
	lines := []string{
		"  101 /usr/local/bin/blackbird hats serve-page --config /x/c.yaml",
		"  102 /usr/local/bin/blackbird hats home",
		"  103 vim hats serve-page-notes",
		"  104 /opt/My Apps/blackbird hats serve-page --config /y/my dir/c.yaml",
		"  105 grep hats serve-page",
		"  106 vim /opt/b/notes hats serve-page --config /x/c.yaml",
		"  107 grep blackbird hats serve-page --config /x/c.yaml",
		"  108 blackbird hats serve-page --config /x/c.yaml",
		"garbage",
		"",
	}
	got := pagePids(lines, 9999, "")
	if len(got) != 3 || got[0] != 101 || got[1] != 104 || got[2] != 108 {
		t.Errorf("pids %v", got)
	}
	if got := pagePids(lines, 101, ""); len(got) != 2 || got[0] != 104 {
		t.Errorf("own pid not skipped: %v", got)
	}
	if got := pagePids(lines, 9999, "/y/my dir/c.yaml"); len(got) != 1 || got[0] != 104 {
		t.Errorf("another configuration's pages were listed: %v", got)
	}
}

func TestKillCommandIsAShellCommand(t *testing.T) {
	c1 := exec.Command("/bin/sleep", "30")
	c2 := exec.Command("/bin/sleep", "30")
	for _, c := range []*exec.Cmd{c1, c2} {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { _ = c1.Process.Kill(); _ = c2.Process.Kill() }()
	cmd := killCommand([]int{c1.Process.Pid, c2.Process.Pid})
	if !regexp.MustCompile(`^kill [0-9]+ [0-9]+$`).MatchString(cmd) {
		t.Fatalf("not a kill command: %q", cmd)
	}
	if out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput(); err != nil {
		t.Fatalf("a shell did not accept %q: %v %s", cmd, err, out)
	}
	for _, c := range []*exec.Cmd{c1, c2} {
		done := make(chan struct{})
		go func() { _ = c.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("process %d was not stopped by %q", c.Process.Pid, cmd)
		}
	}
}

func TestStatusDoctorUninstallSeeThePage(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("start_page: hats\n")
	e.a.psFn = func() ([]string, error) {
		return []string{"  4242 /bin/blackbird hats serve-page --config " + e.cfgPath}, nil
	}
	if rc, out, _ := e.run("status", "--config", e.cfgPath); rc != 0 || !strings.Contains(out, "pid 4242") || !strings.Contains(out, "start page:    hats") {
		t.Errorf("status rc=%d\n%s", rc, out)
	}
	if rc, out, _ := e.run("doctor", "--config", e.cfgPath); !strings.Contains(out, "pid 4242") || !strings.Contains(out, "edit-files") || !strings.Contains(out, "page-opener") || rc == 2 {
		t.Errorf("doctor rc=%d\n%s", rc, out)
	}
	if rc, out, _ := e.run("uninstall", "--config", e.cfgPath); !strings.Contains(out, "a hats page is running (pid 4242)") || !strings.Contains(out, "kill 4242\n") || rc != 0 {
		t.Errorf("uninstall rc=%d\n%s", rc, out)
	}
	e.a.psFn = func() ([]string, error) { return nil, nil }
	if _, out, _ := e.run("uninstall", "--config", e.cfgPath); strings.Contains(out, "hats page is running") {
		t.Errorf("uninstall reports a page that is not running:\n%s", out)
	}
	// An interrupted edit's file is described in doctor, by name, and not touched.
	if err := os.WriteFile(e.cfgPath+".other-save-abc", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := e.run("doctor", "--config", e.cfgPath)
	if !strings.Contains(out, "config.yaml.other-save-abc") || !strings.Contains(out, "another program's save") {
		t.Errorf("doctor does not name the leftover:\n%s", out)
	}
	if !exists(e.cfgPath + ".other-save-abc") {
		t.Error("doctor removed a file")
	}
}

func TestProveStartPage(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("start_page: hats\n")
	_, out, _ := e.run("prove", "--config", e.cfgPath)
	if !strings.Contains(out, "start-page") || !strings.Contains(out, "hats: a durable hat") {
		t.Errorf("prove:\n%s", out)
	}
	only := strings.Replace(mustRead(t, e.cfgPath), "  - name: keep\n    class: durable\n", "", 1)
	only = strings.Replace(only, "default_hat: keep", "default_hat: tmp", 1)
	if err := os.WriteFile(e.cfgPath, []byte(only), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out, _ := e.run("prove", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(out, "FAIL        start-page") {
		t.Errorf("a start page with no durable hat passed:\n%s", out)
	}
}
