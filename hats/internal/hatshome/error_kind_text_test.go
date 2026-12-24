package hatshome

import (
	"strings"
	"testing"
)

// ErrStale and ErrRefused carry their own text ("configuration changed since it was read",
// "change refused"). The page's server maps them by errors.Is to fixed sentences of its own
// and never shows the kind's text. Here the backend returns the bare kinds, and the answer
// holds the page's sentence and none of the kind's text. Control: a sentence the backend
// gives with the kind is shown as given.
func TestBareErrorKindsShowThePagesSentenceNotTheKindsText(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	add := map[string]any{"revision": rev, "name": "x", "label": "", "color": "#000000", "class": "durable"}
	def := map[string]any{"revision": rev, "hat": "work"}
	cases := []struct {
		name     string
		set      func()
		path     string
		body     map[string]any
		code     int
		kind     string
		sentence string
		kindText string
	}{
		{"stale", func() { e.b.addErr = ErrStale }, "/api/hats", add, 409, "stale",
			"The configuration changed since this page loaded it. It has been reloaded; check your entries and save again.",
			"configuration changed since it was read"},
		{"refused", func() { e.b.defErr = ErrRefused }, "/api/default", def, 409, "refused",
			"That change was refused.", "change refused"},
	}
	for _, c := range cases {
		e.b.addErr, e.b.defErr = nil, nil
		c.set()
		rr := e.call("POST", c.path, c.body)
		eb := decodeErr(t, rr)
		if rr.Code != c.code || eb.Kind != c.kind || eb.Error != c.sentence {
			t.Errorf("%s: %d %q %q, want %d %q %q", c.name, rr.Code, eb.Kind, eb.Error, c.code, c.kind, c.sentence)
		}
		if strings.Contains(rr.Body.String(), c.kindText) {
			t.Errorf("%s: the kind's own text %q reached the page: %s", c.name, c.kindText, rr.Body.String())
		}
	}
	// control: with a sentence of the backend's the page shows that sentence
	e.b.defErr = NewError(ErrRefused, "The default must be a durable hat.")
	rr := e.call("POST", "/api/default", def)
	if eb := decodeErr(t, rr); eb.Error != "The default must be a durable hat." {
		t.Errorf("control: %q", eb.Error)
	}
}
