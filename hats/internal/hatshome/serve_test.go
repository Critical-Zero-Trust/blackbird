package hatshome

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startServe(t *testing.T, e *env, ctx context.Context) chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- e.s.Serve(ctx) }()
	return done
}

func waitDone(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return")
		return nil
	}
}

func stillServing(done chan error) bool {
	select {
	case <-done:
		return false
	case <-time.After(60 * time.Millisecond):
		return true
	}
}

// Control 9: stops after the idle time without an authenticated request.
func TestControl9_IdleStop(t *testing.T) {
	e := newEnv(t)
	e.login()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startServe(t, e, ctx)
	e.clock.waitTimer(t)

	e.clock.Advance(14*time.Minute + 59*time.Second)
	if !stillServing(done) {
		t.Fatal("stopped before the idle time")
	}
	e.clock.waitTimer(t)
	// An authenticated request restarts the idle time.
	if rr := e.call("POST", "/api/ping", "{}"); rr.Code != 204 {
		t.Fatalf("ping: %d", rr.Code)
	}
	e.clock.Advance(14 * time.Minute)
	if !stillServing(done) {
		t.Fatal("an authenticated request did not restart the idle time")
	}
	e.clock.waitTimer(t)

	// Requests that fail authentication do not count as activity.
	e.call("GET", "/api/state", nil, with(SessionHeader, "wrong"))
	e.call("GET", "/", nil)
	e.call("POST", "/api/session", map[string]string{"ticket": "wrong"})
	e.clock.Advance(59 * time.Second)
	if !stillServing(done) {
		t.Fatal("stopped one minute early")
	}
	e.clock.waitTimer(t)
	e.clock.Advance(2 * time.Second)
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if e.s.Reason() != "idle" {
		t.Errorf("reason %q", e.s.Reason())
	}
}

func TestControl9_UnauthenticatedTrafficDoesNotKeepServerAlive(t *testing.T) {
	e := newEnv(t)
	e.login()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startServe(t, e, ctx)
	for i := 0; i < 3; i++ {
		e.clock.waitTimer(t)
		e.call("GET", "/", nil)
		e.call("GET", "/api/state", nil, without(SessionHeader))
		e.call("POST", "/api/launch", map[string]string{"hat": "work"}, with("Origin", "http://evil.test"))
		e.clock.Advance(4 * time.Minute)
	}
	e.clock.waitTimer(t)
	e.clock.Advance(4 * time.Minute)
	waitDone(t, done)
	if e.s.Reason() != "idle" {
		t.Errorf("reason %q", e.s.Reason())
	}
}

func TestControl9_DefaultIdleIsFifteenMinutes(t *testing.T) {
	if DefaultIdle != 15*time.Minute || DefaultTicketTTL != 2*time.Minute {
		t.Errorf("defaults %v %v", DefaultIdle, DefaultTicketTTL)
	}
	e := newEnv(t)
	if e.s.idle != 15*time.Minute {
		t.Errorf("idle %v", e.s.idle)
	}
	e = newEnv(t, func(o *Options) { o.Idle = 3 * time.Minute })
	if e.s.idle != 3*time.Minute {
		t.Errorf("idle %v", e.s.idle)
	}
}

func TestServeStopsOnContext(t *testing.T) {
	e := newEnv(t)
	e.login()
	ctx, cancel := context.WithCancel(context.Background())
	done := startServe(t, e, ctx)
	e.clock.waitTimer(t)
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	if e.s.Reason() != "context" {
		t.Errorf("reason %q", e.s.Reason())
	}
}

// Control 7: timeouts on the http.Server, none of them long.
func TestControl7_HTTPServerTimeoutsSet(t *testing.T) {
	hs := newEnv(t).s.newHTTPServer()
	for name, d := range map[string]time.Duration{"ReadHeader": hs.ReadHeaderTimeout, "Read": hs.ReadTimeout, "Write": hs.WriteTimeout, "Idle": hs.IdleTimeout} {
		if d <= 0 || d > time.Minute {
			t.Errorf("%s timeout %v: must be set and at most a minute", name, d)
		}
	}
	if hs.ReadHeaderTimeout > 10*time.Second || hs.ReadTimeout > 30*time.Second {
		t.Errorf("read timeouts too long: %v %v", hs.ReadHeaderTimeout, hs.ReadTimeout)
	}
	// Cookies from another local port ride along on every request: the
	// header limit must not be small enough to make the page unloadable.
	if hs.MaxHeaderBytes < 1<<20 {
		t.Errorf("MaxHeaderBytes %d", hs.MaxHeaderBytes)
	}
	if hs.Handler == nil {
		t.Error("no handler")
	}
}

func TestLogsNeverHoldTicketOrKey(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.b.listErr = io.ErrUnexpectedEOF
	e.call("GET", "/api/state", nil)
	e.b.listErr = nil
	e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	ctx, cancel := context.WithCancel(context.Background())
	done := startServe(t, e, ctx)
	e.clock.waitTimer(t)
	cancel()
	waitDone(t, done)
	logs := e.allLogs()
	if logs == "" {
		t.Fatal("nothing logged")
	}
	if strings.Contains(logs, e.ticket) || strings.Contains(logs, e.key) {
		t.Errorf("secret in logs: %s", logs)
	}
}

// realClient dials the loopback address whatever the name in the URL, as Chrome
// does for a .localhost name.
func realClient(port string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+port)
	}}}
}

// Over real loopback sockets: the whole path, including Host, the ticket and the key.
func TestRealLoopbackEndToEnd(t *testing.T) {
	lns, err := Listen()
	if err != nil {
		t.Skipf("the sandbox does not allow a loopback listener: %v", err)
	}
	b := newFakeBackend()
	tk, _ := NewTicket()
	name, _ := NewName()
	s, err := New(Options{Listeners: lns, Name: name, Ticket: tk, Hat: "work", Backend: b, Idle: 400 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background()) }()

	port := strconv.Itoa(lns[0].Addr().(*net.TCPAddr).Port)
	base := strings.TrimSuffix(s.URL(), "/")
	c := realClient(port)
	do := func(method, path string, body string, hdr map[string]string) (int, http.Header, string) {
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, string(out)
	}
	jh := map[string]string{"Content-Type": "application/json", "Origin": base}

	if code, h, body := do("GET", "/", "", nil); code != 200 || h.Get("Content-Security-Policy") == "" || !strings.Contains(body, "<title>") {
		t.Fatalf("GET /: %d", code)
	}
	for _, host := range []string{"evil.test", "127.0.0.1:" + port, "localhost:" + port} {
		req, _ := http.NewRequest("GET", base+"/", nil)
		req.Host = host
		if resp, err := c.Do(req); err != nil || resp.StatusCode != 421 {
			t.Fatalf("Host %q over the wire: %v %v", host, err, resp)
		}
	}
	code, _, body := do("POST", "/api/session", `{"ticket":"`+tk+`"}`, jh)
	if code != 200 {
		t.Fatalf("exchange: %d %s", code, body)
	}
	var k struct{ Key string }
	_ = json.NewDecoder(bytes.NewReader([]byte(body))).Decode(&k)
	auth := map[string]string{SessionHeader: k.Key}
	if code, _, body := do("GET", "/api/state", "", auth); code != 200 || !strings.Contains(body, `"work"`) {
		t.Fatalf("state: %d %s", code, body)
	}
	jh[SessionHeader] = k.Key
	if code, _, _ := do("POST", "/api/launch", `{"hat":"work"}`, jh); code != 200 || len(b.launched) != 1 {
		t.Fatalf("launch: %d", code)
	}
	if code, _, _ := do("POST", "/api/session", `{"ticket":"`+tk+`"}`, jh); code != http.StatusGone {
		t.Fatalf("second exchange: %d", code)
	}
	if code, _, _ := do("GET", "/api/state", "", auth); code != 200 {
		t.Fatalf("the replay ended the session: %d", code)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	if s.Reason() != "idle" {
		t.Errorf("reason %q", s.Reason())
	}
	for _, l := range lns {
		if _, err := net.DialTimeout(l.Addr().Network(), l.Addr().String(), 200*time.Millisecond); err == nil {
			t.Errorf("%s is still open after Serve returned", l.Addr())
		}
	}
}

func TestRealLoopbackIdleStopWithRealClock(t *testing.T) {
	lns, err := Listen()
	if err != nil {
		t.Skipf("the sandbox does not allow a loopback listener: %v", err)
	}
	tk, _ := NewTicket()
	name, _ := NewName()
	s, err := New(Options{Listeners: lns, Name: name, Ticket: tk, Hat: "work", Backend: newFakeBackend(), Idle: 150 * time.Millisecond, TicketTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background()) }()
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	if s.Reason() != "idle" {
		t.Errorf("reason %q", s.Reason())
	}
}
