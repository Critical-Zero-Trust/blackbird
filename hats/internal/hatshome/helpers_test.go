package hatshome

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- fake backend ---------------------------------------------------------

type fakeBackend struct {
	mu       sync.Mutex
	st       State
	rev      int
	launched []string
	calls    []string

	listErr, launchErr, addErr, editErr, defErr, spErr error
}

func newFakeBackend() *fakeBackend {
	b := &fakeBackend{}
	b.st = State{
		DefaultHat: "work",
		StartPage:  "browser",
		Hats: []Hat{
			{Name: "work", Label: "Work", Color: "#1f7a3a", Class: "durable"},
			{Name: "personal", Label: "Personal", Color: "40,90,200", Class: "durable"},
			{Name: "untrusted", Label: "Untrusted pages", Color: "#cc2929", Class: "throwaway"},
		},
	}
	b.bump()
	return b
}

func (b *fakeBackend) bump() { b.rev++; b.st.Revision = fmt.Sprintf("rev%d", b.rev) }

func (b *fakeBackend) snapshot() State {
	s := b.st
	s.Hats = append([]Hat(nil), b.st.Hats...)
	return s
}

func (b *fakeBackend) List() (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "List")
	if b.listErr != nil {
		return State{}, b.listErr
	}
	return b.snapshot(), nil
}

func (b *fakeBackend) Launch(ctx context.Context, hat string) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "Launch:"+hat)
	if b.launchErr != nil {
		return nil, b.launchErr
	}
	b.launched = append(b.launched, hat)
	return nil, nil
}

func (b *fakeBackend) check(rev string) error {
	if rev != b.st.Revision {
		return NewError(ErrStale, "The file changed since this page read it.")
	}
	return nil
}

func (b *fakeBackend) find(name string) int {
	for i, h := range b.st.Hats {
		if h.Name == name {
			return i
		}
	}
	return -1
}

func (b *fakeBackend) Add(rev string, h NewHat) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "Add:"+h.Name)
	if b.addErr != nil {
		return State{}, b.addErr
	}
	if err := b.check(rev); err != nil {
		return State{}, err
	}
	b.st.Hats = append(b.st.Hats, Hat(h))
	b.bump()
	return b.snapshot(), nil
}

func (b *fakeBackend) Edit(rev, hat string, label, color *string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "Edit:"+hat)
	if b.editErr != nil {
		return State{}, b.editErr
	}
	if err := b.check(rev); err != nil {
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
	return b.snapshot(), nil
}

func (b *fakeBackend) SetDefault(rev, hat string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "SetDefault:"+hat)
	if b.defErr != nil {
		return State{}, b.defErr
	}
	if err := b.check(rev); err != nil {
		return State{}, err
	}
	if b.find(hat) < 0 {
		return State{}, NewError(ErrUnknownHat, "There is no hat called "+hat+".")
	}
	b.st.DefaultHat = hat
	b.bump()
	return b.snapshot(), nil
}

func (b *fakeBackend) SetStartPage(rev, value string) (State, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "SetStartPage:"+value)
	if b.spErr != nil {
		return State{}, b.spErr
	}
	if err := b.check(rev); err != nil {
		return State{}, err
	}
	b.st.StartPage = value
	b.bump()
	return b.snapshot(), nil
}

func (b *fakeBackend) callList() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

func (b *fakeBackend) mutations() int {
	n := 0
	for _, c := range b.callList() {
		if !strings.HasPrefix(c, "List") {
			n++
		}
	}
	return n
}

// ---- fake clock -----------------------------------------------------------

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []*fakeWaiter
}

type fakeWaiter struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := &fakeWaiter{at: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.waiters = append(c.waiters, w)
	return w.ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var keep []*fakeWaiter
	var fire []*fakeWaiter
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			fire = append(fire, w)
		} else {
			keep = append(keep, w)
		}
	}
	c.waiters = keep
	now := c.now
	c.mu.Unlock()
	for _, w := range fire {
		w.ch <- now
	}
}

// jump moves the clock without firing any timer, as a sleeping Mac does.
func (c *fakeClock) jump(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// waitTimer waits until at least one timer is registered.
func (c *fakeClock) waitTimer(t *testing.T) {
	t.Helper()
	for i := 0; i < 400; i++ {
		c.mu.Lock()
		n := len(c.waiters)
		c.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no timer was registered")
}

// ---- in-memory listener ---------------------------------------------------

// stubListener is an in-memory listener that claims to be bound to a loopback
// address, so that nothing in these tests needs a real socket.
type stubListener struct {
	addr   net.Addr
	closed chan struct{}
	once   sync.Once
}

func newStubListener(port int) *stubListener {
	return &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}, closed: make(chan struct{})}
}

func newStubListener6(port int) *stubListener {
	return &stubListener{addr: &net.TCPAddr{IP: net.IPv6loopback, Port: port}, closed: make(chan struct{})}
}

const testName = "h-0123456789abcdef0123456789abcdef"

func (l *stubListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}
func (l *stubListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *stubListener) Addr() net.Addr { return l.addr }

// ---- test environment -----------------------------------------------------

type env struct {
	t      *testing.T
	s      *Server
	h      http.Handler
	b      *fakeBackend
	clock  *fakeClock
	ticket string
	key    string
	host   string
	origin string

	logMu sync.Mutex
	logs  []string
}

const testPort = 40123

func newEnv(t *testing.T, mod ...func(*Options)) *env {
	t.Helper()
	e := &env{t: t, b: newFakeBackend(), clock: newFakeClock()}
	tk, err := NewTicket()
	if err != nil {
		t.Fatal(err)
	}
	e.ticket = tk
	o := Options{
		Listeners: []net.Listener{newStubListener(testPort), newStubListener6(testPort)},
		Name:      testName,
		Ticket:    tk,
		Hat:       "work",
		Backend:   e.b,
		Clock:     e.clock,
		Log: func(m string) {
			e.logMu.Lock()
			e.logs = append(e.logs, m)
			e.logMu.Unlock()
		},
	}
	for _, m := range mod {
		m(&o)
	}
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	e.s, e.h = s, s.Handler()
	e.host = fmt.Sprintf("%s.localhost:%d", testName, testPort)
	e.origin = "http://" + e.host
	return e
}

func (e *env) allLogs() string {
	e.logMu.Lock()
	defer e.logMu.Unlock()
	return strings.Join(e.logs, "\n")
}

// call sends a request as the page would, then applies mods so a test can break
// exactly one thing.
func (e *env) call(method, path string, body any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(v)
	case []byte:
		rd = bytes.NewReader(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Host = e.host
	if strings.HasPrefix(path, "/api/") {
		if method == http.MethodPost {
			r.Header.Set("Origin", e.origin)
			r.Header.Set("Content-Type", "application/json")
		}
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if e.key != "" && path != "/api/session" {
			r.Header.Set(SessionHeader, e.key)
		}
	}
	for _, m := range mods {
		m(r)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, r)
	return rr
}

func (e *env) login() {
	e.t.Helper()
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != 200 {
		e.t.Fatalf("login: %d %s", rr.Code, rr.Body)
	}
	var out struct{ Key string }
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || out.Key == "" {
		e.t.Fatalf("login body: %v %s", err, rr.Body)
	}
	e.key = out.Key
}

func (e *env) state() State {
	e.t.Helper()
	rr := e.call("GET", "/api/state", nil)
	if rr.Code != 200 {
		e.t.Fatalf("state: %d %s", rr.Code, rr.Body)
	}
	var st State
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		e.t.Fatal(err)
	}
	return st
}

func decodeErr(t *testing.T, rr *httptest.ResponseRecorder) errBody {
	t.Helper()
	var eb errBody
	if err := json.Unmarshal(rr.Body.Bytes(), &eb); err != nil {
		t.Fatalf("not an error body: %v: %q", err, rr.Body.String())
	}
	return eb
}

func without(h string) func(*http.Request) { return func(r *http.Request) { r.Header.Del(h) } }
func with(h, v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(h, v) } }

var wantHeaders = map[string]string{
	"Content-Security-Policy":      "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":       "nosniff",
	"Referrer-Policy":              "no-referrer",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
	"Origin-Agent-Cluster":         "?1",
	"Cache-Control":                "no-store",
}

// assertHeaders checks control 6 on one answer and that nothing CORS-like or
// cookie-like was sent (controls 4 and 5).
func assertHeaders(t *testing.T, what string, rr *httptest.ResponseRecorder) {
	t.Helper()
	for k, v := range wantHeaders {
		if got := rr.Header().Get(k); got != v {
			t.Errorf("%s: header %s = %q, want %q", what, k, got, v)
		}
	}
	for k := range rr.Header() {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Errorf("%s: CORS header %s sent", what, k)
		}
	}
	if rr.Header().Get("Set-Cookie") != "" {
		t.Errorf("%s: a cookie was set", what)
	}
}

func mustContain(t *testing.T, s, sub string) {
	t.Helper()
	if !strings.Contains(s, sub) {
		t.Errorf("%q does not contain %q", s, sub)
	}
}

func isErr(err error, kind error) bool { return errors.Is(err, kind) }

type httptestRR = httptest.ResponseRecorder

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func httptestNewRequest(method, target string) *http.Request {
	return httptest.NewRequest(method, target, nil)
}

func serve(e *env, r *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, r)
	return rr
}
