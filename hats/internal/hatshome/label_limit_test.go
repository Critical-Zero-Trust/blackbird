package hatshome

import (
	"net/http"
	"strings"
	"testing"
)

// One limit for a label, stated once (MaxLabelRunes) and used by the
// page's server, the editing package and the page's inputs.
func TestLabelLimitIsOneNumber(t *testing.T) {
	if maxLabel != MaxLabelRunes || MaxLabelRunes != 64 {
		t.Fatalf("limits differ: page %d, limit %d", maxLabel, MaxLabelRunes)
	}
}

// A label the program refuses is refused by the page's server before the backend is
// asked, with a sentence that names the limit.
func TestLabelOverLimitIsRefusedWithAClearMessage(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := e.state().Revision
	before := len(e.b.callList())
	n := MaxLabelRunes + 1
	rr := e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": strings.Repeat("a", n), "color": "#abcdef", "class": "durable"})
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("add with a %d-character label: %d %s, want 422", n, rr.Code, rr.Body)
	}
	if m := decodeErr(t, rr).Error; !strings.Contains(m, "64") || !strings.Contains(strings.ToLower(m), "label") {
		t.Errorf("message does not name the label limit: %q", m)
	}
	rr = e.call("POST", "/api/hats/edit", map[string]any{"revision": rev, "hat": "work", "label": strings.Repeat("a", n)})
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("edit with a %d-character label: %d %s, want 422", n, rr.Code, rr.Body)
	}
	if m := decodeErr(t, rr).Error; !strings.Contains(m, "64") {
		t.Errorf("edit message does not name the limit: %q", m)
	}
	if after := len(e.b.callList()); after != before {
		t.Errorf("backend called: %v", e.b.callList()[before:])
	}
	rr = e.call("POST", "/api/hats", map[string]any{"revision": rev, "name": "x", "label": strings.Repeat("a", MaxLabelRunes), "color": "#abcdef", "class": "durable"})
	if rr.Code != 200 {
		t.Errorf("at the limit: %d %s", rr.Code, rr.Body)
	}
}

// The state tells the page the limit, so the inputs are not given a number of their own.
func TestStateCarriesTheLabelLimit(t *testing.T) {
	e := newEnv(t)
	e.login()
	rr := e.call("GET", "/api/state", nil)
	if !strings.Contains(rr.Body.String(), `"max_label":64`) {
		t.Errorf("state has no max_label: %s", rr.Body)
	}
}
