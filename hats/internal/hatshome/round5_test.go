package hatshome

import (
	"regexp"
	"strings"
	"testing"
)

// A network failure on one click or save keeps the page and the key.
func TestR5_FailedRequestKeepsTheKeyAndLetsThePingDecide(t *testing.T) {
	js := appJS(t)
	i := strings.Index(js, "async function checkAlive()")
	if i < 0 {
		t.Fatal("no checkAlive")
	}
	body := js[i : i+strings.Index(js[i:], "// ---- rendering")]
	for _, want := range []string{"if (S.stopped || S.checking) return;", "await ping();", "Checking whether it is still running", "still running", "S.checking = false;"} {
		if !strings.Contains(body, want) {
			t.Errorf("checkAlive lacks %s", want)
		}
	}
	if strings.Contains(body, "S.key = null") || strings.Contains(body, "removeItem") || strings.Contains(body, "fatal(") {
		t.Error("checkAlive forgets the key or ends the page itself")
	}
	// The key is forgotten only in fatal(), which only an explicit answer or the failed pings reach.
	if n := strings.Count(js, "sessionStorage.removeItem(SESSION_KEY)"); n != 3 {
		t.Errorf("the key is removed in %d places", n)
	}
	// The ping timer runs from the moment there is a key, also when the first read fails.
	k := strings.Index(js, "pingTimer = setInterval(ping, 60000);")
	if k < 0 || k > strings.Index(js, "if (!(await loadState())) return;") {
		t.Error("the ping timer starts only after the first read succeeds")
	}
}

// Chrome features that can send typed or page text out.
func TestR5_NoSpellcheckTranslateOrAutofillOnTheLabelFields(t *testing.T) {
	files := webFiles(t)
	html := files["web/index.html"]
	if !regexp.MustCompile(`<html [^>]*translate="no"`).MatchString(html) || !strings.Contains(html, `<meta name="google" content="notranslate">`) {
		t.Error("the page can be offered for translation")
	}
	for _, m := range regexp.MustCompile(`(?s)<input [^>]*type="text"[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(m, `spellcheck="false"`) || !strings.Contains(m, `autocomplete="off"`) {
			t.Errorf("a text field allows spell check or autofill: %s", m)
		}
	}
	if n := len(regexp.MustCompile(`<input [^>]*type="text"`).FindAllString(html, -1)); n != 2 {
		t.Errorf("%d text fields in the page", n)
	}
	js := files["web/app.js"]
	if !strings.Contains(js, "attrs: { spellcheck: 'false', autocomplete: 'off' }") {
		t.Error("the edit label field allows spell check or autofill")
	}
}

// The page cannot build an element that loads or links anything, and class text is never a CSS class.
func TestR5_PageBuildsNoLoadingElementAndNoClassFromData(t *testing.T) {
	js := appJS(t)
	for _, bad := range []string{"'img'", `"img"`, "'iframe'", "'script'", "'link'", "'object'", "'embed'", "'video'", "'audio'", "'source'", "'a',", "src:", ".src =", "href:", ".href =", "setAttribute('src'", "setAttribute('href'", "srcset"} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js contains %s", bad)
		}
	}
	for _, bad := range []string{"'badge ' + h.class", "' + h.class", "+ h.class +", "className = h.class", "classList.add(h.class"} {
		if strings.Contains(js, bad) {
			t.Errorf("the class text is used as a CSS class: %s", bad)
		}
	}
	if !strings.Contains(js, "(h.class === 'durable' ? 'durable' : 'throwaway')") {
		t.Error("the badge class is not one of two fixed names")
	}
}

// A repeated capability id makes no second tab.
func TestR5_RepeatedCapabilityIdGetsOneTab(t *testing.T) {
	js := appJS(t)
	i := strings.Index(js, "function knownCapabilities()")
	body := js[i : i+strings.Index(js[i:], "// The tabs come")]
	if !strings.Contains(body, "const seen = Object.create(null);") || !strings.Contains(body, "if (seen[c.id]) return false;") || !strings.Contains(body, "seen[c.id] = true;") {
		t.Errorf("knownCapabilities does not drop a repeated id: %s", body)
	}
}

// A missing node is a failure where the release checks say so.
func TestR5_MissingNodeFailsInTheGateAndSkipsElsewhere(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name, node string
		env        map[string]string
		want       string
	}{
		{"node present", "/x/node", map[string]string{"CI": "1"}, "run"},
		{"absent, nothing set", "", nil, "skip"},
		{"absent, CI", "", map[string]string{"CI": "true"}, "fail"},
		{"absent, HATS_REQUIRE_NODE", "", map[string]string{"HATS_REQUIRE_NODE": "1"}, "fail"},
		{"absent, both empty", "", map[string]string{"CI": "", "HATS_REQUIRE_NODE": ""}, "skip"},
	}
	for _, c := range cases {
		if got := nodeDecision(c.node, env(c.env)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The edit button stays on the first line of its row (375 px).
func TestR5_EditButtonStaysAtTheRightEndOfTheFirstLine(t *testing.T) {
	css := webFiles(t)["web/style.css"]
	js := appJS(t)
	if !strings.Contains(js, "el('div', { class: 'row-head' }, [sw, main, editBtn])") || !strings.Contains(js, "el('div', { class: 'row-main' }") {
		t.Error("the badges and the edit button share one wrapping line")
	}
	if m := regexp.MustCompile(`(?s)\.row-head \{(.*?)\}`).FindStringSubmatch(css); m == nil || strings.Contains(m[1], "flex-wrap") || !strings.Contains(m[1], "display: flex") {
		t.Error(".row-head wraps, so the edit button can drop to a second line")
	}
	if m := regexp.MustCompile(`(?s)\.row-main \{(.*?)\}`).FindStringSubmatch(css); m == nil || !strings.Contains(m[1], "flex-wrap: wrap") || !strings.Contains(m[1], "min-width: 0") {
		t.Error(".row-main does not wrap inside its own box")
	}
	if !strings.Contains(css, ".row-head .iconbtn { margin-left: auto; }") {
		t.Error("the edit button is not pushed to the right end")
	}
}
