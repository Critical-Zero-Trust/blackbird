package hatshome

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// ---- the connection limit never locks the page out ------------------------

type pipeLn struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newPipeLn() *pipeLn { return &pipeLn{ch: make(chan net.Conn, 1024), done: make(chan struct{})} }
func (p *pipeLn) Accept() (net.Conn, error) {
	select {
	case c := <-p.ch:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}
func (p *pipeLn) Close() error   { p.once.Do(func() { close(p.done) }); return nil }
func (p *pipeLn) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }
func (p *pipeLn) put() net.Conn {
	a, b := net.Pipe()
	p.ch <- a
	return b // the client end
}

func acceptWithin(t *testing.T, l net.Listener, d time.Duration) net.Conn {
	t.Helper()
	got := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			c = nil
		}
		got <- c
	}()
	select {
	case c := <-got:
		return c
	case <-time.After(d):
		t.Fatal("Accept waited")
		return nil
	}
}

func isClosed(c net.Conn) bool {
	c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	_, err := c.Read(make([]byte, 1))
	return err != nil && !isTimeout(err)
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

func TestN1_FullTrackerClosesTheOldestUnauthenticatedConnection(t *testing.T) {
	tr := &connTracker{max: 4}
	src := newPipeLn()
	ll := &limitListener{Listener: src, t: tr}
	var server []net.Conn
	var client []net.Conn
	for i := 0; i < 4; i++ {
		client = append(client, src.put())
		server = append(server, acceptWithin(t, ll, time.Second))
	}
	server[1].(*trackedConn).authed.Store(true) // the oldest is #0, #1 is a session
	client = append(client, src.put())
	server = append(server, acceptWithin(t, ll, time.Second)) // must not wait
	if n := tr.count(); n != 4 {
		t.Fatalf("%d open, want 4", n)
	}
	if !isClosed(client[0]) {
		t.Error("the oldest unauthenticated connection was kept")
	}
	if isClosed(client[1]) {
		t.Error("an authenticated connection was closed")
	}
	// Another one: the next oldest unauthenticated (#2) goes, not #1.
	client = append(client, src.put())
	acceptWithin(t, ll, time.Second)
	if !isClosed(client[2]) || isClosed(client[1]) {
		t.Error("wrong victim")
	}
}

func TestN1_NewConnectionRefusedOnlyWhenEveryOpenOneIsAuthenticated(t *testing.T) {
	tr := &connTracker{max: 2}
	src := newPipeLn()
	ll := &limitListener{Listener: src, t: tr}
	var clients []net.Conn
	for i := 0; i < 2; i++ {
		clients = append(clients, src.put())
		acceptWithin(t, ll, time.Second).(*trackedConn).authed.Store(true)
	}
	refused := src.put()
	go func() { l, _ := ll.Accept(); _ = l }() // loops past the refused connection, waits for the next one
	time.Sleep(80 * time.Millisecond)
	if !isClosed(refused) {
		t.Error("a connection beyond the limit with every slot authenticated was kept")
	}
	if tr.count() > 2 {
		t.Errorf("%d open", tr.count())
	}
}

func TestN1_SharedAcrossListenersAndAcceptReturnsOnClose(t *testing.T) {
	tr := &connTracker{max: 3}
	a, b := newPipeLn(), newPipeLn()
	la, lb := &limitListener{Listener: a, t: tr}, &limitListener{Listener: b, t: tr}
	var ca []net.Conn
	for i := 0; i < 3; i++ {
		ca = append(ca, a.put())
		acceptWithin(t, la, time.Second)
	}
	cb := b.put()
	acceptWithin(t, lb, time.Second)
	if tr.count() != 3 {
		t.Fatalf("%d open: the limit is not shared by both addresses", tr.count())
	}
	if !isClosed(ca[0]) || isClosed(cb) {
		t.Error("the other address's oldest connection was not the victim")
	}
	done := make(chan error, 1)
	go func() { _, err := la.Accept(); done <- err }()
	time.Sleep(30 * time.Millisecond)
	a.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(time.Second):
		t.Fatal("Accept did not return when the listener closed")
	}
}

func TestN1_CloseTwiceFreesOneSlot(t *testing.T) {
	tr := &connTracker{max: 5}
	src := newPipeLn()
	ll := &limitListener{Listener: src, t: tr}
	var cs []net.Conn
	for i := 0; i < 3; i++ {
		src.put()
		cs = append(cs, acceptWithin(t, ll, time.Second))
	}
	cs[0].Close()
	cs[0].Close()
	if tr.count() != 2 {
		t.Errorf("%d open after closing one twice", tr.count())
	}
}

func TestN1_AnswersCloseTheirConnectionUnlessTheKeyIsShown(t *testing.T) {
	e := newEnv(t)
	closes := func(rr interface{ Header() http.Header }) bool { return rr.Header().Get("Connection") == "close" }
	for name, rr := range map[string]interface{ Header() http.Header }{
		"static":     e.call("GET", "/", nil),
		"421":        e.call("GET", "/", nil, func(r *http.Request) { r.Host = "evil.test" }),
		"404":        e.call("GET", "/nothing", nil),
		"401":        e.call("GET", "/api/state", nil),
		"403":        e.call("POST", "/api/ping", "{}", with("Origin", "null")),
		"bad ticket": e.call("POST", "/api/session", map[string]string{"ticket": "x"}),
	} {
		if !closes(rr) {
			t.Errorf("%s: the connection is kept open", name)
		}
	}
	e.login()
	for name, rr := range map[string]interface{ Header() http.Header }{
		"state": e.call("GET", "/api/state", nil),
		"ping":  e.call("POST", "/api/ping", "{}"),
	} {
		if closes(rr) {
			t.Errorf("%s with a valid key: the connection is closed", name)
		}
	}
	// The exchange itself does not close the connection that now holds a key.
	e2 := newEnv(t)
	if rr := e2.call("POST", "/api/session", map[string]string{"ticket": e2.ticket}); rr.Code != 200 || rr.Header().Get("Connection") == "close" {
		t.Errorf("exchange: %d %q", rr.Code, rr.Header().Get("Connection"))
	}
}

// halfSend opens a connection and sends the start of a request that never ends.
func halfSend(t *testing.T, network, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\nX-Slow: ")
	return c
}

// All slots on both addresses held by idle and half-sent connections: the page
// still gets in, and the server still stops quickly.
func TestN1_RealLoopbackFullServerStillServesAndStops(t *testing.T) {
	lns, err := Listen()
	if err != nil {
		t.Skipf("the sandbox does not allow a loopback listener: %v", err)
	}
	b := newFakeBackend()
	tk, _ := NewTicket()
	name, _ := NewName()
	const max = 16
	s, err := New(Options{Listeners: lns, Name: name, Ticket: tk, Hat: "work", Backend: b, MaxConns: max})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()

	port := strconv.Itoa(lns[0].Addr().(*net.TCPAddr).Port)
	var held []net.Conn
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	for i := 0; i < 3*max; i++ {
		for _, l := range lns {
			network := "tcp4"
			if l.Addr().(*net.TCPAddr).IP.To4() == nil {
				network = "tcp6"
			}
			a := l.Addr().String()
			if i%2 == 0 {
				c, err := net.Dial(network, a)
				if err != nil {
					t.Fatal(err)
				}
				held = append(held, c) // idle: nothing sent
			} else {
				held = append(held, halfSend(t, network, a))
			}
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := s.tracker.count(); n > max {
		t.Fatalf("%d connections open, limit %d", n, max)
	}

	c := realClient(port)
	base := strings.TrimSuffix(s.URL(), "/")
	do := func(method, path, body string, hdr map[string]string) (int, string) {
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		c.Timeout = 3 * time.Second
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s with the server full: %v", method, path, err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	if code, _ := do("GET", "/", "", nil); code != 200 {
		t.Fatalf("page load: %d", code)
	}
	jh := map[string]string{"Content-Type": "application/json", "Origin": base}
	code, body := do("POST", "/api/session", `{"ticket":"`+tk+`"}`, jh)
	if code != 200 {
		t.Fatalf("exchange: %d %s", code, body)
	}
	key := regexp.MustCompile(`"key":"([^"]+)"`).FindStringSubmatch(body)[1]
	auth := map[string]string{SessionHeader: key}
	if code, _ := do("GET", "/api/state", "", auth); code != 200 {
		t.Fatalf("state: %d", code)
	}
	// More junk after the login: the session's connection must survive it, and the next request must work.
	for i := 0; i < 2*max; i++ {
		c2, err := net.Dial("tcp4", lns[0].Addr().String())
		if err == nil {
			held = append(held, c2)
		}
	}
	if code, _ := do("GET", "/api/state", "", auth); code != 200 {
		t.Fatalf("state after more junk: %d", code)
	}
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop with every slot held")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the stop took %v, want about 2 s at most", d)
	}
}

// ---- no key and no request after a stop --------------------------------

func TestN3_NoKeyIsMadeOnceAStopIsAsked(t *testing.T) {
	e := newEnv(t)
	e.s.requestStop("test")
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != http.StatusGone {
		t.Errorf("exchange after a stop: %d", rr.Code)
	}
	e.s.mu.Lock()
	k := e.s.key
	e.s.mu.Unlock()
	if k != "" {
		t.Error("a key exists after a stop")
	}
}

func TestN3_ExchangeRacingAStopNeverLeavesALiveKey(t *testing.T) {
	for i := 0; i < 400; i++ {
		e := newEnv(t)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
		}()
		go func() {
			defer wg.Done()
			e.s.requestStop("race")
		}()
		wg.Wait()
		e.s.mu.Lock()
		k, st := e.s.key, e.s.stopped
		e.s.mu.Unlock()
		if !st || k != "" {
			t.Fatalf("round %d: stopped=%v, key alive=%v", i, st, k != "")
		}
	}
}

type hookBackend struct {
	*fakeBackend
	onList func()
}

func (h *hookBackend) List() (State, error) {
	if h.onList != nil {
		h.onList()
	}
	return h.fakeBackend.List()
}

func TestN4_NoRequestStartsAfterAStop(t *testing.T) {
	e := newEnv(t)
	e.login()
	// The stop arrives while the launch request is checking the hat list.
	hb := &hookBackend{fakeBackend: e.b}
	e.s.backend = hb
	hb.onList = func() { e.s.requestStop("during") }
	rr := e.call("POST", "/api/launch", map[string]string{"hat": "work"})
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("launch after a stop: %d", rr.Code)
	}
	for _, c := range e.b.callList() {
		if strings.HasPrefix(c, "Launch") {
			t.Error("Launch started after the stop")
		}
	}
	// And for each write: the stop comes while the body is still arriving.
	for _, c := range []struct {
		path string
		body string
	}{
		{"/api/hats", `{"revision":"%s","name":"x","label":"","color":"#000000","class":"durable"}`},
		{"/api/hats/edit", `{"revision":"%s","hat":"work","label":"W"}`},
		{"/api/default", `{"revision":"%s","hat":"work"}`},
		{"/api/startpage", `{"revision":"%s","value":"hats"}`},
	} {
		e2 := newEnv(t)
		e2.login()
		rv := e2.state().Revision
		sb := &stopBody{r: strings.NewReader(fmt.Sprintf(c.body, rv)), fn: func() { e2.s.requestStop("during") }}
		rr := e2.call("POST", c.path, nil, func(r *http.Request) { r.Body = io.NopCloser(sb); r.ContentLength = -1 })
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("%s after a stop: %d", c.path, rr.Code)
		}
		if e2.b.mutations() != 0 {
			t.Errorf("%s: a change started after the stop: %v", c.path, e2.b.callList())
		}
	}
}

// stopBody calls fn when the body has been read to its end.
type stopBody struct {
	r  io.Reader
	fn func()
}

func (s *stopBody) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err == io.EOF {
		s.fn()
	}
	return n, err
}

// ---- old opener folders ------------------------------------------------------

func TestN5_CleanOpenersRemovesOnlyOldOwnedRealFoldersWithOnlyTheOpener(t *testing.T) {
	tmp := t.TempDir()
	uid := os.Getuid()
	now := time.Now()
	old := now.Add(-30 * time.Minute)
	mk := func(name string, files map[string]string, mtime time.Time) string {
		d := filepath.Join(tmp, name)
		os.Mkdir(d, 0o700)
		for f, c := range files {
			os.WriteFile(filepath.Join(d, f), []byte(c), 0o600)
		}
		os.Chtimes(d, mtime, mtime)
		return d
	}
	dOld := mk("bbhats-123456", map[string]string{"open.html": "x"}, old)
	dOldEmpty := mk("bbhats-777", nil, old)
	dNew := mk("bbhats-222", map[string]string{"open.html": "x"}, now.Add(-time.Minute))
	dExtra := mk("bbhats-333", map[string]string{"open.html": "x", "zzz.txt": "y"}, old)
	dOther := mk("bbhats-444", map[string]string{"other.html": "x"}, old)
	dName := mk("bbhats-abc", map[string]string{"open.html": "x"}, old)
	dName2 := mk("bbhatsX-555", map[string]string{"open.html": "x"}, old)
	dName3 := mk("xbbhats-666", map[string]string{"open.html": "x"}, old)
	// A link named like a folder must survive, and so must what it points at.
	target := mk("target-dir", map[string]string{"open.html": "x"}, old)
	link := filepath.Join(tmp, "bbhats-888")
	os.Symlink(target, link)
	// An opener that is itself a link.
	dLinked := mk("bbhats-999", nil, old)
	secret := filepath.Join(tmp, "secret.txt")
	os.WriteFile(secret, []byte("s"), 0o600)
	os.Symlink(secret, filepath.Join(dLinked, "open.html"))
	os.Chtimes(dLinked, old, old)
	file := filepath.Join(tmp, "bbhats-1010")
	os.WriteFile(file, []byte("x"), 0o600)
	os.Chtimes(file, old, old)

	cleanOpeners(tmp, uid+1, now, 10*time.Minute) // someone else's uid: nothing goes
	for _, d := range []string{dOld, dOldEmpty} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("a folder of another owner was removed: %s", d)
		}
	}
	cleanOpeners(tmp, uid, now, 10*time.Minute)
	for _, d := range []string{dOld, dOldEmpty} {
		if _, err := os.Lstat(d); err == nil {
			t.Errorf("%s was not removed", d)
		}
	}
	if _, err := os.Stat(filepath.Join(dExtra, "open.html")); err != nil {
		t.Error("the opener in a folder with other files was removed")
	}
	for name, d := range map[string]string{"new": dNew, "extra file": dExtra, "other file": dOther, "letters": dName, "suffix": dName2, "prefix": dName3, "link target": target, "link": link, "linked opener": dLinked, "plain file": file, "secret": secret} {
		if _, err := os.Lstat(d); err != nil {
			t.Errorf("%s: %s was removed", name, d)
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != "s" {
		t.Error("the target of a linked opener was changed")
	}
}

func TestN5_WriteOpenerCleansUp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	d := filepath.Join(tmp, "bbhats-31337")
	os.Mkdir(d, 0o700)
	os.WriteFile(filepath.Join(d, "open.html"), []byte("old"), 0o600)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(d, old, old)
	young := filepath.Join(tmp, "bbhats-31338")
	os.Mkdir(young, 0o700)
	os.WriteFile(filepath.Join(young, "open.html"), []byte("young"), 0o600)
	ty := time.Now().Add(-2 * time.Minute)
	os.Chtimes(young, ty, ty)
	if openerMaxAge != 10*time.Minute {
		t.Errorf("openerMaxAge %v", openerMaxAge)
	}
	p, err := WriteOpener("http://example.invalid/#x")
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveOpener(p)
	if _, err := os.Stat(d); err == nil {
		t.Error("the old folder was not removed at start")
	}
	if _, err := os.Stat(young); err != nil {
		t.Error("a folder two minutes old was removed")
	}
	if !exists(p) {
		t.Error("the new opener is missing")
	}
}

// ---- a plain error --------------------------------------------------------------

func TestN7_ListenGivesAPlainErrorAfterTheRetries(t *testing.T) {
	lf := func(network, address string) (net.Listener, error) {
		if network == "tcp4" {
			return &fakeLn{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50300}}, nil
		}
		return nil, &net.OpError{Op: "listen", Net: "tcp6", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
	}
	_, err := listenWith(lf)
	if err == nil {
		t.Fatal("no error")
	}
	m := err.Error()
	for _, bad := range []string{"bind", "listen", "address already in use", "EADDRINUSE", "tcp6", "["} {
		if strings.Contains(m, bad) {
			t.Errorf("the error holds %q: %s", bad, m)
		}
	}
	for _, want := range []string{"no port was free", "run the command again"} {
		if !strings.Contains(m, want) {
			t.Errorf("the error lacks %q: %s", want, m)
		}
	}
}

// ---- 300 characters, whole characters, ellipsis included ----------------------------

func TestN8_SentencesAreAtMost300CharactersWholeCharacters(t *testing.T) {
	for name, in := range map[string]string{
		"ascii":      strings.Repeat("word ", 200),
		"multibyte":  strings.Repeat("é作", 400),
		"combining":  strings.Repeat("é", 400),
		"combining2": "x" + strings.Repeat("e"+string(rune(0x301)), 400),
		"exact 300":  spaced(300),
		"exact 301":  spaced(301),
		"emoji-like": strings.Repeat("\U0001F600", 500),
	} {
		got := sentence(in)
		if n := utf8.RuneCountInString(got); n > 300 {
			t.Errorf("%s: %d characters", name, n)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: invalid UTF-8", name)
		}
		if len([]rune(in)) > 300 && !strings.HasSuffix(got, "...") {
			t.Errorf("%s: no ellipsis", name)
		}
		if rs, orig := []rune(strings.TrimSuffix(got, "...")), []rune(in); len(orig) > 300 && len(rs) < len(orig) && unicode.Is(unicode.M, orig[len(rs)]) {
			t.Errorf("%s: the cut separates a character from its combining mark", name)
		}
	}
	if got := sentence(spaced(300)); got != spaced(300) {
		t.Error("a 300-character sentence was cut")
	}
	if got := sentence(spaced(301)); utf8.RuneCountInString(got) != 300 || !strings.HasSuffix(got, "...") {
		t.Errorf("301 characters gave %d: %q", utf8.RuneCountInString(got), got[len(got)-5:])
	}
	// The whole launch message, prefix included, is at most 300.
	e := newEnv(t)
	e.login()
	for _, in := range []string{strings.Repeat("long ", 200), strings.Repeat("作", 500)} {
		e.b.launchErr = fmt.Errorf("%s", in)
		rr := e.call("POST", "/api/launch", map[string]string{"hat": "work"})
		if m := decodeErr(t, rr).Error; utf8.RuneCountInString(m) > 300 {
			t.Errorf("launch message of %d characters", utf8.RuneCountInString(m))
		}
		e.b.launchErr = NewError(errPlain, in)
		rr = e.call("POST", "/api/launch", map[string]string{"hat": "work"})
		if m := decodeErr(t, rr).Error; utf8.RuneCountInString(m) > 300 {
			t.Errorf("launch (kind) message of %d characters", utf8.RuneCountInString(m))
		}
	}
}

// ---- the sleep check and the secrets, without a browser ---------------------------

func TestN2_ExceededUsesBothClocks(t *testing.T) {
	const lim = 15 * time.Minute
	cases := []struct {
		name          string
		running, wall time.Duration
		want          bool
	}{
		{"nothing passed", time.Second, time.Second, false},
		{"running clock passed", 16 * time.Minute, time.Minute, true},
		// A sleep: the running clock stood still, the wall clock went on.
		{"slept eight hours", time.Second, 8 * time.Hour, true},
		{"clock set back a day", time.Second, -24 * time.Hour, true},
		{"small correction", time.Second, -time.Minute, false},
		{"just under", 14*time.Minute + 59*time.Second, 14*time.Minute + 59*time.Second, false},
		{"exactly the limit", lim, lim, true},
	}
	for _, c := range cases {
		if got := exceededDeltas(c.running, c.wall, lim); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestN2_ExceededFeedsBothReadings(t *testing.T) {
	src, _ := os.ReadFile("server.go")
	m := regexp.MustCompile(`(?s)func exceeded\(now, base time\.Time, limit time\.Duration\) bool \{(.*?)\n\}`).FindStringSubmatch(string(src))
	if m == nil {
		t.Fatal("exceeded not found")
	}
	body := m[1]
	if !strings.Contains(body, "now.Sub(base)") || !strings.Contains(body, "now.Round(0).Sub(base.Round(0))") || !strings.Contains(body, "exceededDeltas(") {
		t.Errorf("exceeded does not pass the running and the wall reading: %s", body)
	}
	// A real clock reading carries a running-clock part; Round(0) removes it.
	n := time.Now()
	if n.Round(0).Sub(n.Round(0)) != 0 || exceeded(n, n, time.Minute) {
		t.Error("same instant exceeded")
	}
}

func TestN2_SecretEqualIsConstantTime(t *testing.T) {
	src, _ := os.ReadFile("ticket.go")
	m := regexp.MustCompile(`(?s)func secretEqual\(a, b string\) bool \{(.*?)\n\}`).FindStringSubmatch(string(src))
	if m == nil {
		t.Fatal("secretEqual not found")
	}
	body := m[1]
	if !strings.Contains(body, "subtle.ConstantTimeCompare") || !strings.Contains(body, "sha256.Sum256") || regexp.MustCompile(`[!=]=\s*[ab]\b|\b[ab]\s*[!=]=`).MatchString(body) {
		t.Errorf("secretEqual is not a constant-time comparison of digests: %s", body)
	}
	if !secretEqual("x", "x") || secretEqual("x", "y") {
		t.Error("wrong answers")
	}
}

// ---- (source) the page stops for good ----------------------------------------------------

func TestN6_StoppedPageMakesNoCallsAndForgetsItsKey(t *testing.T) {
	js := appJS(t)
	i := strings.Index(js, "function fatal(")
	if i < 0 {
		t.Fatal("no fatal")
	}
	body := js[i : i+strings.Index(js[i:], "const MSG_STOPPED")]
	for _, want := range []string{"S.stopped = true;", "S.key = null;", "sessionStorage.removeItem(SESSION_KEY);", "clearInterval(pingTimer)"} {
		if !strings.Contains(body, want) {
			t.Errorf("fatal lacks %s", want)
		}
	}
	j := strings.Index(js, "async function api(")
	if !strings.Contains(js[j:j+250], "if (S.stopped) throw new Error(") {
		t.Error("api still makes calls after the page stopped")
	}
	if !strings.Contains(js, "pingTimer = setInterval(ping, 60000);") {
		t.Error("the ping timer is not kept")
	}
}

// spaced makes n characters of short words (long runs would be taken for a secret).
func spaced(n int) string {
	r := make([]rune, 0, n)
	for len(r) < n {
		r = append(r, []rune("abcd ")...)
	}
	r = r[:n]
	if r[n-1] == ' ' {
		r[n-1] = 'x'
	}
	return string(r)
}

func TestN1_BothAddressesShareOneTracker(t *testing.T) {
	e := newEnv(t)
	if len(e.s.lns) != 2 {
		t.Fatalf("%d listeners", len(e.s.lns))
	}
	a, b := e.s.lns[0].(*limitListener), e.s.lns[1].(*limitListener)
	if a.t != b.t || a.t != e.s.tracker {
		t.Error("the two addresses have separate connection limits")
	}
	if a.t.max != DefaultMaxConns {
		t.Errorf("limit %d", a.t.max)
	}
	e2 := newEnv(t, func(o *Options) { o.MaxConns = 7 })
	if e2.s.tracker.max != 7 {
		t.Error("MaxConns ignored")
	}
}

// The connection behind a request with a valid key is marked, so it is never the one closed to make room.
func TestN1_AuthenticatedRequestMarksItsConnection(t *testing.T) {
	e := newEnv(t)
	tr := &connTracker{max: 5}
	a, b := net.Pipe()
	defer b.Close()
	tc := tr.add(a)
	ctx := context.WithValue(context.Background(), connKey, tc)
	withConn := func(r *http.Request) { *r = *r.WithContext(ctx) }
	e.call("GET", "/api/state", nil, withConn) // no key yet
	if tc.authed.Load() {
		t.Fatal("an unauthenticated request marked its connection")
	}
	e.call("GET", "/", nil, withConn)
	if tc.authed.Load() {
		t.Fatal("a static request marked its connection")
	}
	e.login()
	e.call("GET", "/api/state", nil, withConn)
	if !tc.authed.Load() {
		t.Error("a request with the key did not mark its connection")
	}
	// The exchange itself marks the connection that made it.
	e2 := newEnv(t)
	a2, b2 := net.Pipe()
	defer b2.Close()
	tc2 := tr.add(a2)
	ctx2 := context.WithValue(context.Background(), connKey, tc2)
	e2.call("POST", "/api/session", map[string]string{"ticket": e2.ticket}, func(r *http.Request) { *r = *r.WithContext(ctx2) })
	if !tc2.authed.Load() {
		t.Error("the exchange did not mark its connection")
	}
}
