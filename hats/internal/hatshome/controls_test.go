package hatshome

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Control 1: loopback only, IPv4 and IPv6, one port.
func TestControl1_ListenersMustBeLoopbackOnOnePort(t *testing.T) {
	tk, _ := NewTicket()
	mk := func(ip net.IP, port int) net.Listener {
		return &stubListener{addr: &net.TCPAddr{IP: ip, Port: port}, closed: make(chan struct{})}
	}
	bad := map[string][]net.Listener{
		"any v4":           {mk(net.IPv4zero, 4000)},
		"any v6":           {mk(net.IPv6unspecified, 4000)},
		"127.0.0.2":        {mk(net.IPv4(127, 0, 0, 2), 4000)},
		"lan":              {mk(net.IPv4(192, 168, 1, 5), 4000)},
		"port 0":           {mk(net.IPv4(127, 0, 0, 1), 0)},
		"two ports":        {mk(net.IPv4(127, 0, 0, 1), 4000), mk(net.IPv6loopback, 4001)},
		"two v4":           {mk(net.IPv4(127, 0, 0, 1), 4000), mk(net.IPv4(127, 0, 0, 1), 4000)},
		"v4 and any v6":    {mk(net.IPv4(127, 0, 0, 1), 4000), mk(net.IPv6unspecified, 4000)},
		"unix":             {&stubListener{addr: &net.UnixAddr{Name: "/tmp/x", Net: "unix"}, closed: make(chan struct{})}},
		"none":             {},
		"three":            {mk(net.IPv4(127, 0, 0, 1), 4000), mk(net.IPv6loopback, 4000), mk(net.IPv4(127, 0, 0, 1), 4000)},
		"v6 link-local":    {mk(net.ParseIP("fe80::1"), 4000)},
		"v4-mapped non-lo": {mk(net.ParseIP("::ffff:192.0.2.1"), 4000)},
	}
	for name, ls := range bad {
		if _, err := New(Options{Listeners: ls, Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err == nil {
			t.Errorf("%s: New accepted the listeners", name)
		}
	}
	for name, ls := range map[string][]net.Listener{
		"v4":      {newStubListener(4000)},
		"v4 + v6": {newStubListener(4000), newStubListener6(4000)},
		"v6":      {newStubListener6(4000)},
	} {
		if _, err := New(Options{Listeners: ls, Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNewRefusesBadOptions(t *testing.T) {
	tk, _ := NewTicket()
	ls := []net.Listener{newStubListener(4000)}
	if _, err := New(Options{Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err == nil {
		t.Error("no listener accepted")
	}
	if _, err := New(Options{Listeners: ls, Name: testName, Ticket: tk, Hat: "work"}); err == nil {
		t.Error("no backend accepted")
	}
	for _, short := range []string{"", "abc", strings.Repeat("a", 31), strings.Repeat("a", 129), strings.Repeat("a", 31) + "!"} {
		if _, err := New(Options{Listeners: ls, Name: testName, Ticket: short, Hat: "work", Backend: newFakeBackend()}); err == nil {
			t.Errorf("ticket %q accepted", short)
		}
	}
	for _, name := range []string{"", "h-", "h-0123", "h-0123456789abcdef0123456789abcde", "h-0123456789abcdef0123456789abcdefg", "x-0123456789abcdef0123456789abcdef", "h-0123456789ABCDEF0123456789ABCDEF", "localhost", "h-0123456789abcdef0123456789abcdef.evil"} {
		if _, err := New(Options{Listeners: ls, Name: name, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err == nil {
			t.Errorf("name %q accepted", name)
		}
	}
}

// Control 2: Host must match exactly.
func TestControl2_HostMustMatchExactly(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, host := range []string{
		"localhost:40123", "127.0.0.1", "127.0.0.1:40123", "[::1]:40123", "evil.test", "evil.test:40123",
		testName + ".localhost", testName + ".localhost:40124", "h-ffffffffffffffffffffffffffffffff.localhost:40123",
		"x." + testName + ".localhost:40123", testName + ".localhost.evil.test:40123", testName + ":40123",
		"", "0.0.0.0:40123", "LOCALHOST:40123",
	} {
		for _, p := range []string{"/", "/app.js", "/api/state", "/nothing"} {
			rr := e.call("GET", p, nil, func(r *http.Request) { r.Host = host })
			if rr.Code != http.StatusMisdirectedRequest {
				t.Errorf("Host %q on %s: %d, want 421", host, p, rr.Code)
			}
			assertHeaders(t, "421 "+host, rr)
			if len(e.b.callList()) > 0 {
				t.Fatalf("backend reached with Host %q", host)
			}
		}
	}
	if rr := e.call("GET", "/", nil); rr.Code != 200 {
		t.Errorf("exact host refused: %d", rr.Code)
	}
	// An absolute request line names its own host; it must match too.
	rr := e.call("GET", "/", nil, func(r *http.Request) { r.URL.Host = "evil.test" })
	if rr.Code != http.StatusMisdirectedRequest {
		t.Errorf("absolute-form host: %d", rr.Code)
	}
	if rr := e.call("GET", "/", nil, func(r *http.Request) { r.URL.Host = e.host }); rr.Code != 200 {
		t.Errorf("matching absolute-form host: %d", rr.Code)
	}
}

// Control 3: one-time ticket. A replay is refused and leaves the session alone.
func TestControl3_TicketOnceReplayRefusedSessionLives(t *testing.T) {
	e := newEnv(t)
	e.login()
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != http.StatusGone {
		t.Fatalf("second use: %d, want 410", rr.Code)
	}
	if k := decodeErr(t, rr).Kind; k != "ticket_used" {
		t.Errorf("kind %q", k)
	}
	assertHeaders(t, "410", rr)
	select {
	case <-e.s.stop:
		t.Error("a replay stopped the running session")
	default:
	}
	// The replay, even much later, does not end the session either.
	e.clock.Advance(10 * time.Minute)
	e.call("POST", "/api/ping", "{}")
	rr = e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != http.StatusGone {
		t.Errorf("late replay: %d", rr.Code)
	}
	if rr := e.call("GET", "/api/state", nil); rr.Code != 200 {
		t.Errorf("the session died: %d", rr.Code)
	}
}

func TestControl3_WrongTicketRefusedWithoutStopping(t *testing.T) {
	e := newEnv(t)
	other, _ := NewTicket()
	for _, tk := range []string{other, "", e.ticket + "x", e.ticket[:len(e.ticket)-1], strings.ToUpper(e.ticket)} {
		rr := e.call("POST", "/api/session", map[string]string{"ticket": tk})
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("ticket %q: %d, want 401", tk, rr.Code)
		}
	}
	select {
	case <-e.s.stop:
		t.Error("a wrong ticket stopped the server")
	default:
	}
	if rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket}); rr.Code != 200 {
		t.Errorf("real ticket after wrong ones: %d", rr.Code)
	}
}

func TestControl3_TicketExpiresAfterTwoMinutes(t *testing.T) {
	e := newEnv(t)
	e.clock.Advance(DefaultTicketTTL - 1)
	// Still valid just before the limit: use a separate env so this one stays unused.
	e2 := newEnv(t)
	e2.clock.Advance(DefaultTicketTTL - 1)
	if rr := e2.call("POST", "/api/session", map[string]string{"ticket": e2.ticket}); rr.Code != 200 {
		t.Fatalf("just before expiry: %d", rr.Code)
	}
	e.clock.Advance(1)
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	if rr.Code != http.StatusGone {
		t.Fatalf("at expiry: %d, want 410", rr.Code)
	}
	select {
	case <-e.s.stop:
	default:
		t.Error("an expired ticket left the server running")
	}
}

func TestSecretEqual(t *testing.T) {
	if !secretEqual("abc", "abc") || secretEqual("abc", "abd") || secretEqual("abc", "abcd") || secretEqual("", "a") {
		t.Error("secretEqual wrong")
	}
}

func TestNewTicketIs256BitsAndUnique(t *testing.T) {
	a, _ := NewTicket()
	b, _ := NewTicket()
	if len(a) != 43 || a == b || !validTicketText(a) {
		t.Errorf("tickets %q %q", a, b)
	}
}

// Control 4: session key header, no cookies.
func TestControl4_SessionKeyRequired(t *testing.T) {
	e := newEnv(t)
	// Before any exchange nothing authenticates, not even an empty header.
	if rr := e.call("GET", "/api/state", nil); rr.Code != 401 {
		t.Errorf("before login: %d", rr.Code)
	}
	e.login()
	good := e.key
	cases := map[string]func(*http.Request){
		"missing":   without(SessionHeader),
		"wrong":     with(SessionHeader, good+"x"),
		"empty":     with(SessionHeader, ""),
		"truncated": with(SessionHeader, good[:len(good)-1]),
		"ticket":    with(SessionHeader, e.ticket),
		"as cookie": func(r *http.Request) {
			r.Header.Del(SessionHeader)
			r.Header.Set("Cookie", "key="+good+"; "+SessionHeader+"="+good)
		},
		"as query":     func(r *http.Request) { r.Header.Del(SessionHeader); r.URL.RawQuery = "key=" + good },
		"as bearer":    func(r *http.Request) { r.Header.Del(SessionHeader); r.Header.Set("Authorization", "Bearer "+good) },
		"wrong header": func(r *http.Request) { r.Header.Del(SessionHeader); r.Header.Set("X-Session", good) },
	}
	for name, m := range cases {
		for _, c := range []struct{ method, path string }{
			{"GET", "/api/state"}, {"POST", "/api/ping"}, {"POST", "/api/launch"}, {"POST", "/api/hats"},
			{"POST", "/api/hats/edit"}, {"POST", "/api/default"}, {"POST", "/api/startpage"},
		} {
			rr := e.call(c.method, c.path, map[string]string{"hat": "work"}, m)
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("%s %s %s: %d, want 401", name, c.method, c.path, rr.Code)
			}
			assertHeaders(t, name, rr)
		}
	}
	if n := e.b.mutations(); n != 0 || len(e.b.callList()) != 0 {
		t.Errorf("backend reached without a key: %v", e.b.callList())
	}
	if rr := e.call("GET", "/api/state", nil); rr.Code != 200 {
		t.Errorf("good key refused: %d", rr.Code)
	}
}

func TestControl4_NeverSetsCookiesAndKeysDiffer(t *testing.T) {
	a, b := newEnv(t), newEnv(t)
	a.login()
	b.login()
	if a.key == b.key || len(a.key) != 43 {
		t.Errorf("keys %q %q", a.key, b.key)
	}
	for _, p := range []string{"/", "/api/state"} {
		if rr := a.call("GET", p, nil); rr.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s set a cookie", p)
		}
	}
}

// Control 5: origin checks and no CORS.
func TestControl5_OriginAndFetchSite(t *testing.T) {
	e := newEnv(t)
	e.login()
	body := map[string]string{"hat": "work"}
	bad := map[string]func(*http.Request){
		"origin missing":     without("Origin"),
		"origin foreign":     with("Origin", "http://evil.test"),
		"origin null":        with("Origin", "null"),
		"origin other port":  with("Origin", "http://127.0.0.1:40124"),
		"origin localhost":   with("Origin", "http://localhost:40123"),
		"origin https":       with("Origin", "https://127.0.0.1:40123"),
		"origin trailing /":  with("Origin", "http://127.0.0.1:40123/"),
		"origin empty":       with("Origin", ""),
		"origin duplicated":  func(r *http.Request) { r.Header.Add("Origin", e.origin) },
		"fetch cross-site":   with("Sec-Fetch-Site", "cross-site"),
		"fetch same-site":    with("Sec-Fetch-Site", "same-site"),
		"fetch none":         with("Sec-Fetch-Site", "none"),
		"fetch junk":         with("Sec-Fetch-Site", "same-origin, cross-site"),
		"fetch cross, right": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site"); r.Header.Set("Origin", e.origin) },
	}
	for name, m := range bad {
		rr := e.call("POST", "/api/launch", body, m)
		if rr.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", name, rr.Code)
		}
		assertHeaders(t, name, rr)
	}
	if len(e.b.callList()) != 0 {
		t.Errorf("backend reached by a refused request: %v", e.b.callList())
	}
	// The ticket exchange is checked too: a foreign page cannot spend the ticket.
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket}, with("Origin", "http://evil.test"))
	if rr.Code != 403 {
		t.Errorf("exchange with foreign origin: %d", rr.Code)
	}
	rr = e.call("POST", "/api/session", map[string]string{"ticket": e.ticket}, with("Sec-Fetch-Site", "same-site"))
	if rr.Code != 403 {
		t.Errorf("exchange same-site: %d", rr.Code)
	}
	// GET with a foreign origin or a cross-site fetch is refused as well.
	if rr := e.call("GET", "/api/state", nil, with("Origin", "http://evil.test")); rr.Code != 403 {
		t.Errorf("GET foreign origin: %d", rr.Code)
	}
	if rr := e.call("GET", "/api/state", nil, with("Sec-Fetch-Site", "cross-site")); rr.Code != 403 {
		t.Errorf("GET cross-site: %d", rr.Code)
	}
	// The good request still works, with and without the header the browser omits on GET.
	if rr := e.call("POST", "/api/launch", body); rr.Code != 200 {
		t.Errorf("good POST: %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("GET", "/api/state", nil, without("Sec-Fetch-Site")); rr.Code != 200 {
		t.Errorf("GET without fetch-site: %d", rr.Code)
	}
}

func TestControl5_NoCORSEver(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, c := range []struct{ method, path string }{
		{"OPTIONS", "/api/launch"}, {"OPTIONS", "/"}, {"GET", "/api/state"}, {"POST", "/api/launch"}, {"GET", "/"},
	} {
		rr := e.call(c.method, c.path, map[string]string{"hat": "work"}, with("Origin", "http://evil.test"),
			with("Access-Control-Request-Method", "POST"), with("Access-Control-Request-Headers", "x-blackbird-session"))
		assertHeaders(t, c.method+" "+c.path, rr)
		if c.method == "OPTIONS" && rr.Code != http.StatusMethodNotAllowed {
			t.Errorf("preflight %s: %d, want 405", c.path, rr.Code)
		}
	}
}

// Control 5, content type.
func TestControl5_ContentTypeMustBeJSON(t *testing.T) {
	e := newEnv(t)
	e.login()
	body := `{"hat":"work"}`
	for name, m := range map[string]func(*http.Request){
		"missing":    without("Content-Type"),
		"text":       with("Content-Type", "text/plain"),
		"form":       with("Content-Type", "application/x-www-form-urlencoded"),
		"multipart":  with("Content-Type", "multipart/form-data; boundary=x"),
		"lookalike":  with("Content-Type", "application/jsonx"),
		"prefix":     with("Content-Type", "xapplication/json"),
		"latin1":     with("Content-Type", "application/json; charset=latin1"),
		"garbage":    with("Content-Type", ";;;"),
		"json in ua": with("Content-Type", "text/plain; application/json"),
	} {
		rr := e.call("POST", "/api/launch", body, m)
		if rr.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: %d, want 415", name, rr.Code)
		}
		assertHeaders(t, name, rr)
	}
	for _, ok := range []string{"application/json", "application/json; charset=utf-8", "Application/JSON; charset=UTF-8"} {
		if rr := e.call("POST", "/api/launch", body, with("Content-Type", ok)); rr.Code != 200 {
			t.Errorf("%q: %d %s", ok, rr.Code, rr.Body)
		}
	}
	if len(e.b.launched) != 3 {
		t.Errorf("launched %v", e.b.launched)
	}
}

// Control 7: body limits, JSON only, no unknown field, nothing after the value.
func TestControl7_BodyLimit(t *testing.T) {
	e := newEnv(t)
	e.login()
	pad := func(n int) string { return `{"hat":"work"}` + strings.Repeat(" ", n-len(`{"hat":"work"}`)) }
	if rr := e.call("POST", "/api/launch", pad(MaxBody)); rr.Code != 200 {
		t.Errorf("exactly the limit: %d %s", rr.Code, rr.Body)
	}
	rr := e.call("POST", "/api/launch", pad(MaxBody+1))
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("one byte over: %d, want 413", rr.Code)
	}
	assertHeaders(t, "413", rr)
	// Unknown length (chunked): the limit still holds, enforced by the reader.
	rr = e.call("POST", "/api/launch", pad(MaxBody+1), func(r *http.Request) { r.ContentLength = -1 })
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("chunked over: %d, want 413", rr.Code)
	}
	// A huge declared length is refused before reading.
	rr = e.call("POST", "/api/launch", `{"hat":"work"}`, func(r *http.Request) { r.ContentLength = 1 << 30 })
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared huge: %d, want 413", rr.Code)
	}
	big := `{"hat":"` + strings.Repeat("a", 20000) + `"}`
	if rr := e.call("POST", "/api/launch", big); rr.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("long value: %d", rr.Code)
	}
	if len(e.b.launched) != 1 {
		t.Errorf("launched %v", e.b.launched)
	}
}

func TestControl7_StrictJSON(t *testing.T) {
	e := newEnv(t)
	e.login()
	cases := map[string]string{
		"unknown field":      `{"hat":"work","url":"https://example.test"}`,
		"unknown only":       `{"url":"https://example.test"}`,
		"trailing object":    `{"hat":"work"}{"hat":"personal"}`,
		"trailing garbage":   `{"hat":"work"} x`,
		"trailing comma":     `{"hat":"work"},`,
		"empty":              ``,
		"array":              `["work"]`,
		"string":             `"work"`,
		"truncated":          `{"hat":"work"`,
		"wrong type":         `{"hat":5}`,
		"duplicate trailing": `{"hat":"work"} {}`,
	}
	for name, body := range cases {
		rr := e.call("POST", "/api/launch", body)
		if rr.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400 (%s)", name, rr.Code, rr.Body)
		}
		assertHeaders(t, name, rr)
	}
	if len(e.b.callList()) != 0 {
		t.Errorf("backend reached by malformed bodies: %v", e.b.callList())
	}
	// Trailing whitespace is not trailing data.
	if rr := e.call("POST", "/api/launch", "{\"hat\":\"work\"}\n\n"); rr.Code != 200 {
		t.Errorf("trailing newline: %d", rr.Code)
	}
}

func TestControl7_FieldLimitsAndRevision(t *testing.T) {
	e := newEnv(t)
	e.login()
	st := e.state()
	rev := st.Revision
	before := len(e.b.callList())
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name, path string
		body       map[string]any
	}{
		{"add no revision", "/api/hats", map[string]any{"name": "x", "label": "X", "color": "#000000", "class": "durable"}},
		{"add empty revision", "/api/hats", map[string]any{"revision": "", "name": "x", "label": "X", "color": "#000000", "class": "durable"}},
		{"add empty name", "/api/hats", map[string]any{"revision": rev, "name": "", "label": "X", "color": "#000000", "class": "durable"}},
		{"add long name", "/api/hats", map[string]any{"revision": rev, "name": long(65), "label": "X", "color": "#000000", "class": "durable"}},
		{"add long label", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": long(101), "color": "#000000", "class": "durable"}},
		{"add long colour", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": "X", "color": "#0000000", "class": "durable"}},
		{"add control char", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": "a\u0007b", "color": "#000000", "class": "durable"}},
		{"add newline", "/api/hats", map[string]any{"revision": rev, "name": "x\ny", "label": "X", "color": "#000000", "class": "durable"}},
		{"add NUL", "/api/hats", map[string]any{"revision": rev, "name": "x\u0000", "label": "X", "color": "#000000", "class": "durable"}},
		{"edit nothing", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work"}},
		{"edit no revision", "/api/hats/edit", map[string]any{"hat": "work", "label": "W"}},
		{"edit empty hat", "/api/hats/edit", map[string]any{"revision": rev, "hat": "", "label": "W"}},
		{"edit long label", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": long(101)}},
		{"default no revision", "/api/default", map[string]any{"hat": "work"}},
		{"default empty hat", "/api/default", map[string]any{"revision": rev, "hat": ""}},
		{"startpage no revision", "/api/startpage", map[string]any{"value": "hats"}},
		{"startpage junk", "/api/startpage", map[string]any{"revision": rev, "value": "https://example.test"}},
		{"startpage empty", "/api/startpage", map[string]any{"revision": rev, "value": ""}},
		{"startpage case", "/api/startpage", map[string]any{"revision": rev, "value": "Hats"}},
	}
	for _, c := range cases {
		rr := e.call("POST", c.path, c.body)
		if rr.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d, want 422 (%s)", c.name, rr.Code, rr.Body)
		}
		if eb := decodeErr(t, rr); eb.Error == "" || eb.Kind != "invalid" {
			t.Errorf("%s: body %+v", c.name, eb)
		}
	}
	if after := len(e.b.callList()); after != before {
		t.Errorf("backend called by invalid requests: %v", e.b.callList()[before:])
	}
	// At the limits the request passes through.
	rr := e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": long(64), "label": long(64), "color": "#abcdef", "class": "durable"})
	if rr.Code != 200 {
		t.Errorf("at the limits: %d %s", rr.Code, rr.Body)
	}
}

// Methods.
func TestMethodsAndUnknownPaths(t *testing.T) {
	e := newEnv(t)
	e.login()
	type c struct{ method, path string }
	for _, x := range []c{
		{"PUT", "/api/launch"}, {"DELETE", "/api/hats"}, {"PATCH", "/api/default"}, {"OPTIONS", "/api/state"},
		{"HEAD", "/api/state"}, {"GET", "/api/launch"}, {"GET", "/api/hats"}, {"GET", "/api/session"},
		{"POST", "/api/state"}, {"TRACE", "/api/state"}, {"POST", "/"}, {"POST", "/app.js"}, {"PUT", "/style.css"},
		{"DELETE", "/"}, {"CONNECT", "/"},
	} {
		rr := e.call(x.method, x.path, "{}")
		if rr.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d, want 405", x.method, x.path, rr.Code)
		}
		if rr.Header().Get("Allow") == "" {
			t.Errorf("%s %s: no Allow header", x.method, x.path)
		}
		assertHeaders(t, x.method+" "+x.path, rr)
	}
	for _, p := range []string{"/api", "/api/", "/api/nothing", "/api/state/", "/api/hats/delete", "/api/hats/edit/", "/nothing", "/admin", "/api/launch/work"} {
		rr := e.call("GET", p, nil)
		if rr.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, rr.Code)
		}
		assertHeaders(t, "404 "+p, rr)
	}
	if e.b.mutations() != 0 {
		t.Errorf("a refused method changed something: %v", e.b.callList())
	}
}

// Control 8: only a configured hat; nothing else can be named.
func TestControl8_LaunchOnlyAConfiguredHat(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, name := range []string{"nothing", "WORK", "work ", "../work", "https://example.test", "--user-data-dir=/tmp/x", "work;id", "/Applications/Evil.app", "personal2"} {
		rr := e.call("POST", "/api/launch", map[string]string{"hat": name})
		if rr.Code != 404 && rr.Code != 422 {
			t.Errorf("hat %q: %d", name, rr.Code)
		}
	}
	for _, body := range []string{
		`{"hat":"work","url":"https://example.test"}`, `{"hat":"work","flags":["--no-sandbox"]}`,
		`{"hat":"work","path":"/tmp"}`, `{"hat":"work","class":"throwaway"}`, `{"hat":"work","args":[]}`,
	} {
		if rr := e.call("POST", "/api/launch", body); rr.Code != 400 {
			t.Errorf("body %s: %d, want 400", body, rr.Code)
		}
	}
	for _, c := range e.b.callList() {
		if strings.HasPrefix(c, "Launch") {
			t.Errorf("an unconfigured hat reached Launch: %s", c)
		}
	}
	if rr := e.call("POST", "/api/launch", map[string]string{"hat": "personal"}); rr.Code != 200 {
		t.Fatalf("configured hat: %d", rr.Code)
	}
	if fmt.Sprint(e.b.launched) != "[personal]" {
		t.Errorf("launched %v", e.b.launched)
	}
}

func TestControl8_CannotChangeClassNameOrRootThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	for path, bodies := range map[string][]map[string]any{
		"/api/hats/edit": {
			{"revision": rev, "hat": "work", "class": "throwaway"},
			{"revision": rev, "hat": "work", "name": "renamed"},
			{"revision": rev, "hat": "work", "label": "W", "profiles_root": "/tmp"},
			{"revision": rev, "hat": "work", "installation_id": "x"},
		},
		"/api/hats": {
			{"revision": rev, "name": "x", "label": "X", "color": "#000000", "class": "durable", "url": "https://example.test"},
			{"revision": rev, "name": "x", "label": "X", "color": "#000000", "class": "durable", "profile_dir": "/tmp/x"},
		},
		"/api/default":   {{"revision": rev, "hat": "work", "start_page": "hats"}},
		"/api/startpage": {{"revision": rev, "value": "hats", "url": "https://example.test"}},
	} {
		for _, b := range bodies {
			if rr := e.call("POST", path, b); rr.Code != 400 {
				t.Errorf("%s %v: %d, want 400", path, b, rr.Code)
			}
		}
	}
	if e.b.mutations() != 0 {
		t.Errorf("backend mutated: %v", e.b.callList())
	}
}

// Error mapping: stale 409, invalid 422, unknown 404, refused 409.
func TestBackendErrorsMapToStatusAndSentence(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	type tc struct {
		name string
		set  func()
		call func() (int, errBody)
		code int
		kind string
		text string
	}
	post := func(path string, body any) func() (int, errBody) {
		return func() (int, errBody) {
			rr := e.call("POST", path, body)
			return rr.Code, decodeErr(t, rr)
		}
	}
	cases := []tc{
		{"stale", func() { e.b.addErr = NewError(ErrStale, "Someone else changed the file.") }, post("/api/hats", map[string]any{"revision": rev, "name": "x", "label": "", "color": "#000000", "class": "durable"}), 409, "stale", "Someone else changed the file."},
		{"invalid", func() { e.b.addErr = NewError(ErrInvalid, "A hat name uses lowercase letters and digits.") }, post("/api/hats", map[string]any{"revision": rev, "name": "x", "label": "", "color": "#000000", "class": "durable"}), 422, "invalid", "A hat name uses lowercase letters and digits."},
		{"unknown", func() { e.b.editErr = NewError(ErrUnknownHat, "No hat called ghost.") }, post("/api/hats/edit", map[string]any{"revision": rev, "hat": "ghost", "label": "G"}), 404, "unknown_hat", "No hat called ghost."},
		{"refused", func() { e.b.defErr = NewError(ErrRefused, "The default must be a durable hat.") }, post("/api/default", map[string]any{"revision": rev, "hat": "untrusted"}), 409, "refused", "The default must be a durable hat."},
		{"wrapped stale", func() { e.b.spErr = fmt.Errorf("start page: %w", ErrStale) }, post("/api/startpage", map[string]any{"revision": rev, "value": "hats"}), 409, "stale", "reloaded"},
		{"bare invalid", func() { e.b.addErr = ErrInvalid }, post("/api/hats", map[string]any{"revision": rev, "name": "x", "label": "", "color": "#000000", "class": "durable"}), 422, "invalid", "not allowed"},
		{"bare refused", func() { e.b.defErr = ErrRefused }, post("/api/default", map[string]any{"revision": rev, "hat": "work"}), 409, "refused", "refused"},
		{"bare unknown", func() { e.b.editErr = ErrUnknownHat }, post("/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": "W"}), 404, "unknown_hat", "no such hat"},
	}
	for _, c := range cases {
		e.b.addErr, e.b.editErr, e.b.defErr, e.b.spErr = nil, nil, nil, nil
		c.set()
		code, eb := c.call()
		if code != c.code || eb.Kind != c.kind {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, eb.Kind, c.code, c.kind)
		}
		if !strings.Contains(eb.Error, c.text) {
			t.Errorf("%s: sentence %q lacks %q", c.name, eb.Error, c.text)
		}
	}
}

func TestStaleAnswerCarriesCurrentStateAndRealStalenessIsDetected(t *testing.T) {
	e := newEnv(t)
	e.login()
	old := e.state().Revision
	// Someone else (the terminal) changes the file.
	if _, err := e.b.SetStartPage(old, "hats"); err != nil {
		t.Fatal(err)
	}
	rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": old, "hat": "work", "label": "Typed by the user"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	eb := decodeErr(t, rr)
	if eb.Kind != "stale" || eb.State == nil || eb.State.StartPage != "hats" || eb.State.Revision == old {
		t.Errorf("stale body: %+v", eb)
	}
	if e.state().Hats[0].Label != "Work" {
		t.Error("the stale write went through")
	}
	// With the fresh revision the same edit works.
	rr = e.call("POST", "/api/hats/edit", map[string]any{"revision": eb.State.Revision, "hat": "work", "label": "Typed by the user"})
	if rr.Code != 200 || e.state().Hats[0].Label != "Typed by the user" {
		t.Errorf("retry: %d %s", rr.Code, rr.Body)
	}
}

func TestUnexpectedBackendErrorDoesNotLeakText(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.b.listErr = fmt.Errorf("open %s/secret-path/config.yaml: permission denied", otherHome)
	rr := e.call("GET", "/api/state", nil)
	if rr.Code != 500 {
		t.Fatalf("%d", rr.Code)
	}
	if strings.Contains(rr.Body.String(), "secret-path") || strings.Contains(rr.Body.String(), "/Users") {
		t.Errorf("internal error text reached the page: %s", rr.Body)
	}
	assertHeaders(t, "500", rr)
}

func TestLaunchFailureShowsTheReason(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.b.launchErr = NewError(errPlain, "Chrome is not installed at the expected place.")
	rr := e.call("POST", "/api/launch", map[string]string{"hat": "work"})
	if rr.Code != 500 {
		t.Fatalf("%d", rr.Code)
	}
	eb := decodeErr(t, rr)
	if eb.Kind != "launch" || !strings.Contains(eb.Error, "Chrome is not installed at the expected place.") {
		t.Errorf("%+v", eb)
	}
	e.b.launchErr = fmt.Errorf("fork/exec: no such file")
	rr = e.call("POST", "/api/launch", map[string]string{"hat": "work"})
	if eb := decodeErr(t, rr); eb.Kind != "launch" || !strings.Contains(eb.Error, "no such file") {
		t.Errorf("%+v", eb)
	}
	e.b.launchErr = NewError(ErrRefused, "That hat is in use.")
	rr = e.call("POST", "/api/launch", map[string]string{"hat": "work"})
	if rr.Code != 409 || decodeErr(t, rr).Kind != "refused" {
		t.Errorf("refused launch: %d %s", rr.Code, rr.Body)
	}
}

var errPlain = fmt.Errorf("plain")

// Control 7: text from the configuration is data, never markup.
func TestControl7_ScriptLabelStaysData(t *testing.T) {
	e := newEnv(t)
	e.login()
	payload := `<script>alert(1)</script>`
	rev := e.state().Revision
	rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": payload})
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body)
	}
	if strings.Contains(rr.Body.String(), "<script>") {
		t.Errorf("a raw tag in the answer: %s", rr.Body)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content type %q", ct)
	}
	if e.state().Hats[0].Label != payload {
		t.Error("label did not round trip as text")
	}
	if rr := e.call("GET", "/api/state", nil); strings.Contains(rr.Body.String(), "<") {
		t.Errorf("state holds a raw angle bracket: %s", rr.Body)
	}
}

func TestSuccessfulWritesReturnTheNewState(t *testing.T) {
	e := newEnv(t)
	e.login()
	post := func(path string, b map[string]any) State {
		b["revision"] = e.state().Revision
		rr := e.call("POST", path, b)
		if rr.Code != 200 {
			t.Fatalf("%s: %d %s", path, rr.Code, rr.Body)
		}
		assertHeaders(t, path, rr)
		var st State
		if err := jsonUnmarshal(rr.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := post("/api/hats", map[string]any{"name": "extra", "label": "Extra", "color": "#112233", "class": "throwaway"})
	if len(st.Hats) != 4 || st.Hats[3].Name != "extra" || st.Hats[3].Class != "throwaway" {
		t.Errorf("add: %+v", st)
	}
	st = post("/api/hats/edit", map[string]any{"hat": "extra", "color": "#445566"})
	if st.Hats[3].Color != "#445566" || st.Hats[3].Label != "Extra" {
		t.Errorf("edit colour only: %+v", st.Hats[3])
	}
	st = post("/api/default", map[string]any{"hat": "personal"})
	if st.DefaultHat != "personal" {
		t.Errorf("default: %+v", st)
	}
	st = post("/api/startpage", map[string]any{"value": "hats"})
	if st.StartPage != "hats" {
		t.Errorf("start page: %+v", st)
	}
	rr := e.call("POST", "/api/ping", "{}")
	if rr.Code != 204 {
		t.Errorf("ping: %d", rr.Code)
	}
	assertHeaders(t, "ping", rr)
}

// Every answer, in every class, carries the headers of control 6.
func TestControl6_HeadersOnEveryAnswer(t *testing.T) {
	e := newEnv(t)
	e.login()
	reqs := []func() *httptestRR{
		func() *httptestRR { return e.call("GET", "/", nil) },
		func() *httptestRR { return e.call("HEAD", "/", nil) },
		func() *httptestRR { return e.call("GET", "/app.js", nil) },
		func() *httptestRR { return e.call("GET", "/style.css", nil) },
		func() *httptestRR { return e.call("GET", "/icon.svg", nil) },
		func() *httptestRR { return e.call("GET", "/missing", nil) },
		func() *httptestRR { return e.call("GET", "/", nil, func(r *http.Request) { r.Host = "evil.test" }) },
		func() *httptestRR { return e.call("GET", "/api/state", nil) },
		func() *httptestRR { return e.call("GET", "/api/state", nil, without(SessionHeader)) },
		func() *httptestRR { return e.call("POST", "/api/launch", "{") },
		func() *httptestRR { return e.call("POST", "/api/launch", "{}", with("Origin", "null")) },
		func() *httptestRR { return e.call("POST", "/api/launch", "{}", with("Content-Type", "text/plain")) },
		func() *httptestRR { return e.call("POST", "/api/launch", strings.Repeat("x", MaxBody+5)) },
		func() *httptestRR { return e.call("PUT", "/api/launch", "{}") },
		func() *httptestRR { return e.call("POST", "/api/launch", map[string]string{"hat": "nope"}) },
		func() *httptestRR { return e.call("POST", "/api/launch", map[string]string{"hat": "work"}) },
		func() *httptestRR { return e.call("POST", "/api/ping", "{}") },
		func() *httptestRR { return e.call("POST", "/api/session", map[string]string{"ticket": "nope"}) },
	}
	for i, f := range reqs {
		rr := f()
		assertHeaders(t, fmt.Sprintf("request %d (%d)", i, rr.Code), rr)
	}
	// Including the ones that stop the server.
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket})
	assertHeaders(t, "ticket reuse", rr)
}
