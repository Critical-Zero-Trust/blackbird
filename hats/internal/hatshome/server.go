package hatshome

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Limits of control 9 (see the list in the package comment) and of the server. An open page tab asks every minute and each
// request counts as use, so DefaultIdle runs from the closing of the last tab, and DefaultMaxAge ends
// a server whose tab stays open.
const (
	DefaultIdle      = 15 * time.Minute
	DefaultTicketTTL = 2 * time.Minute
	DefaultMaxAge    = 12 * time.Hour

	// MaxBody is the largest request body accepted.
	MaxBody = 16 << 10

	// DefaultMaxConns is the number of open connections above which the oldest
	// connection that has not shown a valid session key is closed.
	DefaultMaxConns = 256

	// SessionHeader carries the session key.
	SessionHeader = "X-Blackbird-Session"

	// wakeEvery is the longest the idle watcher sleeps, so that a sleeping Mac
	// or a changed clock is noticed within a minute.
	wakeEvery = time.Minute
)

// Clock is the time source. Tests replace it.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Options configures a Server.
type Options struct {
	// Listeners are the loopback listeners, see Listen: 127.0.0.1 and, when
	// the Mac has it, [::1], on the same port.
	Listeners []net.Listener
	// Name is the page's host label from NewName. The page's address is
	// http://<Name>.localhost:<port>/ .
	Name string
	// Ticket is the one-time ticket the page exchanges for a session key
	// (see NewTicket). It is never logged.
	Ticket string
	// Hat is the name of the hat that `blackbird hats home` started Chrome in
	// for this page. The ticket is issued for this hat: a session request that
	// names another hat is refused, and the page shows this hat, never one a
	// request names. Nothing a request sends can change it.
	Hat     string
	Backend Backend
	// OpenerPath is the file from WriteOpener, if any. The server deletes it
	// when the ticket is used, when the ticket expires and when it stops.
	OpenerPath string
	// Idle is the time without an authenticated request after which the
	// server stops. Zero means DefaultIdle.
	Idle time.Duration
	// MaxAge is the longest the server runs. Zero means DefaultMaxAge.
	MaxAge time.Duration
	// TicketTTL is how long the ticket can be exchanged, counted from New.
	// Zero means DefaultTicketTTL.
	TicketTTL time.Duration
	// Clock is the time source; nil means the real one.
	Clock Clock
	// MaxConns overrides DefaultMaxConns (tests).
	MaxConns int
	// Log receives short status lines, never a ticket, a key or an address.
	Log func(msg string)
}

// Server serves the hats page.
type Server struct {
	lns     []net.Listener
	backend Backend
	clock   Clock
	idle    time.Duration
	maxAge  time.Duration
	ttl     time.Duration
	logf    func(string)

	port   string
	host   string // exact Host header value required
	origin string // exact Origin the page has

	tracker *connTracker
	started time.Time
	opener  string
	openOne sync.Once

	hat string // the hat this page and its ticket were started for; never changed

	mu         sync.Mutex
	ticket     string
	ticketUsed bool
	key        string
	stopped    bool // set under mu together with clearing the key
	lastActive time.Time

	stopOnce sync.Once
	stop     chan struct{}
	reason   string
}

// New checks the options and returns a Server. It does not start serving.
func New(o Options) (*Server, error) {
	if len(o.Listeners) == 0 || len(o.Listeners) > 2 {
		return nil, errors.New("hatshome: one or two listeners are needed")
	}
	if o.Backend == nil {
		return nil, errors.New("hatshome: no backend")
	}
	if !validTicketText(o.Ticket) {
		return nil, errors.New("hatshome: ticket must be 32 to 128 characters of letters, digits, '-' and '_'")
	}
	if !validName(o.Name) {
		return nil, errors.New("hatshome: name must come from NewName")
	}
	if o.Hat == "" || !plainText(o.Hat, maxName) {
		return nil, errors.New("hatshome: the hat the page is started for must be named")
	}
	port, err := checkListeners(o.Listeners)
	if err != nil {
		return nil, err
	}
	s := &Server{
		backend: o.Backend,
		clock:   o.Clock,
		idle:    o.Idle,
		maxAge:  o.MaxAge,
		ttl:     o.TicketTTL,
		logf:    o.Logf(),
		ticket:  o.Ticket,
		hat:     o.Hat,
		opener:  o.OpenerPath,
		stop:    make(chan struct{}),
	}
	maxConns := o.MaxConns
	if maxConns <= 0 {
		maxConns = DefaultMaxConns
	}
	s.tracker = &connTracker{max: maxConns}
	for _, l := range o.Listeners {
		s.lns = append(s.lns, &limitListener{Listener: l, t: s.tracker})
	}
	if s.clock == nil {
		s.clock = realClock{}
	}
	if s.idle <= 0 {
		s.idle = DefaultIdle
	}
	if s.maxAge <= 0 {
		s.maxAge = DefaultMaxAge
	}
	if s.ttl <= 0 {
		s.ttl = DefaultTicketTTL
	}
	s.port = strconv.Itoa(port)
	s.host = o.Name + ".localhost:" + s.port
	s.origin = "http://" + s.host
	s.started = s.clock.Now()
	s.lastActive = s.started
	return s, nil
}

// Logf returns the log function or a no-op.
func (o Options) Logf() func(string) {
	if o.Log == nil {
		return func(string) {}
	}
	return o.Log
}

func checkListeners(ls []net.Listener) (int, error) {
	port := 0
	seen4, seen6 := false, false
	for _, l := range ls {
		ta, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			return 0, errors.New("hatshome: listener is not a TCP listener")
		}
		if ta.Zone != "" || ta.Port == 0 {
			return 0, fmt.Errorf("hatshome: listener must be bound to a loopback address on a port, not %s", ta)
		}
		switch {
		case ta.IP.To4() != nil && ta.IP.To4().Equal(net.IPv4(127, 0, 0, 1)):
			if seen4 {
				return 0, errors.New("hatshome: two IPv4 listeners")
			}
			seen4 = true
		case ta.IP.To4() == nil && ta.IP.Equal(net.IPv6loopback):
			if seen6 {
				return 0, errors.New("hatshome: two IPv6 listeners")
			}
			seen6 = true
		default:
			return 0, fmt.Errorf("hatshome: listener must be bound to 127.0.0.1 or [::1], not %s", ta)
		}
		if port != 0 && port != ta.Port {
			return 0, errors.New("hatshome: the listeners must share one port")
		}
		port = ta.Port
	}
	return port, nil
}

// connTracker holds the number of open connections at max, over all
// listeners. It never makes a new connection wait. When it is full it closes the
// oldest connection that has made no authenticated request, so the page can
// always get in; a connection that holds a valid session key is never chosen. A
// new connection is refused only if every open one is authenticated.
type connTracker struct {
	mu    sync.Mutex
	max   int
	conns []*trackedConn // oldest first
}

type trackedConn struct {
	net.Conn
	t      *connTracker
	authed atomic.Bool
	once   sync.Once
}

// add registers c, making room if it must. It returns nil if c was refused.
func (t *connTracker) add(c net.Conn) *trackedConn {
	tc := &trackedConn{Conn: c, t: t}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.conns) >= t.max {
		victim := -1
		for i, o := range t.conns {
			if !o.authed.Load() {
				victim = i
				break
			}
		}
		if victim < 0 {
			_ = c.Close()
			return nil
		}
		old := t.conns[victim]
		t.conns = append(t.conns[:victim], t.conns[victim+1:]...)
		_ = old.Conn.Close()
	}
	t.conns = append(t.conns, tc)
	return tc
}

func (t *connTracker) remove(tc *trackedConn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, o := range t.conns {
		if o == tc {
			t.conns = append(t.conns[:i], t.conns[i+1:]...)
			return
		}
	}
}

func (t *connTracker) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.conns)
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.t.remove(c) })
	return err
}

// limitListener hands out tracked connections. Accept never waits for a slot,
// and returns as soon as the listener is closed.
type limitListener struct {
	net.Listener
	t *connTracker
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if tc := l.t.add(c); tc != nil {
			return tc, nil
		}
	}
}

type connKeyType struct{}

var connKey connKeyType

// markAuthed records that the connection behind r has shown a valid key.
func markAuthed(r *http.Request) {
	if tc, ok := r.Context().Value(connKey).(*trackedConn); ok {
		tc.authed.Store(true)
	}
}

// Handler returns the handler, for tests that do not need a listener.
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serveHTTP) }

// Hat is the name of the hat the page was started for (Options.Hat).
func (s *Server) Hat() string { return s.hat }

// URL is the page's address without the ticket.
func (s *Server) URL() string { return s.origin + "/" }

// Reason says why the server stopped: "context", "idle", "max-age", "ticket" or
// a listener error. It is empty while the server runs.
func (s *Server) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

func (s *Server) newHTTPServer() *http.Server {
	return &http.Server{
		Handler: s.Handler(),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, connKey, c)
		},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
		// Go's own default. A smaller limit would let any page on another
		// local port, through cookies that ignore ports, make this one
		// unloadable.
		MaxHeaderBytes: 1 << 20,
		ErrorLog:       log.New(io.Discard, "", 0),
	}
}

func (s *Server) now() time.Time { return s.clock.Now() }

// exceeded says whether limit has passed since base, by the running clock or by
// the wall clock, or whether the wall clock has been moved back by as much. A
// sleeping Mac stops the first and not the second; a changed clock moves the
// second and not the first; either is enough.
func exceeded(now, base time.Time, limit time.Duration) bool {
	return exceededDeltas(now.Sub(base), now.Round(0).Sub(base.Round(0)), limit)
}

// exceededDeltas takes the two readings: running is the elapsed time by the
// running clock (it stands still while the Mac sleeps), wall by the wall clock.
func exceededDeltas(running, wall, limit time.Duration) bool {
	return running >= limit || wall >= limit || wall <= -limit
}

func (s *Server) touch() {
	s.mu.Lock()
	s.lastActive = s.now()
	s.mu.Unlock()
}

// limitReason names the limit that has passed, or "". Called on every
// authenticated request and by the watcher.
func (s *Server) limitReason(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case exceeded(now, s.started, s.maxAge):
		return "max-age"
	case exceeded(now, s.lastActive, s.idle):
		return "idle"
	case !s.ticketUsed && exceeded(now, s.started, s.ttl):
		return "ticket"
	}
	return ""
}

// requestStop ends the server. The session key is cleared at once, so no
// request that is still arriving can succeed, and the opener file is removed.
func (s *Server) requestStop(reason string) {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.reason = reason
		s.stopped = true
		s.key = ""
		s.mu.Unlock()
		s.removeOpener()
		close(s.stop)
	})
}

func (s *Server) removeOpener() {
	s.openOne.Do(func() {
		if s.opener != "" {
			RemoveOpener(s.opener)
		}
	})
}

// wait is how long the watcher may sleep.
func (s *Server) wait(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := wakeEvery
	left := func(base time.Time, limit time.Duration) {
		if r := limit - now.Sub(base); r < d {
			d = r
		}
	}
	left(s.started, s.maxAge)
	left(s.lastActive, s.idle)
	if !s.ticketUsed {
		left(s.started, s.ttl)
	}
	if d < time.Millisecond {
		d = time.Millisecond
	}
	return d
}

// Serve serves until the context ends, a limit passes (idle, age, an unused
// ticket) or a listener fails. It then shuts down and returns nil, or the
// listener's error.
func (s *Server) Serve(ctx context.Context) error {
	hs := s.newHTTPServer()
	errc := make(chan error, len(s.lns))
	for _, l := range s.lns {
		go func(l net.Listener) { errc <- hs.Serve(l) }(l)
	}

	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		for {
			now := s.now()
			if r := s.limitReason(now); r != "" {
				s.requestStop(r)
				return
			}
			select {
			case <-s.clock.After(s.wait(now)):
			case <-s.stop:
				return
			case <-ctx.Done():
				return
			}
		}
	}()

	var result error
	select {
	case <-ctx.Done():
		s.requestStop("context")
	case <-s.stop:
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			result = err
			s.requestStop("listener error")
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		_ = hs.Close()
	}
	<-watchDone
	s.removeOpener()
	s.logf("hats page stopped: " + s.Reason())
	return result
}

// ---- opener file ----------------------------------------------------------

// Address returns the page's address with the ticket in the fragment.
func Address(name string, port int, ticket string) string {
	return "http://" + name + ".localhost:" + strconv.Itoa(port) + "/#" + ticket
}

// Port returns the port the listeners share.
func Port(ls []net.Listener) (int, error) { return checkListeners(ls) }

// WriteOpener writes the small page that forwards to address, mode 0600, in a
// new 0700 folder under the user's temporary folder, and returns its path. The
// caller gives Chrome this path, never the address, because other accounts can
// read a program's arguments. The page has no script; its own policy allows
// nothing, it sends no referrer, it forwards with a meta refresh and offers a
// plain link as a fallback.
func WriteOpener(address string) (string, error) {
	cleanOpeners(os.TempDir(), os.Getuid(), time.Now(), openerMaxAge)
	dir, err := os.MkdirTemp("", "bbhats-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	p := filepath.Join(dir, "open.html")
	if err := os.WriteFile(p, []byte(openerHTML(address)), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return p, nil
}

// RemoveOpener deletes a file made by WriteOpener and its folder.
func RemoveOpener(path string) {
	if filepath.Base(path) != "open.html" || !startsWithBB(filepath.Base(filepath.Dir(path))) {
		return
	}
	_ = os.Remove(path)
	_ = os.Remove(filepath.Dir(path))
}

func startsWithBB(s string) bool { return len(s) > 7 && s[:7] == "bbhats-" }

const openerMaxAge = 10 * time.Minute

var openerDirName = regexp.MustCompile(`^bbhats-[0-9]{1,20}$`)

// cleanOpeners removes the opener folders of earlier runs that were killed
// before they could clean up. It touches only real folders (not links) of the
// exact name MkdirTemp gives, owned by uid, older than maxAge, that hold nothing
// but a regular file called open.html. Errors are ignored.
func cleanOpeners(tmp string, uid int, now time.Time, maxAge time.Duration) {
	ents, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !openerDirName.MatchString(e.Name()) {
			continue
		}
		dir := filepath.Join(tmp, e.Name())
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || now.Sub(fi.ModTime()) < maxAge {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
			continue
		}
		inner, err := os.ReadDir(dir)
		if err != nil || len(inner) > 1 {
			continue
		}
		if len(inner) == 1 {
			f, err := os.Lstat(filepath.Join(dir, inner[0].Name()))
			if err != nil || inner[0].Name() != "open.html" || !f.Mode().IsRegular() {
				continue
			}
			if os.Remove(filepath.Join(dir, "open.html")) != nil {
				continue
			}
		}
		_ = os.Remove(dir)
	}
}
