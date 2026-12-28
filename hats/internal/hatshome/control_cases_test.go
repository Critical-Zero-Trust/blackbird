package hatshome

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// ---- control 1: Listen ----------------------------------------------------

type fakeLn struct {
	addr net.Addr
	shut bool
}

func (f *fakeLn) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (f *fakeLn) Close() error              { f.shut = true; return nil }
func (f *fakeLn) Addr() net.Addr            { return f.addr }

func TestControl1_ListenRetriesWhenTheSecondAddressIsBusy(t *testing.T) {
	port := 50000
	var made []*fakeLn
	lf := func(network, address string) (net.Listener, error) {
		switch network {
		case "tcp4":
			port++
			l := &fakeLn{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}}
			made = append(made, l)
			return l, nil
		default:
			if port < 50003 { // the first two ports are held by someone else on ::1
				return nil, &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
			}
			return &fakeLn{addr: &net.TCPAddr{IP: net.IPv6loopback, Port: port}}, nil
		}
	}
	ls, err := listenWith(lf)
	if err != nil || len(ls) != 2 {
		t.Fatalf("%v %v", ls, err)
	}
	if p4, p6 := ls[0].Addr().(*net.TCPAddr).Port, ls[1].Addr().(*net.TCPAddr).Port; p4 != p6 || p4 != 50003 {
		t.Errorf("ports %d %d", p4, p6)
	}
	if !made[0].shut || !made[1].shut || made[2].shut {
		t.Error("the listeners of the failed tries were not closed")
	}
}

func TestControl1_ListenWithoutIPv6UsesIPv4Alone(t *testing.T) {
	for _, e := range []syscall.Errno{syscall.EADDRNOTAVAIL, syscall.EAFNOSUPPORT, syscall.EPROTONOSUPPORT} {
		lf := func(network, address string) (net.Listener, error) {
			if network == "tcp4" {
				return &fakeLn{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50100}}, nil
			}
			return nil, &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", e)}
		}
		ls, err := listenWith(lf)
		if err != nil || len(ls) != 1 {
			t.Errorf("%v: %v %v", e, ls, err)
		}
	}
}

func TestControl1_ListenGivesUpAndNeverFallsBackToAnotherAddress(t *testing.T) {
	var addrs []string
	lf := func(network, address string) (net.Listener, error) {
		addrs = append(addrs, network+" "+address)
		if network == "tcp4" {
			return &fakeLn{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50200}}, nil
		}
		return nil, syscall.EADDRINUSE
	}
	if ls, err := listenWith(lf); err == nil {
		t.Errorf("no error with a permanently busy ::1: %v", ls)
	}
	for _, a := range addrs {
		if !strings.HasPrefix(a, "tcp4 127.0.0.1:") && !strings.HasPrefix(a, "tcp6 [::1]:") {
			t.Errorf("listened on %q", a)
		}
	}
	if _, err := listenWith(func(string, string) (net.Listener, error) { return nil, syscall.EACCES }); err == nil {
		t.Error("a listen error on 127.0.0.1 was swallowed")
	}
}

func TestListenRealSockets(t *testing.T) {
	ls, err := Listen()
	if err != nil {
		t.Skipf("the sandbox does not allow a loopback listener: %v", err)
	}
	defer func() {
		for _, l := range ls {
			l.Close()
		}
	}()
	port, err := Port(ls)
	if err != nil || port == 0 {
		t.Fatalf("%d %v", port, err)
	}
	if _, err := New(Options{Listeners: ls, Name: testName, Ticket: strings.Repeat("a", 43), Hat: "work", Backend: newFakeBackend()}); err != nil {
		t.Error(err)
	}
}

// ---- controls 2, 3, 4: names, tickets and keys carry their full randomness ----

func distinctBytes(t *testing.T, what string, gen func() []byte, size int) {
	t.Helper()
	seen := make([]map[byte]bool, size)
	for i := range seen {
		seen[i] = map[byte]bool{}
	}
	for n := 0; n < 64; n++ {
		b := gen()
		if len(b) != size {
			t.Fatalf("%s: %d bytes, want %d", what, len(b), size)
		}
		for i, v := range b {
			seen[i][v] = true
		}
	}
	for i, m := range seen {
		if len(m) < 2 {
			t.Errorf("%s: byte %d never varied in 64 draws: the random source is cut short", what, i)
		}
	}
}

func TestControls234_RandomnessIsFull(t *testing.T) {
	distinctBytes(t, "ticket", func() []byte {
		s, _ := NewTicket()
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}, 32)
	distinctBytes(t, "session key", func() []byte {
		s, _ := randomToken()
		b, _ := base64.RawURLEncoding.DecodeString(s)
		return b
	}, 32)
	distinctBytes(t, "page name", func() []byte {
		n, _ := NewName()
		if !validName(n) || len(n) != 34 {
			t.Fatalf("name %q", n)
		}
		b, err := hex.DecodeString(n[2:])
		if err != nil {
			t.Fatal(err)
		}
		return b
	}, 16)
}

func TestControl2_NamesAreFreshAndShapedAsDesigned(t *testing.T) {
	a, _ := NewName()
	b, _ := NewName()
	if a == b {
		t.Error("two names are equal")
	}
	if !regexp.MustCompile(`^h-[0-9a-f]{32}$`).MatchString(a) {
		t.Errorf("name %q", a)
	}
	e := newEnv(t)
	if got, want := e.s.URL(), "http://"+testName+".localhost:40123/"; got != want {
		t.Errorf("URL %q, want %q", got, want)
	}
	if got := Address(testName, 40123, "TICKET"); got != "http://"+testName+".localhost:40123/#TICKET" {
		t.Errorf("Address %q", got)
	}
}

func TestSecretsAreNeverComparedWithEquals(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	bad := regexp.MustCompile(`[!=]=\s*(s\.)?(key|ticket)\b|\b(s\.)?(key|ticket)\s*[!=]=\s*[a-zA-Z]|req\.Ticket\s*[!=]=|[!=]=\s*req\.Ticket`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(b), "\n") {
			if bad.MatchString(line) {
				t.Errorf("%s:%d compares a secret with ==: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// ---- control 3: the opener file --------------------------------------------

func TestControl3_OpenerFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	addr := Address(testName, 40123, strings.Repeat("T", 43))
	p, err := WriteOpener(addr)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v %v", fi, err)
	}
	di, err := os.Stat(filepath.Dir(p))
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v %v", di, err)
	}
	if strings.Contains(p, strings.Repeat("T", 43)) || strings.Contains(p, testName) {
		t.Errorf("the path holds the address or ticket: %s", p)
	}
	b, _ := os.ReadFile(p)
	body := string(b)
	for _, want := range []string{
		`<meta http-equiv="Content-Security-Policy" content="default-src 'none'">`,
		`<meta name="referrer" content="no-referrer">`,
		`<meta http-equiv="refresh" content="0;url=` + addr + `">`,
		`<a href="` + addr + `">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("opener lacks %s", want)
		}
	}
	if strings.Contains(strings.ToLower(body), "<script") || strings.Contains(strings.ToLower(body), "javascript") {
		t.Error("the opener holds script")
	}
	RemoveOpener(p)
	if _, err := os.Stat(p); err == nil {
		t.Error("file still there")
	}
	if _, err := os.Stat(filepath.Dir(p)); err == nil {
		t.Error("folder still there")
	}
	// An address is escaped, never taken as markup.
	p2, _ := WriteOpener(`http://x/"><script>1</script>`)
	b2, _ := os.ReadFile(p2)
	if strings.Contains(string(b2), "<script>") {
		t.Error("address not escaped")
	}
	RemoveOpener(p2)
}

func TestRemoveOpenerOnlyRemovesItsOwnFiles(t *testing.T) {
	d := t.TempDir()
	other := filepath.Join(d, "keep.txt")
	os.WriteFile(other, []byte("x"), 0o600)
	RemoveOpener(other)
	named := filepath.Join(d, "open.html")
	os.WriteFile(named, []byte("x"), 0o600)
	RemoveOpener(named) // folder is not a bbhats- folder
	for _, f := range []string{other, named} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s was removed", f)
		}
	}
}

func openerEnv(t *testing.T) (*env, string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	p, err := WriteOpener("http://example.invalid/#x")
	if err != nil {
		t.Fatal(err)
	}
	return newEnv(t, func(o *Options) { o.OpenerPath = p }), p
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestControl3_OpenerDeletedWhenTicketIsUsed(t *testing.T) {
	e, p := openerEnv(t)
	if !exists(p) {
		t.Fatal("no opener")
	}
	e.call("POST", "/api/session", map[string]string{"ticket": "wrong" + e.ticket})
	if !exists(p) {
		t.Fatal("a wrong ticket removed the opener")
	}
	e.login()
	if exists(p) {
		t.Error("the opener is still there after the ticket was used")
	}
}

func TestControl3_OpenerDeletedWhenTicketExpiresAndServerStops(t *testing.T) {
	e, p := openerEnv(t)
	done := startServe(t, e, context.Background())
	e.clock.waitTimer(t)
	e.clock.Advance(DefaultTicketTTL + time.Second)
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	if e.s.Reason() != "ticket" {
		t.Errorf("reason %q: an unused ticket must stop the server when it expires", e.s.Reason())
	}
	if exists(p) {
		t.Error("the opener survived the expiry")
	}
}

func TestControl3_OpenerDeletedWhenServerStops(t *testing.T) {
	e, p := openerEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := startServe(t, e, ctx)
	e.clock.waitTimer(t)
	cancel()
	waitDone(t, done)
	if exists(p) {
		t.Error("the opener survived the stop")
	}
}

// ---- control 4: the key dies with the server -----------------------------------

type heldBody struct {
	started chan struct{}
	release chan struct{}
	data    io.Reader
	once    sync.Once
}

func (h *heldBody) Read(p []byte) (int, error) {
	h.once.Do(func() { close(h.started) })
	<-h.release
	return h.data.Read(p)
}

func TestControl4_StopCancelsTheKeyEvenForABodyStillArriving(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	hb := &heldBody{started: make(chan struct{}), release: make(chan struct{}),
		data: strings.NewReader(fmt.Sprintf(`{"revision":%q,"hat":"work","label":"Late write"}`, rev))}
	res := make(chan int, 1)
	go func() {
		rr := e.call("POST", "/api/hats/edit", nil, func(r *http.Request) { r.Body = io.NopCloser(hb); r.ContentLength = -1 })
		res <- rr.Code
	}()
	<-hb.started
	e.s.requestStop("test")
	close(hb.release)
	if code := <-res; code != http.StatusUnauthorized {
		t.Errorf("a write that finished arriving after the stop: %d, want 401", code)
	}
	if e.b.mutations() != 0 {
		t.Errorf("the backend was changed after the stop: %v", e.b.callList())
	}
	for _, c := range []struct{ m, p string }{{"GET", "/api/state"}, {"POST", "/api/ping"}, {"POST", "/api/launch"}} {
		if rr := e.call(c.m, c.p, "{}"); rr.Code != http.StatusUnauthorized {
			t.Errorf("%s %s after the stop: %d", c.m, c.p, rr.Code)
		}
	}
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != http.StatusGone {
		t.Errorf("exchange after the stop: %d", rr.Code)
	}
}

// ---- control 9: limits hold across sleep and clock changes ----------------------

func TestControl9_IdleCheckedOnEveryRequestAcrossSleep(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.clock.jump(8 * time.Hour) // the Mac slept; no timer has fired
	rr := e.call("POST", "/api/launch", map[string]string{"hat": "work"})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("an 8-hour-old session launched a hat: %d", rr.Code)
	}
	if len(e.b.launched) != 0 {
		t.Error("hat launched")
	}
	if e.s.Reason() != "idle" {
		t.Errorf("reason %q", e.s.Reason())
	}
	if rr := e.call("POST", "/api/ping", "{}"); rr.Code != http.StatusUnauthorized {
		t.Errorf("a ping renewed a dead session: %d", rr.Code)
	}
}

func TestControl9_ClockSetBackEndsTheSession(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.clock.jump(-24 * time.Hour)
	if rr := e.call("GET", "/api/state", nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("after the clock went back a day: %d", rr.Code)
	}
}

func TestControl9_TicketExpiryAcrossSleepAndClockChange(t *testing.T) {
	for name, d := range map[string]time.Duration{"slept": 8 * time.Hour, "clock back": -24 * time.Hour} {
		e := newEnv(t)
		e.clock.jump(d)
		if rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket}); rr.Code != http.StatusGone {
			t.Errorf("%s: a two-minute ticket still worked: %d", name, rr.Code)
		}
	}
}

func TestControl9_MaxAgeTwelveHours(t *testing.T) {
	if DefaultMaxAge != 12*time.Hour {
		t.Fatalf("DefaultMaxAge %v", DefaultMaxAge)
	}
	e := newEnv(t)
	e.login()
	alive := 0
	for i := 0; i < 60; i++ {
		e.clock.jump(14 * time.Minute) // never idle for 15 minutes
		if rr := e.call("POST", "/api/ping", "{}"); rr.Code != 204 {
			break
		}
		alive++
	}
	if alive < 50 || alive >= 60 {
		t.Fatalf("alive for %d pings (%v)", alive, time.Duration(alive)*14*time.Minute)
	}
	if e.s.Reason() != "max-age" {
		t.Errorf("reason %q", e.s.Reason())
	}
	if d := time.Duration(alive) * 14 * time.Minute; d > 12*time.Hour {
		t.Errorf("a busy session outlived 12 hours: %v", d)
	}
}

func TestExceeded(t *testing.T) {
	base := time.Now()
	if exceeded(base.Add(time.Minute), base, 15*time.Minute) {
		t.Error("one minute")
	}
	if !exceeded(base.Add(16*time.Minute), base, 15*time.Minute) {
		t.Error("sixteen minutes")
	}
	// The running clock stood still (sleep) while the wall clock moved: now has no running-clock reading.
	if !exceeded(base.Add(8*time.Hour).Round(0), base, 15*time.Minute) {
		t.Error("wall clock eight hours ahead")
	}
	if !exceeded(base.Add(-24*time.Hour).Round(0), base, 15*time.Minute) {
		t.Error("wall clock a day back")
	}
	if exceeded(base.Add(-time.Minute).Round(0), base, 15*time.Minute) {
		t.Error("a one-minute correction ended the session")
	}
}

func TestControl9_UnusedTicketStopsTheServerAtExpiry(t *testing.T) {
	e := newEnv(t)
	done := startServe(t, e, context.Background())
	e.clock.waitTimer(t)
	e.clock.Advance(DefaultTicketTTL - time.Second)
	if !stillServing(done) {
		t.Fatal("stopped before the ticket expired")
	}
	e.clock.waitTimer(t)
	e.clock.Advance(2 * time.Second)
	waitDone(t, done)
	if e.s.Reason() != "ticket" {
		t.Errorf("reason %q", e.s.Reason())
	}
}

func TestControl9_WatcherWakesAtLeastEveryMinute(t *testing.T) {
	e := newEnv(t)
	e.login()
	s := e.s
	if d := s.wait(e.clock.Now()); d > time.Minute {
		t.Errorf("sleeps %v", d)
	}
}

// ---- control 10: sentences and text -----------------------------------------------

// otherHome is another account's home folder, built from parts so the source
// holds no literal home-folder path.
const otherHome = "/Users" + "/someone"

func TestControl10_LaunchErrorIsOnePlainSentence(t *testing.T) {
	home, _ := os.UserHomeDir()
	ticket := strings.Repeat("Z", 43)
	nasty := fmt.Sprintf("start %s/Library/Application Support/x --app=http://%s.localhost:5555/#%s bare-%s \x1b[31mred\x1b[0m\u202eevil\u200bzero\nsecond line\r\n\tTab and %s/secret and 127.0.0.1:4000 and [::1]:4000 %s",
		home, testName, ticket, ticket, otherHome, strings.Repeat("long ", 200))
	for name, err := range map[string]error{"plain": errors.New(nasty), "kind": NewError(errPlain, nasty)} {
		e := newEnv(t)
		e.login()
		e.b.launchErr = err
		rr := e.call("POST", "/api/launch", map[string]string{"hat": "work"})
		eb := decodeErr(t, rr)
		if rr.Code != 500 || eb.Kind != "launch" {
			t.Fatalf("%s: %d %+v", name, rr.Code, eb)
		}
		msg := eb.Error
		for _, bad := range []string{home, otherHome, ticket, testName, "localhost", "127.0.0.1", "::1", "\x1b", "\u202e", "\u200b", "\n", "\r", "\t", "http://"} {
			if bad != "" && bad != "/" && strings.Contains(msg, bad) {
				t.Errorf("%s: message holds %q: %q", name, bad, msg)
			}
		}
		if n := len([]rune(msg)); n > 300 {
			t.Errorf("%s: %d characters", name, n)
		}
		if !strings.HasPrefix(msg, "The hat did not open: start") {
			t.Errorf("%s: %q", name, msg)
		}
		e.logMu.Lock()
		for _, line := range e.logs {
			for _, bad := range []string{home, otherHome, ticket, testName, "\x1b", "\u202e", "\n"} {
				if bad != "" && strings.Contains(line, bad) {
					t.Errorf("%s: a log line holds %q: %q", name, bad, line)
				}
			}
		}
		e.logMu.Unlock()
	}
	// The same rule covers a backend sentence on a write.
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	e.b.addErr = NewError(ErrInvalid, "bad "+home+"/x http://"+testName+".localhost:1/#"+ticket+" \u202e\n")
	rr := e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": "", "color": "#000000", "class": "durable"})
	if m := decodeErr(t, rr).Error; strings.Contains(m, home) || strings.Contains(m, ticket) || strings.ContainsAny(m, "\n\u202e") || strings.Contains(m, "localhost") {
		t.Errorf("write sentence: %q", m)
	}
}

func TestSentence(t *testing.T) {
	if got := sentence("  a \n\n b\tc  "); got != "a b c" {
		t.Errorf("%q", got)
	}
	if got := sentence(strings.Repeat("é", 400)); len([]rune(got)) > 303 {
		t.Errorf("%d", len([]rune(got)))
	}
}

func TestControl10_LabelsRefuseControlBidiZeroWidthAndLineSeparators(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	for name, ch := range map[string]string{
		"RLO": "\u202e", "LRE": "\u202a", "isolate": "\u2066", "ZWSP": "\u200b", "ZWJ": "\u200d", "LRM": "\u200e",
		"word joiner": "\u2060", "BOM": "\xef\xbb\xbf", "LS": "\u2028", "PS": "\u2029", "NEL": "\u0085", "ESC": "\x1b", "newline": "\n", "tab": "\t", "DEL": "\x7f",
	} {
		label := "Wo" + ch + "rk"
		rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": label})
		if rr.Code != 422 {
			t.Errorf("edit label with %s: %d", name, rr.Code)
		}
		rr = e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": label, "color": "#000000", "class": "durable"})
		if rr.Code != 422 {
			t.Errorf("add label with %s: %d", name, rr.Code)
		}
	}
	if e.b.mutations() != 0 {
		t.Errorf("backend reached: %v", e.b.callList())
	}
	// Ordinary text in other scripts is fine.
	if rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": "Arbeit über 作業 مرحبا"}); rr.Code != 200 {
		t.Errorf("plain unicode refused: %d %s", rr.Code, rr.Body)
	}
}

func TestControl10_ColoursMustBeHashAndSixHexDigits(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	for _, c := range []string{"javascript:x", "red", "#12345", "#1234567", "123456", "40,90,200", "#12345g", " #123456", "#123456 ", "url(x)", "#12\n3456", ""} {
		rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "color": c})
		if rr.Code != 422 {
			t.Errorf("edit colour %q: %d", c, rr.Code)
		}
		rr = e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": "X", "color": c, "class": "durable"})
		if rr.Code != 422 {
			t.Errorf("add colour %q: %d", c, rr.Code)
		}
	}
	if e.b.mutations() != 0 {
		t.Errorf("backend reached: %v", e.b.callList())
	}
	if rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "color": "#AbCdEf"}); rr.Code != 200 {
		t.Errorf("good colour: %d", rr.Code)
	}
}

// Every Sec-Fetch-Site value counts, not only the first.
func TestControl5_RepeatedFetchSiteHeader(t *testing.T) {
	e := newEnv(t)
	e.login()
	rr := e.call("POST", "/api/ping", "{}", func(r *http.Request) {
		r.Header["Sec-Fetch-Site"] = []string{"same-origin", "cross-site"}
	})
	if rr.Code != http.StatusForbidden {
		t.Errorf("%d", rr.Code)
	}
}

// The page's name is part of the origin, so an old origin on the same
// port is not this one.
func TestControl2_OtherNameOnTheSamePortIsRefused(t *testing.T) {
	e := newEnv(t)
	e.login()
	other := "h-ffffffffffffffffffffffffffffffff.localhost:40123"
	rr := e.call("POST", "/api/ping", "{}", with("Origin", "http://"+other))
	if rr.Code != http.StatusForbidden {
		t.Errorf("origin of another start: %d", rr.Code)
	}
	if rr := e.call("GET", "/", nil, func(r *http.Request) { r.Host = other }); rr.Code != http.StatusMisdirectedRequest {
		t.Errorf("host of another start: %d", rr.Code)
	}
}
