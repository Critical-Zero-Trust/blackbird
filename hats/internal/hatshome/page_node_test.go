package hatshome

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run the real web/app.js, unchanged, in node against a minimal
// fake DOM (testdata/pagecheck.js) and the real server over loopback. They are
// skipped, with a message, where node is not installed. They are a second layer
// over the source checks in page_test.go: they catch a page that stops removing
// the ticket, stops pinging, puts the key somewhere it should not be, and so on.

func findNode() string {
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/node", "/usr/local/bin/node", "/usr/bin/node"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// demoBackend is the in-memory configuration the page script is exercised with.
type demoBackend struct {
	mu  sync.Mutex
	rev int
	st  State
}

func newDemoBackend() *demoBackend {
	b := &demoBackend{st: State{DefaultHat: "work", StartPage: "browser", Hats: []Hat{
		{Name: "work", Label: "Work", Color: "#1f7a3a", Class: "durable"},
		{Name: "personal", Label: "Personal", Color: "40,90,200", Class: "durable"},
		{Name: "untrusted", Label: "Untrusted pages", Color: "#cc2929", Class: "throwaway"},
		{Name: "xss", Label: "<script>alert('label ran as code')</script><img src=x onerror=alert(1)>", Color: "#e0a020", Class: "durable"},
		{Name: "broken", Label: "Launch refused (demo)", Color: "#888888", Class: "durable"},
		{Name: "nochrome", Label: "Launch error (demo)", Color: "#aa44aa", Class: "durable"},
	}}}
	b.bump()
	return b
}

func (b *demoBackend) bump() { b.rev++; b.st.Revision = fmt.Sprintf("rev-%d", b.rev) }
func (b *demoBackend) snap() State {
	s := b.st
	s.Hats = append([]Hat(nil), b.st.Hats...)
	return s
}
func (b *demoBackend) find(n string) int {
	for i, h := range b.st.Hats {
		if h.Name == n {
			return i
		}
	}
	return -1
}
func (b *demoBackend) chk(rev string) error {
	if rev != b.st.Revision {
		return NewError(ErrStale, "The configuration file was changed by someone else. The page has reloaded it; check your entries and save again.")
	}
	return nil
}
func (b *demoBackend) List() (State, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.snap(), nil }
func (b *demoBackend) Launch(ctx context.Context, hat string) ([]string, error) {
	switch hat {
	case "broken":
		return nil, NewError(ErrRefused, "Chrome is already running with this hat's folder, so it cannot be started again.")
	case "nochrome":
		return nil, fmt.Errorf("fork/exec Chrome: no such file or directory")
	case "personal":
		return []string{"Kept-hat notice one <b>not markup</b>.", "Kept-hat notice two."}, nil
	}
	return nil, nil
}
func (b *demoBackend) Add(rev string, h NewHat) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.chk(rev); err != nil {
		return State{}, err
	}
	if b.find(h.Name) >= 0 {
		return State{}, NewError(ErrInvalid, "A hat called "+h.Name+" exists already.")
	}
	if strings.ToLower(h.Name) != h.Name || strings.ContainsAny(h.Name, " /") {
		return State{}, NewError(ErrInvalid, "A hat name uses lowercase letters, digits, - and _.")
	}
	b.st.Hats = append(b.st.Hats, Hat(h))
	b.bump()
	return b.snap(), nil
}
func (b *demoBackend) Edit(rev, hat string, label, color *string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.chk(rev); err != nil {
		return State{}, err
	}
	i := b.find(hat)
	if i < 0 {
		return State{}, NewError(ErrUnknownHat, "There is no hat called "+hat+".")
	}
	if label != nil {
		b.st.Hats[i].Label = *label
	}
	if color != nil {
		b.st.Hats[i].Color = *color
	}
	b.bump()
	return b.snap(), nil
}
func (b *demoBackend) SetDefault(rev, hat string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.chk(rev); err != nil {
		return State{}, err
	}
	i := b.find(hat)
	if i < 0 {
		return State{}, NewError(ErrUnknownHat, "There is no hat called "+hat+".")
	}
	if b.st.Hats[i].Class != "durable" {
		return State{}, NewError(ErrRefused, "The default hat must be a durable hat.")
	}
	b.st.DefaultHat = hat
	b.bump()
	return b.snap(), nil
}
func (b *demoBackend) SetStartPage(rev, v string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.chk(rev); err != nil {
		return State{}, err
	}
	b.st.StartPage = v
	b.bump()
	return b.snap(), nil
}
func (b *demoBackend) touch() {
	b.mu.Lock()
	b.st.Hats[0].Label = "Work (changed elsewhere)"
	b.bump()
	b.mu.Unlock()
}

// nodeDecision says what a test does when node is not installed: it skips, except
// where the variable CI or HATS_REQUIRE_NODE is set (a release check), where it fails.
func nodeDecision(node string, getenv func(string) string) string {
	if node != "" {
		return "run"
	}
	if getenv("CI") != "" || getenv("HATS_REQUIRE_NODE") != "" {
		return "fail"
	}
	return "skip"
}

func runPage(t *testing.T, scenario string) {
	t.Helper()
	node := findNode()
	switch nodeDecision(node, os.Getenv) {
	case "fail":
		t.Fatal("node is not installed, and CI or HATS_REQUIRE_NODE is set: the page script must be tested in the release gate")
	case "skip":
		t.Skip("node is not installed: the page script is checked only by the source tests in page_test.go")
	}
	lns, err := Listen()
	if err != nil {
		t.Skipf("the sandbox does not allow a loopback listener: %v", err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	tk, _ := NewTicket()
	name, _ := NewName()
	port, _ := Port(lns)
	opener, err := WriteOpener(Address(name, port, tk))
	if err != nil {
		t.Fatal(err)
	}
	be := newDemoBackend()
	s, err := New(Options{Listeners: lns, Name: name, Ticket: tk, Hat: "work", Backend: be, OpenerPath: opener, Idle: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan struct{})
	go func() { _ = s.Serve(ctx); close(served) }()

	cl, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no control listener: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/touch", func(w http.ResponseWriter, r *http.Request) { be.touch(); fmt.Fprint(w, "ok") })
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-served
		fmt.Fprint(w, "stopped")
	})
	mux.HandleFunc("/opener", func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(opener); err == nil {
			fmt.Fprint(w, "yes")
		} else {
			fmt.Fprint(w, "no")
		}
	})
	cs := &http.Server{Handler: mux}
	go cs.Serve(cl)
	defer cs.Close()

	web, _ := filepath.Abs("web")
	script, _ := filepath.Abs(filepath.Join("testdata", "pagecheck.js"))
	cmd := exec.Command(node, script, scenario)
	cmd.Env = append(os.Environ(),
		"HATS_PORT="+strconv.Itoa(port), "HATS_HOST="+name+".localhost", "HATS_TICKET="+tk, "HATS_OPENER="+opener,
		"HATS_CONTROL=http://"+cl.Addr().String(), "HATS_WEB="+web)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Skipf("node cannot be started here: %v", err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the page script failed: %v\n%s", err, out.String())
		}
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("the page script timed out\n%s", out.String())
	}
	if !strings.Contains(out.String(), "ALL OK") || strings.Contains(out.String(), "FAIL ") {
		t.Fatalf("page script output:\n%s", out.String())
	}
	t.Logf("%d checks passed", strings.Count(out.String(), "\nok ")+1)
}

func TestPageScriptInNode_NormalUse(t *testing.T)               { runPage(t, "main") }
func TestPageScriptInNode_TicketUsedByAnother(t *testing.T)     { runPage(t, "usedticket") }
func TestPageScriptInNode_NoLinkAndReload(t *testing.T)         { runPage(t, "nolink") }
func TestPageScriptInNode_SecondLaunchIsNotSilent(t *testing.T) { runPage(t, "busy") }
func TestPageScriptInNode_LabelLimit(t *testing.T)              { runPage(t, "label") }
