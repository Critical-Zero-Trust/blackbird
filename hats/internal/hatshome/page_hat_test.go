package hatshome

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

// The page says which hat it was started for. The value is the server's own
// (Options.Hat, set by `blackbird hats home`); nothing a request sends changes it, and
// the one-time ticket is bound to it.

// pageHatIs checks the page hat of a state against the expected name and label.
func pageHatIs(st State, name, label string) error {
	if st.PageHat == nil {
		return errors.New("the state has no page hat")
	}
	if st.PageHat.Name != name || st.PageHat.Label != label {
		return errors.New("the page hat is " + st.PageHat.Name + " / " + st.PageHat.Label + ", want " + name + " / " + label)
	}
	return nil
}

func TestPageHat_StateCarriesTheHatTheServerWasStartedFor(t *testing.T) {
	e := newEnv(t)
	e.login()
	st := e.state()
	if err := pageHatIs(st, "work", "Work"); err != nil {
		t.Fatal(err)
	}
	if st.PageHat.Color != "#1f7a3a" || !st.PageHat.Listed {
		t.Errorf("colour or listed: %+v", st.PageHat)
	}
	rr := e.call("GET", "/api/state", nil)
	mustContain(t, rr.Body.String(), `"page_hat":{"name":"work","label":"Work","color":"#1f7a3a","listed":true}`)
	// Negative control: the same check fails against another hat's expected value.
	if pageHatIs(st, "personal", "Personal") == nil {
		t.Error("control: the check passed against another hat")
	}

	// Control: a server started for another hat serves that hat.
	e2 := newEnv(t, func(o *Options) { o.Hat = "personal" })
	e2.login()
	st2 := e2.state()
	if err := pageHatIs(st2, "personal", "Personal"); err != nil {
		t.Errorf("changing the server value did not change what is served: %v", err)
	}
	if st2.PageHat.Color != "40,90,200" {
		t.Errorf("colour %q", st2.PageHat.Color)
	}
	if e2.s.Hat() != "personal" || e.s.Hat() != "work" {
		t.Errorf("Hat() %q %q", e.s.Hat(), e2.s.Hat())
	}
}

func TestPageHat_NoRequestChangesIt(t *testing.T) {
	e := newEnv(t)
	e.login()
	rev := func() string { return e.state().Revision }

	// Every request that names another hat.
	if rr := e.call("POST", "/api/launch", map[string]string{"hat": "personal"}); rr.Code != 200 {
		t.Fatalf("launch %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/default", map[string]string{"revision": rev(), "hat": "personal"}); rr.Code != 200 {
		t.Fatalf("default %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev(), "hat": "personal", "label": "Work"}); rr.Code != 200 {
		t.Fatalf("edit %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/hats", map[string]string{"revision": rev(), "name": "other", "label": "Other", "color": "#123456", "class": "durable"}); rr.Code != 200 {
		t.Fatalf("add %d %s", rr.Code, rr.Body)
	}
	// A request that tries to set the page hat itself is refused as unknown JSON.
	for _, p := range []string{"/api/launch", "/api/default", "/api/hats/edit", "/api/ping"} {
		body := `{"hat":"personal","page_hat":{"name":"personal"}}`
		if p == "/api/ping" {
			body = `{"page_hat":"personal"}`
		}
		if rr := e.call("POST", p, body); rr.Code != http.StatusBadRequest {
			t.Errorf("%s with a page_hat field: %d", p, rr.Code)
		}
	}
	st := e.state()
	if err := pageHatIs(st, "work", "Work"); err != nil {
		t.Errorf("a request changed the page hat: %v", err)
	}
	if st.DefaultHat != "personal" {
		t.Errorf("control: the default did not change: %q", st.DefaultHat)
	}
	// The label and colour follow the configuration; the name does not.
	if rr := e.call("POST", "/api/hats/edit", map[string]any{"revision": rev(), "hat": "work", "label": "Work two", "color": "#445566"}); rr.Code != 200 {
		t.Fatalf("edit %d %s", rr.Code, rr.Body)
	}
	st = e.state()
	if err := pageHatIs(st, "work", "Work two"); err != nil || st.PageHat.Color != "#445566" {
		t.Errorf("the page hat does not follow its own label and colour: %v %+v", err, st.PageHat)
	}
	// A stale answer carries the same page hat.
	rr := e.call("POST", "/api/default", map[string]string{"revision": "old", "hat": "work"})
	eb := decodeErr(t, rr)
	if rr.Code != http.StatusConflict || eb.State == nil {
		t.Fatalf("stale %d %s", rr.Code, rr.Body)
	}
	if err := pageHatIs(*eb.State, "work", "Work two"); err != nil {
		t.Errorf("stale answer: %v", err)
	}
}

// pageHatBackend is a Backend that tries to name the page hat itself.
type pageHatBackend struct{ *fakeBackend }

func (b pageHatBackend) List() (State, error) {
	st, err := b.fakeBackend.List()
	st.PageHat = &PageHat{Name: "personal", Label: "Personal", Color: "#000000", Listed: true}
	return st, err
}

func TestPageHat_ABackendCannotNameIt(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Backend = pageHatBackend{newFakeBackend()} })
	e.login()
	if err := pageHatIs(e.state(), "work", "Work"); err != nil {
		t.Error(err)
	}
	// Control: the backend's value is there to be replaced, and decorate alone drops it.
	st, _ := pageHatBackend{newFakeBackend()}.List()
	if st.PageHat == nil || decorate(st).PageHat != nil {
		t.Error("control: the backend's page hat was not there to be replaced")
	}
}

func TestPageHat_AHatTheConfigurationNoLongerListsIsNamedOnly(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Hat = "gone" })
	e.login()
	st := e.state()
	if st.PageHat == nil || st.PageHat.Name != "gone" || st.PageHat.Listed || st.PageHat.Label != "" || st.PageHat.Color != "" {
		t.Errorf("%+v", st.PageHat)
	}
}

func TestPageHat_ServerNeedsAHat(t *testing.T) {
	tk, _ := NewTicket()
	ls := func() []net.Listener { return []net.Listener{newStubListener(4000)} }
	for _, h := range []string{"", "a\nb", strings.Repeat("x", maxName+1), "tab\there"} {
		if _, err := New(Options{Listeners: ls(), Name: testName, Ticket: tk, Hat: h, Backend: newFakeBackend()}); err == nil {
			t.Errorf("hat %q accepted", h)
		}
	}
	// Control: a plain name is accepted.
	if _, err := New(Options{Listeners: ls(), Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err != nil {
		t.Errorf("a plain hat name refused: %v", err)
	}
}

// The ticket is bound to the hat it was issued for.
func TestPageHat_TicketPresentedForAnotherHatIsRefused(t *testing.T) {
	e := newEnv(t)
	rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket, "hat": "personal"})
	if rr.Code != http.StatusForbidden || decodeErr(t, rr).Kind != "ticket_hat" {
		t.Fatalf("another hat: %d %s", rr.Code, rr.Body)
	}
	mustContain(t, rr.Body.String(), "issued for another hat")
	if strings.Contains(rr.Body.String(), `"key"`) {
		t.Errorf("a key was given: %s", rr.Body)
	}
	// An empty hat is another hat too.
	if rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket, "hat": ""}); rr.Code != http.StatusForbidden {
		t.Errorf("empty hat: %d", rr.Code)
	}
	// A wrong ticket is still a wrong ticket, whatever hat it names.
	if rr := e.call("POST", "/api/session", map[string]string{"ticket": strings.Repeat("z", 43), "hat": "work"}); rr.Code != http.StatusUnauthorized {
		t.Errorf("wrong ticket: %d", rr.Code)
	}
	// Control: the refusal did not use the ticket up; presented for its own hat it works.
	rr = e.call("POST", "/api/session", map[string]string{"ticket": e.ticket, "hat": "work"})
	if rr.Code != 200 {
		t.Fatalf("own hat: %d %s", rr.Code, rr.Body)
	}
	// And once used, it is used, for every hat.
	if rr := e.call("POST", "/api/session", map[string]string{"ticket": e.ticket, "hat": "work"}); rr.Code != http.StatusGone {
		t.Errorf("replay: %d", rr.Code)
	}
}

// The page's own request, which names no hat, still works: the server tells the page
// which hat it was started for; the page never says so itself.
func TestPageHat_TicketWithoutAHatWorks(t *testing.T) {
	e := newEnv(t)
	e.login()
	if err := pageHatIs(e.state(), "work", "Work"); err != nil {
		t.Error(err)
	}
	js := appJS(t)
	if strings.Contains(js, "page_hat =") || strings.Contains(js, "page_hat:") {
		t.Error("the page script sets or sends the page hat itself")
	}
}

// pageHatPlacement checks that the page hat line is in index.html, inside main, before
// both views and so before every button of either view.
func pageHatPlacement(html string) error {
	ph := strings.Index(html, `<p id="page-hat"`)
	main := strings.Index(html, `<main id="main">`)
	hats := strings.Index(html, `<section id="view-hats"`)
	manage := strings.Index(html, `<section id="view-manage"`)
	switch {
	case ph < 0:
		return errors.New("no page-hat element")
	case main < 0 || ph < main:
		return errors.New("the page-hat element is not inside main")
	case hats < 0 || manage < 0 || ph > hats || ph > manage:
		return errors.New("the page-hat element comes after a view")
	case strings.Contains(html[main:ph], "<button"):
		return errors.New("a button comes before the page-hat element in main")
	}
	return nil
}

func TestPageHat_ShownBeforeTheButtonsOfBothViews(t *testing.T) {
	html := webFiles(t)["web/index.html"]
	if err := pageHatPlacement(html); err != nil {
		t.Fatal(err)
	}
	// Control: the same element moved into the landing view, after its buttons, fails.
	moved := strings.Replace(html, `  <p id="page-hat" class="page-hat" hidden></p>`+"\n", "", 1)
	moved = strings.Replace(moved, `<ul id="hat-buttons" class="hat-buttons"></ul>`, `<ul id="hat-buttons" class="hat-buttons"></ul><p id="page-hat" class="page-hat" hidden></p>`, 1)
	if moved == html || pageHatPlacement(moved) == nil {
		t.Error("control: a page-hat element after the buttons passed")
	}
	js := appJS(t)
	i := strings.Index(js, "function renderPageHat()")
	if i < 0 {
		t.Fatal("no renderPageHat")
	}
	body := js[i : i+strings.Index(js[i:], "function render()")]
	for _, want := range []string{"S.state.page_hat", "paint(disc, ph.color)", "el('span', { text: text })", "'Started for: '"} {
		if !strings.Contains(body, want) {
			t.Errorf("renderPageHat lacks %s", want)
		}
	}
	if !strings.Contains(js, "renderBrand();\n    renderPageHat();") {
		t.Error("render does not draw the page hat")
	}
}

func TestPageScriptInNode_PageHat(t *testing.T) { runPage(t, "pagehat") }
