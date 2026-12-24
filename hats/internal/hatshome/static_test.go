package hatshome

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var staticPaths = []string{"/", "/app.js", "/style.css", "/icon.svg"}

func TestStaticFilesServedWithTypeAndHeaders(t *testing.T) {
	e := newEnv(t)
	want := map[string]string{
		"/": "text/html; charset=utf-8", "/app.js": "text/javascript; charset=utf-8",
		"/style.css": "text/css; charset=utf-8", "/icon.svg": "image/svg+xml",
	}
	for p, ct := range want {
		rr := e.call("GET", p, nil)
		if rr.Code != 200 || rr.Header().Get("Content-Type") != ct || rr.Body.Len() == 0 {
			t.Errorf("%s: %d %q (%d bytes)", p, rr.Code, rr.Header().Get("Content-Type"), rr.Body.Len())
		}
		assertHeaders(t, p, rr)
		// Static files need no session: they are the same for everyone.
		if rr2 := e.call("GET", p, nil, with(SessionHeader, "junk")); rr2.Code != 200 {
			t.Errorf("%s with junk key: %d", p, rr2.Code)
		}
	}
	rr := e.call("HEAD", "/", nil)
	if rr.Code != 200 || rr.Body.Len() != 0 {
		t.Errorf("HEAD: %d %d", rr.Code, rr.Body.Len())
	}
}

// Control 6: nothing computed from the path can reach another file.
func TestControl6_PathTraversalOnStaticFiles(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{
		"/../server.go", "/../../go.mod", "/..%2fserver.go", "/%2e%2e/server.go", "/web/app.js", "/web/", "/web",
		"/index.html", "/app.js/", "//app.js", "/./app.js", "/app.js/../style.css", "/static/../app.js",
		"/APP.JS", "/app.js%00.css", "/app.js;x", "/.git/config", "/handler.go", "/server.go", "/go.mod", "/etc/passwd",
		"/..\\server.go", "/%5c..%5cserver.go", "/app.js%20", "/%2fapp.js",
	} {
		r := httptestNewRequest("GET", "/")
		r.Host = e.host
		r.URL.Path = p
		r.URL.RawPath = ""
		rr := serve(e, r)
		if rr.Code == 200 {
			t.Errorf("path %q answered 200", p)
		}
		assertHeaders(t, p, rr)
		for _, secret := range []string{"package hatshome", "module "} {
			if strings.Contains(rr.Body.String(), secret) {
				t.Errorf("path %q leaked source text", p)
			}
		}
	}
	// A query string does not change what is served.
	if rr := e.call("GET", "/app.js?../server.go", nil); rr.Code != 200 || strings.Contains(rr.Body.String(), "package hatshome") {
		t.Errorf("query: %d", rr.Code)
	}
}

// Control 6: static answers hold no configuration text.
func TestControl6_StaticAnswersHoldNoConfiguration(t *testing.T) {
	e := newEnv(t)
	canaries := []string{"Untrusted pages", "personal", "untrusted", "#1f7a3a", "40,90,200", e.ticket}
	e.b.st.Hats[0].Label = "CANARY-LABEL-7f3a"
	canaries = append(canaries, "CANARY-LABEL-7f3a", e.b.st.Revision)
	e.login()
	canaries = append(canaries, e.key)
	for _, p := range staticPaths {
		body := e.call("GET", p, nil).Body.String()
		for _, c := range canaries {
			if c == "personal" || c == "untrusted" {
				continue // words the page's own text may use; the label canaries below carry the proof
			}
			if strings.Contains(body, c) {
				t.Errorf("%s contains configuration text %q", p, c)
			}
		}
	}
	// And the answers are the same before and after the configuration changes.
	before := map[string]string{}
	for _, p := range staticPaths {
		before[p] = e.call("GET", p, nil).Body.String()
	}
	if _, err := e.b.Add(e.b.st.Revision, NewHat{Name: "zzz", Label: "ZZZ", Color: "#000000", Class: "durable"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range staticPaths {
		if e.call("GET", p, nil).Body.String() != before[p] {
			t.Errorf("%s changed with the configuration", p)
		}
	}
}

func webFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := webFS.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 {
		t.Fatalf("web files: %d", len(out))
	}
	return out
}

// Control 6/7: no inline script, no inline style, no handler attribute, no markup injection, no external request.
func TestControl6_PageUsesNoInlineCodeOrStyle(t *testing.T) {
	files := webFiles(t)
	html := files["web/index.html"]
	for _, m := range regexp.MustCompile(`(?is)<script\b[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(m, "src=") {
			t.Errorf("inline script tag: %s", m)
		}
	}
	if m := regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`).FindAllStringSubmatch(html, -1); len(m) != 1 || strings.TrimSpace(m[0][1]) != "" {
		t.Errorf("script elements with content: %v", m)
	}
	if regexp.MustCompile(`(?is)<style\b`).MatchString(html) {
		t.Error("inline <style> element")
	}
	if regexp.MustCompile(`(?i)\sstyle\s*=`).MatchString(html) {
		t.Error("style attribute in HTML")
	}
	if regexp.MustCompile(`(?i)\son[a-z]+\s*=`).MatchString(html) {
		t.Error("event handler attribute in HTML")
	}
	if regexp.MustCompile(`(?i)javascript:`).MatchString(html) {
		t.Error("javascript: URL in HTML")
	}
	js := files["web/app.js"]
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "setAttribute('style'", `setAttribute("style"`, ".cssText", "createContextualFragment", "srcdoc", "document.cookie", "localStorage", "XMLHttpRequest", "WebSocket", "EventSource", "importScripts", "sendBeacon"} {
		if strings.Contains(js, bad) {
			t.Errorf("app.js uses %s", bad)
		}
	}
	if strings.Contains(js, "setTimeout('") || strings.Contains(js, `setTimeout("`) {
		t.Error("string timers")
	}
	for name, body := range files {
		body = strings.ReplaceAll(body, "http://www.w3.org/2000/svg", "")
		if regexp.MustCompile(`(?i)https?://`).MatchString(body) || regexp.MustCompile(`(?i)url\(\s*['"]?(https?:)?//`).MatchString(body) || strings.Contains(body, "@import") {
			t.Errorf("%s names an external address", name)
		}
	}
	// The page sets colours through the CSSOM, as the policy requires.
	if !strings.Contains(js, `style.setProperty(`) {
		t.Error("colours are not set through the CSSOM")
	}
	// Session key lives in sessionStorage, travels in a header.
	if !strings.Contains(js, "sessionStorage") || !strings.Contains(js, "X-Blackbird-Session") {
		t.Error("session handling missing")
	}
	if !strings.Contains(js, "history.replaceState") {
		t.Error("ticket is not removed from the address bar")
	}
}

// Accessibility and layout basics, checked on the source.
func TestPageBasics(t *testing.T) {
	files := webFiles(t)
	html, css := files["web/index.html"], files["web/style.css"]
	for _, want := range []string{`lang="en"`, `name="viewport"`, `role="status"`, `aria-live="polite"`, `role="alert"`, `<label for="add-name">`, `<label for="add-label">`, `<label for="add-color">`, `<label for="default-select">`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, want := range []string{"prefers-color-scheme: dark", ":focus-visible", "max-width: 720px", "system-ui"} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css lacks %s", want)
		}
	}
	if strings.Contains(css, "outline: none") || strings.Contains(css, "outline:none") || strings.Contains(css, "outline: 0") {
		t.Error("focus outline removed")
	}
	if strings.Contains(css, "@font-face") {
		t.Error("custom fonts")
	}
	js := files["web/app.js"]
	for _, want := range []string{"remove ", "Copy command", "run this in a terminal", "blackbird hats home"} {
		if !strings.Contains(strings.ToLower(js)+strings.ToLower(html), strings.ToLower(want)) {
			t.Errorf("page text lacks %q", want)
		}
	}
	// A durable hat shows the delete command; the page never offers a Delete button.
	if regexp.MustCompile(`(?i)text:\s*'Delete`).MatchString(js) || strings.Contains(html, ">Delete") {
		t.Error("the page offers deletion")
	}
}

// Package rules: stdlib only, no editing package, no command package, no outgoing connection.
func TestPackageImportsAndNetworkUse(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no go files")
	}
	forbiddenSel := map[string]map[string]bool{
		"net":  {"Dial": true, "DialTimeout": true, "Dialer": true, "LookupHost": true, "LookupIP": true, "LookupAddr": true, "LookupCNAME": true, "LookupTXT": true, "ResolveTCPAddr": true, "DialTCP": true, "DialUDP": true, "ListenPacket": true, "ListenUDP": true},
		"http": {"Get": true, "Post": true, "Head": true, "PostForm": true, "Client": true, "DefaultClient": true, "NewRequest": true, "NewRequestWithContext": true, "Transport": true, "DefaultTransport": true},
		"tls":  {"Dial": true, "DialWithDialer": true},
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			p := strings.Trim(im.Path.Value, `"`)
			first := strings.SplitN(p, "/", 2)[0]
			if strings.Contains(first, ".") {
				t.Errorf("%s imports %s: only the standard library is allowed", f, p)
			}
		}
		ast.Inspect(af, func(n ast.Node) bool {
			se, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := se.X.(*ast.Ident); ok && forbiddenSel[id.Name][se.Sel.Name] {
				t.Errorf("%s: %s.%s is an outgoing-connection call", f, id.Name, se.Sel.Name)
			}
			return true
		})
	}
}

func TestStaticMethodAllowList(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		if rr := e.call(m, "/", nil); rr.Code != 200 {
			t.Errorf("%s: %d", m, rr.Code)
		}
	}
}
