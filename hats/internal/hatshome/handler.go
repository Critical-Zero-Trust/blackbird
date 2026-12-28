package hatshome

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed web/index.html web/app.js web/style.css web/icon.svg
var webFS embed.FS

// csp is the Content-Security-Policy of control 6 (see the list in the package comment), word for word.
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

type staticFile struct {
	body []byte
	ctyp string
}

// staticFiles is the whole static surface: exact paths, nothing computed from
// the request, so no path can reach any other file.
var staticFiles = func() map[string]staticFile {
	read := func(name string) []byte {
		b, err := webFS.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		return b
	}
	return map[string]staticFile{
		"/":          {read("index.html"), "text/html; charset=utf-8"},
		"/app.js":    {read("app.js"), "text/javascript; charset=utf-8"},
		"/style.css": {read("style.css"), "text/css; charset=utf-8"},
		"/icon.svg":  {read("icon.svg"), "image/svg+xml"},
	}
}()

func setSecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Origin-Agent-Cluster", "?1")
	h.Set("Cache-Control", "no-store")
}

type errBody struct {
	Error string `json:"error"`
	Kind  string `json:"kind"`
	State *State `json:"state,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status, b = http.StatusInternalServerError, []byte(`{"error":"The answer could not be written.","kind":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

func fail(w http.ResponseWriter, status int, kind, msg string) {
	writeJSON(w, status, errBody{Error: msg, Kind: kind})
}

type route struct {
	method  string
	needKey bool
	h       func(s *Server, w http.ResponseWriter, r *http.Request)
}

var routes = map[string]route{
	"/api/session":   {http.MethodPost, false, (*Server).apiSession},
	"/api/state":     {http.MethodGet, true, (*Server).apiState},
	"/api/ping":      {http.MethodPost, true, (*Server).apiPing},
	"/api/launch":    {http.MethodPost, true, (*Server).apiLaunch},
	"/api/hats":      {http.MethodPost, true, (*Server).apiAdd},
	"/api/hats/edit": {http.MethodPost, true, (*Server).apiEdit},
	"/api/default":   {http.MethodPost, true, (*Server).apiDefault},
	"/api/startpage": {http.MethodPost, true, (*Server).apiStartPage},
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w.Header())
	// Every answer closes its connection unless the request shows a valid key
	// (below), so that nobody can hold connections open cheaply.
	w.Header().Set("Connection", "close")

	// Control 2: the Host header must be exactly the page's own name and port.
	if r.Host != s.host || (r.URL.Host != "" && r.URL.Host != s.host) {
		fail(w, http.StatusMisdirectedRequest, "host", "This address is not served here.")
		return
	}

	if f, ok := staticFiles[r.URL.Path]; ok {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, http.StatusMethodNotAllowed, "method", "This address only answers GET.")
			return
		}
		w.Header().Set("Content-Type", f.ctyp)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(f.body)
		return
	}

	rt, ok := routes[r.URL.Path]
	if !ok {
		fail(w, http.StatusNotFound, "not_found", "There is nothing at this address.")
		return
	}
	if r.Method != rt.method {
		w.Header().Set("Allow", rt.method)
		fail(w, http.StatusMethodNotAllowed, "method", "This address does not answer "+safeMethod(r.Method)+".")
		return
	}

	// Control 5: same-origin only. Sec-Fetch-Site, when sent, must say so;
	// Origin is required on POST and must be the page's own when sent.
	for _, v := range r.Header["Sec-Fetch-Site"] {
		if v != "same-origin" {
			fail(w, http.StatusForbidden, "origin", "This request did not come from the page.")
			return
		}
	}
	origin, hasOrigin := r.Header["Origin"]
	if rt.method == http.MethodPost && !hasOrigin {
		fail(w, http.StatusForbidden, "origin", "This request did not come from the page.")
		return
	}
	if hasOrigin && (len(origin) != 1 || origin[0] != s.origin) {
		fail(w, http.StatusForbidden, "origin", "This request did not come from the page.")
		return
	}

	// Control 4: the session key, in a header, compared in constant time.
	if rt.needKey {
		if !s.keyOK(r.Header.Get(SessionHeader)) {
			fail(w, http.StatusUnauthorized, "session", "This page has no valid session. Run `blackbird hats home` again.")
			return
		}
		// Control 9: the limits are checked on every request, so a sleeping
		// Mac or a changed clock cannot extend them.
		if reason := s.limitReason(s.now()); reason != "" {
			s.requestStop(reason)
			fail(w, http.StatusUnauthorized, "session", "This session has ended. Run `blackbird hats home` again.")
			return
		}
		s.touch()
		w.Header().Del("Connection")
		markAuthed(r)
	}
	rt.h(s, w, r)
}

func safeMethod(m string) string {
	if len(m) > 16 {
		m = m[:16]
	}
	for _, c := range m {
		if c < 'A' || c > 'Z' {
			return "this method"
		}
	}
	return m
}

func (s *Server) keyOK(got string) bool {
	s.mu.Lock()
	key := s.key
	if s.stopped {
		key = ""
	}
	s.mu.Unlock()
	if key == "" || got == "" {
		return false
	}
	return secretEqual(got, key)
}

// live is the last check before a request reaches the backend, made under the
// same lock that a stop takes: once a stop is asked for, no request starts. A
// change that has already passed this point, or is waiting for the file inside
// the backend, may finish; the Backend interface gives no way to take it back.
func (s *Server) live(w http.ResponseWriter, r *http.Request) bool {
	if !s.keyOK(r.Header.Get(SessionHeader)) {
		fail(w, http.StatusUnauthorized, "session", "This session has ended. Run `blackbird hats home` again.")
		return false
	}
	return true
}

// decode reads a JSON object body under control 7: JSON content type, at most
// MaxBody bytes, no unknown field, nothing after the value.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "content_type", "The request must be JSON.")
		return false
	}
	if cs, ok := params["charset"]; ok && !strings.EqualFold(cs, "utf-8") {
		fail(w, http.StatusUnsupportedMediaType, "content_type", "The request must be UTF-8 JSON.")
		return false
	}
	if r.ContentLength > MaxBody {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	bad := func(err error) bool {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
		} else {
			fail(w, http.StatusBadRequest, "bad_request", "The request is not the JSON the page sends.")
		}
		return false
	}
	if err := dec.Decode(v); err != nil {
		return bad(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			err = errors.New("trailing data")
		}
		return bad(err)
	}
	// Control 4: the key dies with the server, also for a request whose body
	// was still arriving when the stop was asked for.
	if r.URL.Path != "/api/session" && !s.keyOK(r.Header.Get(SessionHeader)) {
		fail(w, http.StatusUnauthorized, "session", "This session has ended. Run `blackbird hats home` again.")
		return false
	}
	return true
}

// MaxLabelRunes is the longest label (a hat's display name) in characters. It is the
// one place the limit is written: the editing package uses it for what it accepts, and
// the page is told it in the state, so the inputs and the messages never name another.
const MaxLabelRunes = 64

// text limits (control 7: the page's inputs are bounded before the backend sees them).
const launchPrefix = "The hat did not open: "

const (
	maxName  = 64
	maxLabel = MaxLabelRunes
	maxColor = 32
	maxRev   = 128
)

// labelTooLong is what the page says for a label over the limit; the number is the
// one the editor enforces.
var labelTooLong = "The label is too long: use at most " + strconv.Itoa(maxLabel) + " characters."

func plainText(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			return false
		}
	}
	return true
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func invalid(w http.ResponseWriter, msg string) {
	fail(w, http.StatusUnprocessableEntity, "invalid", msg)
}

// mapErr turns a backend error into the answer: stale 409,
// invalid 422, unknown hat 404, refused 409, anything else 500. The text is the
// backend's own sentence when it gave one, else a fixed one. A stale answer
// carries the current state so the page can reload it and keep what was typed.
func (s *Server) mapErr(w http.ResponseWriter, err error) {
	var be *Error
	msg := ""
	if errors.As(err, &be) {
		msg = sentence(be.Msg)
	}
	pick := func(def string) string {
		if msg != "" {
			return msg
		}
		return def
	}
	switch {
	case errors.Is(err, ErrStale):
		body := errBody{Error: pick("The configuration changed since this page loaded it. It has been reloaded; check your entries and save again."), Kind: "stale"}
		if st, lerr := s.backend.List(); lerr == nil {
			st = s.decorate(st)
			body.State = &st
		}
		writeJSON(w, http.StatusConflict, body)
	case errors.Is(err, ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "invalid", pick("That change is not allowed."))
	case errors.Is(err, ErrUnknownHat):
		fail(w, http.StatusNotFound, "unknown_hat", pick("There is no such hat."))
	case errors.Is(err, ErrRefused):
		fail(w, http.StatusConflict, "refused", pick("That change was refused."))
	default:
		s.logf("backend error: " + sentence(err.Error()))
		fail(w, http.StatusInternalServerError, "internal", "The configuration could not be read or changed.")
	}
}

// clip cuts s to at most n characters, the three dots included, at a whole
// character and never between a character and its combining marks.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := n - 3
	// Never cut between a character and its combining marks.
	for cut > 0 && unicode.Is(unicode.M, r[cut]) {
		cut--
	}
	return string(r[:cut]) + "..."
}

func (s *Server) apiSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ticket string `json:"ticket"`
		// Hat, when sent, names the hat the ticket is presented for. It must be
		// the hat the ticket was issued for. It never changes the page's hat.
		Hat *string `json:"hat"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	match := secretEqual(req.Ticket, s.ticket)
	if !match {
		s.mu.Unlock()
		fail(w, http.StatusUnauthorized, "ticket", "That ticket is not the one this page was started with.")
		return
	}
	// The ticket is bound to the hat it was issued for. A request for another hat
	// is refused and does not use the ticket up.
	if req.Hat != nil && *req.Hat != s.hat {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "ticket_hat", "That ticket was issued for another hat. Run `blackbird hats home` with the hat you want.")
		return
	}
	// Control 3: one use, two minutes. A replay of a used ticket is refused
	// and leaves the running session alone. An unused ticket past its time
	// ends the server, since nobody can log in any more.
	if s.ticketUsed {
		s.mu.Unlock()
		fail(w, http.StatusGone, "ticket_used", "This link was already used. Run `blackbird hats home` again.")
		return
	}
	if s.stopped {
		s.mu.Unlock()
		fail(w, http.StatusGone, "ticket_used", "The hats page has stopped. Run `blackbird hats home` again.")
		return
	}
	if exceeded(s.now(), s.started, s.ttl) {
		s.mu.Unlock()
		fail(w, http.StatusGone, "ticket_used", "This link has expired. Run `blackbird hats home` again.")
		s.requestStop("ticket")
		return
	}
	key, err := randomToken()
	if err != nil {
		s.mu.Unlock()
		fail(w, http.StatusInternalServerError, "internal", "A session key could not be made.")
		return
	}
	s.ticketUsed = true
	s.key = key
	s.mu.Unlock()
	s.removeOpener()
	s.touch()
	markAuthed(r)
	w.Header().Del("Connection")
	s.logf("hats page session started")
	writeJSON(w, http.StatusOK, map[string]string{"key": key})
}

func (s *Server) apiPing(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if !s.decode(w, r, &req) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiState(w http.ResponseWriter, r *http.Request) {
	if !s.live(w, r) {
		return
	}
	st, err := s.backend.List()
	if err != nil {
		s.mapErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.decorate(st))
}

func (s *Server) hatExists(name string) (bool, error) {
	st, err := s.backend.List()
	if err != nil {
		return false, err
	}
	for _, h := range st.Hats {
		if h.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// apiLaunch is control 8: the request names a hat and nothing else, and the
// hat must be one the configuration lists now.
func (s *Server) apiLaunch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hat string `json:"hat"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	if !plainText(req.Hat, maxName) || req.Hat == "" {
		invalid(w, "Choose a hat from the list.")
		return
	}
	if !s.live(w, r) {
		return
	}
	ok, err := s.hatExists(req.Hat)
	if err != nil {
		s.mapErr(w, err)
		return
	}
	if !ok {
		fail(w, http.StatusNotFound, "unknown_hat", "There is no such hat.")
		return
	}
	if !s.live(w, r) {
		return
	}
	notes, err := s.backend.Launch(r.Context(), req.Hat)
	if err != nil {
		var be *Error
		switch {
		case errors.Is(err, ErrUnknownHat), errors.Is(err, ErrRefused), errors.Is(err, ErrInvalid), errors.Is(err, ErrStale):
			s.mapErr(w, err)
		case errors.As(err, &be):
			fail(w, http.StatusInternalServerError, "launch", launchPrefix+sentenceN(be.Msg, 300-len([]rune(launchPrefix))))
		default:
			s.logf("launch error: " + sentence(err.Error()))
			fail(w, http.StatusInternalServerError, "launch", launchPrefix+sentenceN(err.Error(), 300-len([]rune(launchPrefix))))
		}
		return
	}
	ans := map[string]any{"launched": req.Hat}
	var ns []string
	for _, n := range notes {
		if c := sentence(n); c != "" && len(ns) < MaxNotices {
			ns = append(ns, c)
		}
	}
	if len(ns) > 0 {
		ans["notices"] = ns
	}
	writeJSON(w, http.StatusOK, ans)
}

func (s *Server) writeState(w http.ResponseWriter, st State, err error) {
	if err != nil {
		s.mapErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.decorate(st))
}

func checkRev(w http.ResponseWriter, rev string) bool {
	if rev == "" || !plainText(rev, maxRev) {
		invalid(w, "The page did not say which version of the configuration it saw. Reload the page.")
		return false
	}
	return true
}

func (s *Server) apiAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string `json:"revision"`
		NewHat
	}
	if !s.decode(w, r, &req) {
		return
	}
	if !checkRev(w, req.Revision) {
		return
	}
	if utf8.RuneCountInString(req.Label) > maxLabel {
		invalid(w, labelTooLong)
		return
	}
	if req.Name == "" || !plainText(req.Name, maxName) || !plainText(req.Label, maxLabel) || !hexColor.MatchString(req.Color) || !plainText(req.Class, 16) {
		invalid(w, "The name, label or colour is not acceptable.")
		return
	}
	if !s.live(w, r) {
		return
	}
	st, err := s.backend.Add(req.Revision, req.NewHat)
	s.writeState(w, st, err)
}

func (s *Server) apiEdit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string  `json:"revision"`
		Hat      string  `json:"hat"`
		Label    *string `json:"label"`
		Color    *string `json:"color"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	if !checkRev(w, req.Revision) {
		return
	}
	if req.Hat == "" || !plainText(req.Hat, maxName) {
		invalid(w, "Choose a hat from the list.")
		return
	}
	if req.Label == nil && req.Color == nil {
		invalid(w, "There is nothing to change.")
		return
	}
	if req.Label != nil && utf8.RuneCountInString(*req.Label) > maxLabel {
		invalid(w, labelTooLong)
		return
	}
	if (req.Label != nil && !plainText(*req.Label, maxLabel)) || (req.Color != nil && !hexColor.MatchString(*req.Color)) {
		invalid(w, "The label or colour is not acceptable.")
		return
	}
	if !s.live(w, r) {
		return
	}
	st, err := s.backend.Edit(req.Revision, req.Hat, req.Label, req.Color)
	s.writeState(w, st, err)
}

func (s *Server) apiDefault(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string `json:"revision"`
		Hat      string `json:"hat"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	if !checkRev(w, req.Revision) {
		return
	}
	if req.Hat == "" || !plainText(req.Hat, maxName) {
		invalid(w, "Choose a hat from the list.")
		return
	}
	if !s.live(w, r) {
		return
	}
	st, err := s.backend.SetDefault(req.Revision, req.Hat)
	s.writeState(w, st, err)
}

func (s *Server) apiStartPage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string `json:"revision"`
		Value    string `json:"value"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	if !checkRev(w, req.Revision) {
		return
	}
	if req.Value != "browser" && req.Value != "hats" {
		invalid(w, "The start page is either the browser's own new tab or the hats page.")
		return
	}
	if !s.live(w, r) {
		return
	}
	st, err := s.backend.SetStartPage(req.Revision, req.Value)
	s.writeState(w, st, err)
}

var (
	secretLike = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`)
	addrLike   = regexp.MustCompile(`(?i)(https?|file)://\S+|\S*\.localhost\S*|\[?::1\]?:\d+|127\.0\.0\.1(:\d+)?`)
	homeLike   = regexp.MustCompile(`(/Users|/home)/[^/\s]+`)
)

// sentence turns text from the backend or the browser launch into one plain
// sentence for the page and the log (control 10): at most 300 characters, no
// control, bidirectional or zero-width character, no home path, no address and
// nothing that looks like a ticket or key.
func sentence(msg string) string { return sentenceN(msg, 300) }

// sentenceN is sentence cut to n characters.
func sentenceN(msg string, n int) string {
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		msg = strings.ReplaceAll(msg, home, "~")
	}
	msg = homeLike.ReplaceAllString(msg, "~")
	msg = addrLike.ReplaceAllString(msg, "(address)")
	msg = secretLike.ReplaceAllString(msg, "(removed)")
	var b strings.Builder
	space := false
	for _, c := range msg {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) || unicode.IsSpace(c) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(c)
	}
	return clip(b.String(), n)
}
