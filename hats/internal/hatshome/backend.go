// Package hatshome serves the hats page: a landing view that opens a hat and a
// Manage view that changes the hats configuration. It listens only on the
// loopback address it is given, and it contacts nothing.
//
// The package knows the configuration only through the Backend interface. It
// does not import the editing package or the command package.
//
// Comments in this package refer to ten controls by number:
//
//  1. Loopback only: the server listens on the loopback address, IPv4 and IPv6, on
//     one port.
//  2. The Host header must match the page's own address and port exactly.
//  3. A one-time ticket opens a session: it is used once, expires after two minutes,
//     and a replay is refused. The page removes it from the address bar.
//  4. The session key travels in a header, never in a cookie or a URL, is compared
//     in constant time, and dies with the server.
//  5. Same origin only: Sec-Fetch-Site and Origin are checked, and no CORS header
//     is sent.
//  6. The static files are a fixed set that nothing in the request path can
//     extend, they hold no configuration text, and every answer carries a strict
//     Content-Security-Policy and the other security headers.
//  7. Request bodies are limited in size, must be JSON with no unknown field and
//     nothing after the value, and text from the configuration is shown as data,
//     never as markup. The http.Server has short timeouts.
//  8. Only a configured hat can be launched; the request names a hat and nothing
//     else.
//  9. The server stops after 15 minutes without use and after 12 hours in any
//     case. The page pings at least once a minute, and the limits are checked on
//     every request with a session key, so sleep or a changed clock cannot extend them.
//  10. Every sentence shown to the user or written to the log is plain text of at
//     most 300 characters, without control or invisible characters, home path,
//     address, or text that looks like a ticket or key.
package hatshome

import (
	"context"
	"errors"
)

// Hat is one configured hat as the page shows it.
type Hat struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Color string `json:"color"`
	Class string `json:"class"`
}

// State is everything the page shows. Revision identifies the configuration
// bytes it was read from; writes must quote it.
type State struct {
	Revision   string `json:"revision"`
	DefaultHat string `json:"default_hat"`
	StartPage  string `json:"start_page"`
	Hats       []Hat  `json:"hats"`
	// Notices are plain sentences the page shows next to its own messages, the
	// most important first, each on its own. The server cleans each one like an
	// error sentence (home folder, addresses and secret-like text removed, cut at
	// 300 characters) and keeps at most MaxNotices of them; a Backend keeps each
	// one short enough to arrive whole.
	Notices []string `json:"notices,omitempty"`
	// Capabilities and Version are filled in by the server, never by a
	// Backend: whatever a Backend puts here is replaced.
	Capabilities []Capability `json:"capabilities"`
	Version      string       `json:"version"`
	// MaxLabel is the longest label (in characters) the program accepts; the page
	// gives its inputs this limit. It is set by the server, never by a Backend.
	MaxLabel int `json:"max_label"`
	// PageHat is the hat this page was started for. It is set by the server from
	// the hat `blackbird hats home` named when it started the page, never by a
	// Backend and never from a request.
	PageHat *PageHat `json:"page_hat,omitempty"`
}

// PageHat is the hat a page was started for, as the page shows it: the name the
// server was started with, and the label and colour the configuration gives that
// hat now. Listed is false when the configuration no longer lists the hat; the
// label and colour are then empty.
type PageHat struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Color  string `json:"color"`
	Listed bool   `json:"listed"`
}

// Capability is one thing the page can show. The page builds its tabs from the
// list and ignores ids it does not know.
type Capability struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// MaxNotices is the most notices a state carries.
const MaxNotices = 5

// StateVersion is the version of the state the page receives.
const StateVersion = "1"

// capabilities is the one capability of this release.
func capabilities() []Capability { return []Capability{{ID: "hats", Title: "Hats"}} }

// decorate returns st with the server's own capabilities and version.
func decorate(st State) State {
	st.Capabilities = capabilities()
	var ns []string
	for _, n := range st.Notices {
		if s := sentence(n); s != "" && len(ns) < MaxNotices {
			ns = append(ns, s)
		}
	}
	st.Notices = ns
	st.Version = StateVersion
	st.MaxLabel = maxLabel
	st.PageHat = nil
	return st
}

// decorate returns st as decorate does, with the hat this page was started for.
// The name is the server's own; only the label and colour come from the state.
func (s *Server) decorate(st State) State {
	st = decorate(st)
	ph := &PageHat{Name: s.hat}
	for _, h := range st.Hats {
		if h.Name == s.hat {
			ph.Label, ph.Color, ph.Listed = h.Label, h.Color, true
			break
		}
	}
	st.PageHat = ph
	return st
}

// NewHat is the request to add a hat.
type NewHat struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Color string `json:"color"`
	Class string `json:"class"`
}

// Backend is what the page needs from the configuration.
type Backend interface {
	List() (State, error)
	// Launch opens the hat. The sentences it returns (for example that a hat was kept and
	// not emptied) go in the answer to this launch when it succeeds.
	Launch(ctx context.Context, hat string) (notices []string, err error)
	Add(rev string, h NewHat) (State, error)
	Edit(rev, hat string, label, color *string) (State, error)
	SetDefault(rev, hat string) (State, error)
	SetStartPage(rev, value string) (State, error)
}

// Error kinds a Backend reports. The server maps them to 409, 422, 404 and 409.
var (
	ErrStale      = errors.New("configuration changed since it was read")
	ErrInvalid    = errors.New("invalid request")
	ErrUnknownHat = errors.New("unknown hat")
	ErrRefused    = errors.New("change refused")
)

// Error carries one of the kinds above with a plain sentence the page shows.
type Error struct {
	Kind error
	Msg  string
}

// NewError returns an error of the given kind whose text is msg.
func NewError(kind error, msg string) error { return &Error{Kind: kind, Msg: msg} }

func (e *Error) Error() string        { return e.Msg }
func (e *Error) Is(target error) bool { return target == e.Kind }
