package hatshome

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The browser half of controls 3, 4, 5 and 9 cannot run here, so these tests
// read app.js closely enough that each of these changes
// (ticket kept in the address bar, key in a URL, no ping, a slow ping) fails.

func appJS(t *testing.T) string {
	t.Helper()
	return webFiles(t)["web/app.js"]
}

// Control 3: the ticket leaves the address bar before it is sent anywhere, and
// whatever the answer.
func TestControl3_PageRemovesTheTicketBeforeUsingIt(t *testing.T) {
	js := appJS(t)
	boot := js[strings.Index(js, "async function boot()"):]
	rep := strings.Index(boot, "history.replaceState(null, '', location.pathname + location.search)")
	ex := strings.Index(boot, "api('POST', '/api/session'")
	if rep < 0 {
		t.Fatal("the ticket is not removed from the address bar with an address that has no fragment")
	}
	if ex < 0 || rep > ex {
		t.Errorf("the ticket is removed (%d) only after it is sent (%d)", rep, ex)
	}
	// The removal is conditional only on a fragment being there, not on the answer.
	pre := boot[:rep]
	if !strings.Contains(pre[strings.LastIndex(pre, "\n")+1:], "if (frag)") {
		t.Error("the removal depends on something other than the fragment")
	}
	if n := strings.Count(js, "/api/session"); n != 1 {
		t.Errorf("/api/session appears %d times", n)
	}
	// The ticket goes to the server only in the body of that one request.
	if n := regexp.MustCompile(`\bfrag\b`).FindAllString(boot, -1); len(n) < 3 {
		t.Error("fragment handling changed")
	}
	for _, line := range strings.Split(js, "\n") {
		if strings.Contains(line, "frag") && regexp.MustCompile(`sessionStorage|localStorage|window\.name|document\.cookie|console\.`).MatchString(line) {
			t.Errorf("the ticket is stored: %s", strings.TrimSpace(line))
		}
	}
}

// Control 4: the key lives in a variable, in sessionStorage, and in one request
// header. Nowhere else: not in a URL, not in the fragment, not in window.name.
func TestControl4_PageKeepsTheKeyInTheHeaderOnly(t *testing.T) {
	js := appJS(t)
	allowed := []*regexp.Regexp{
		regexp.MustCompile(`^key: null,|^const S = \{ key: null,`),
		regexp.MustCompile(`^if \(withKey !== false && S\.key\) headers\['X-Blackbird-Session'\] = S\.key;$`),
		regexp.MustCompile(`^S\.key = null;$`),
		regexp.MustCompile(`^S\.key = r\.data\.key;$`),
		regexp.MustCompile(`^if \(r\.status === 200 && r\.data\.key\) \{$`),
		regexp.MustCompile(`^sessionStorage\.setItem\(SESSION_KEY, S\.key\);$`),
		regexp.MustCompile(`^S\.key = sessionStorage\.getItem\(SESSION_KEY\);$`),
		regexp.MustCompile(`^if \(!S\.key\) \{ fatal\(MSG_NOLINK, true\); return; \}$`),
	}
	n := 0
	for _, raw := range strings.Split(js, "\n") {
		line := strings.TrimSpace(raw)
		if !regexp.MustCompile(`\bS\.key\b|key: null|r\.data\.key`).MatchString(line) {
			continue
		}
		n++
		ok := false
		for _, a := range allowed {
			if a.MatchString(line) {
				ok = true
			}
		}
		if !ok {
			t.Errorf("the key is used in an unexpected place: %s", line)
		}
	}
	if n < 8 {
		t.Errorf("only %d key lines found: the page changed shape", n)
	}
	for _, bad := range []string{"location.hash =", "location.href", "location.assign", "location.replace", "window.name", "document.title", "?key", "&key", "encodeURIComponent", "URLSearchParams", "window.open", "postMessage", "BroadcastChannel", "localStorage", "indexedDB", "caches."} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js uses %s", bad)
		}
	}
	if n := strings.Count(js, "fetch("); n != 1 {
		t.Fatalf("%d fetch calls", n)
	}
	if !strings.Contains(js, "resp = await fetch(path, init);") {
		t.Error("the request address is not the plain path")
	}
	for _, want := range []string{"credentials: 'omit'", "redirect: 'error'", "cache: 'no-store'"} {
		if !strings.Contains(js, want) {
			t.Errorf("fetch options lack %s", want)
		}
	}
	// Paths handed to api() are literals: no key and no ticket can be built into one.
	for _, m := range regexp.MustCompile(`api\(\s*'(?:GET|POST)',\s*([^,)]+)`).FindAllStringSubmatch(js, -1) {
		if p := strings.TrimSpace(m[1]); p != "path" && !regexp.MustCompile(`^'/api/[a-z/]+'$`).MatchString(p) {
			t.Errorf("api path is not a literal: %s", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`write\(\s*([^,]+),`).FindAllStringSubmatch(js, -1) {
		if p := strings.TrimSpace(m[1]); p != "path" && !regexp.MustCompile(`^'/api/[a-z/]+'$`).MatchString(p) {
			t.Errorf("write path is not a literal: %s", p)
		}
	}
}

// Control 9: a ping at least once a minute, retried before the page gives up.
func TestControl9_PagePingsEveryMinuteAndRetries(t *testing.T) {
	js := appJS(t)
	m := regexp.MustCompile(`setInterval\(ping, (\d+)\)`).FindStringSubmatch(js)
	if m == nil {
		t.Fatal("no ping is scheduled")
	}
	if ms, _ := strconv.Atoi(m[1]); ms <= 0 || ms > 60000 {
		t.Errorf("ping every %d ms", ms)
	}
	i := strings.Index(js, "async function ping()")
	if i < 0 {
		t.Fatal("no ping function")
	}
	body := js[i : i+strings.Index(js[i:], "async function boot()")]
	if !strings.Contains(body, "api('POST', '/api/ping', {}, true, true)") {
		t.Error("ping does not call the ping address with the key")
	}
	tries := constInt(t, js, "PING_TRIES")
	gap := constInt(t, js, "PING_GAP_MS")
	if tries < 3 {
		t.Errorf("PING_TRIES %d: one failed ping must not end the page", tries)
	}
	if total := gap * (tries - 1); total < 10000 || total > 20000 {
		t.Errorf("the retries span %d ms", total)
	}
	if !strings.Contains(body, "fatal(MSG_STOPPED, true)") || strings.Index(body, "fatal(MSG_STOPPED") < strings.Index(body, "for (") {
		t.Error("the stopped message is not shown after the retries")
	}
	// A request that fails does not show the stopped message at once; only the
	// retried ping does. A quiet (ping) request never starts another check.
	api := js[strings.Index(js, "async function api("):]
	api = api[:strings.Index(api, "// checkAlive")]
	if strings.Contains(api, "fatal(MSG_STOPPED") || !strings.Contains(api, "if (!quiet) checkAlive();") {
		t.Error("a failed request ends the page at once, or a ping starts a check of itself")
	}
}

func constInt(t *testing.T, js, name string) int {
	t.Helper()
	m := regexp.MustCompile(`const ` + name + ` = (\d+);`).FindStringSubmatch(js)
	if m == nil {
		t.Fatalf("no %s", name)
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Smaller page fixes: prototype-free maps, messages cleared on a view change.
func TestPageSmallFixes(t *testing.T) {
	js := appJS(t)
	if !strings.Contains(js, "open: Object.create(null), drafts: Object.create(null)") {
		t.Error("S.open and S.drafts can answer for a hat called constructor")
	}
	i := strings.Index(js, "function showView(v)")
	if i < 0 {
		t.Fatal("no showView")
	}
	body := js[i : i+200]
	if !strings.Contains(body, "if (S.view !== v) setStatus('');") {
		t.Error("an old message stays after switching views")
	}
	css := webFiles(t)["web/style.css"]
	for _, want := range []string{"#new-hat { grid-column: 2; grid-row: 1; }", ".tabs { grid-column: 1 / -1; grid-row: 2; }"} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css lacks %q: the New hat button may wrap at 375 px", want)
		}
	}
}
