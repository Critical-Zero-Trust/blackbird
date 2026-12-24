package hatshome

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ---- capabilities and version in the state --------------------------------------

func TestR4_StateCarriesTheOneCapabilityAndAVersion(t *testing.T) {
	e := newEnv(t)
	e.login()
	// A backend cannot put its own list there: the server's list replaces it.
	e.b.st.Capabilities = []Capability{{ID: "other", Title: "Other"}}
	e.b.st.Version = "99"
	for name, st := range map[string]State{
		"state": e.state(),
	} {
		if len(st.Capabilities) != 1 || st.Capabilities[0] != (Capability{ID: "hats", Title: "Hats"}) {
			t.Errorf("%s: capabilities %+v", name, st.Capabilities)
		}
		if st.Version != StateVersion || st.Version == "" {
			t.Errorf("%s: version %q", name, st.Version)
		}
	}
	rv := e.state().Revision
	for _, c := range []struct {
		path string
		body func(rv string) any
	}{
		{"/api/default", func(rv string) any { return map[string]any{"revision": rv, "hat": "personal"} }},
		{"/api/startpage", func(rv string) any { return map[string]any{"revision": rv, "value": "hats"} }},
	} {
		path := c.path
		rr := e.call("POST", path, c.body(rv))
		var st State
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &st) != nil || len(st.Capabilities) != 1 || st.Capabilities[0].ID != "hats" || st.Version != StateVersion {
			t.Errorf("%s: %d %s", path, rr.Code, rr.Body)
		}
		rv = st.Revision
	}
	// The state that comes with a stale answer has them too.
	rr := e.call("POST", "/api/default", map[string]any{"revision": "old", "hat": "personal"})
	eb := decodeErr(t, rr)
	if rr.Code != http.StatusConflict || eb.State == nil || len(eb.State.Capabilities) != 1 || eb.State.Version != StateVersion {
		t.Errorf("stale answer: %d %+v", rr.Code, eb.State)
	}
	raw := e.call("GET", "/api/state", nil).Body.String()
	if !strings.Contains(raw, `"capabilities":[{"id":"hats","title":"Hats"}]`) || !strings.Contains(raw, `"version":"1"`) {
		t.Errorf("wire form: %s", raw)
	}
}

func TestR4_PageBuildsTabsFromCapabilitiesAndIgnoresUnknownIds(t *testing.T) {
	js := appJS(t)
	for _, want := range []string{"KNOWN_CAPABILITIES", "S.state.capabilities", "KNOWN_CAPABILITIES[c.id]", "function renderTabs()"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
	if !strings.Contains(js, "Object.create(null), { hats:") {
		t.Error("the table of known ids answers for a prototype name such as constructor")
	}
	if strings.Contains(webFiles(t)["web/index.html"], `id="tab-hats"`) {
		t.Error("the Hats tab is written into the page instead of being built from the capabilities")
	}
}

// ---- the look ---------------------------------------------------------------------

func TestR4_LocalOnlySentenceAndBrand(t *testing.T) {
	html := webFiles(t)["web/index.html"]
	if !strings.Contains(html, `<span>This page is local only, no external traffic/data</span>`) {
		t.Error("the local-only sentence is not exact")
	}
	if n := strings.Count(html, "local only"); n != 1 {
		t.Errorf("%d local-only sentences", n)
	}
	for _, want := range []string{"<strong>Blackbird</strong>", `id="brand-sub"`, "create a hat", `src="/icon.svg"`, `id="tabs"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if !strings.Contains(html, "<p><strong>Editing enabled.</strong> Saving writes your hats to <code>config.yaml</code>; the previous version is kept beside it.</p>") {
		t.Error("the notice text is not exact")
	}
	css := webFiles(t)["web/style.css"]
	if m := regexp.MustCompile(`(?s)\.pill-local \{(.*?)\}`).FindStringSubmatch(css); m == nil || !strings.Contains(m[1], "var(--up-text)") {
		t.Error("the pill is not green")
	}
}

func TestR4_OnlyThisReleasesThingsAreOnThePage(t *testing.T) {
	for name, body := range webFiles(t) {
		low := strings.ToLower(strings.ReplaceAll(body, "location.search", ""))
		for _, bad := range []string{"resources?", "search", "pinned", "categor\\w*", "estate", "tunnel", "architecture", "access flows", "secure brows\\w*", "isolated", "groups?"} {
			if regexp.MustCompile(`\b` + bad + `\b`).MatchString(low) {
				t.Errorf("%s names %q, which this release does not have", name, bad)
			}
		}
	}
}

func TestR4_GreetingFollowsLocalTime(t *testing.T) {
	js := appJS(t)
	for _, want := range []string{"'Good morning'", "'Good afternoon'", "'Good evening'", "now.getHours()", "h < 12", "h < 18", "greeting(new Date())"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
}

func TestR4_MarkIsStaticSmallAndSimple(t *testing.T) {
	svg := webFiles(t)["web/icon.svg"]
	if len(svg) > 1500 {
		t.Errorf("the mark is %d bytes: not simplified", len(svg))
	}
	for _, bad := range []string{"<script", "<image", "href", "<style", "url(", "radient", "<filter", "<text"} {
		if strings.Contains(svg, bad) {
			t.Errorf("the mark contains %s", bad)
		}
	}
	// Two overlapping rounded tabs on a rounded square: no path, so no silhouette of anything.
	if !strings.Contains(svg, `viewBox="0 0 512 512"`) || strings.Count(svg, "<rect") != 3 || strings.Contains(svg, "<path") || !strings.Contains(svg, "#7C7CF0") {
		t.Error("the mark is not the two overlapping tabs")
	}
}

func TestR4_FontsAreSystemFontsWithGeistFirst(t *testing.T) {
	css := webFiles(t)["web/style.css"]
	m := regexp.MustCompile(`--font-ui:\s*([^;]+);`).FindStringSubmatch(css)
	if m == nil || !strings.HasPrefix(strings.TrimSpace(m[1]), `"Geist", system-ui`) {
		t.Errorf("font list: %v", m)
	}
	if strings.Contains(css, "@font-face") || regexp.MustCompile(`(?i)\.(woff2?|ttf|otf)`).MatchString(css) {
		t.Error("a font file is named")
	}
	if n := len(webFiles(t)); n != 4 {
		t.Errorf("%d web files: a font may have been bundled", n)
	}
}

func TestR4_LayoutRules(t *testing.T) {
	css := webFiles(t)["web/style.css"]
	for _, want := range []string{
		".pill-local { grid-column: 1 / -1; grid-row: 3;",      // phone: the pill wraps under the header
		"linear-gradient(var(--grid) 1px, transparent 1px)",    // the faint grid
		"radial-gradient(1100px 540px at 78% -8%, var(--glow)", // the glow at the top
		"overflow-wrap: anywhere",
		"prefers-reduced-motion: no-preference", // motion only when allowed
		".badge.durable", ".badge.default", ".addwide",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css lacks %q", want)
		}
	}
	// Nothing animates outside the reduced-motion block.
	head := css[:strings.Index(css, "@media (prefers-reduced-motion")]
	if strings.Contains(head, "transition") || strings.Contains(head, "animation") {
		t.Error("motion outside the reduced-motion guard")
	}
	// No fixed width that could scroll sideways on a phone.
	if regexp.MustCompile(`(?m)^\s*(min-)?width:\s*\d{3,}px`).MatchString(css) {
		t.Error("a fixed wide width")
	}
	if strings.Contains(css, "overflow-x: scroll") {
		t.Error("sideways scrolling")
	}
}

func TestR4_TabsAreOneBorderedBox(t *testing.T) {
	css := webFiles(t)["web/style.css"]
	if m := regexp.MustCompile(`(?s)\n\.tabs \{(.*?)\}`).FindStringSubmatch(css); m == nil || !strings.Contains(m[1], "border: 1px solid") || !strings.Contains(m[1], "border-radius") {
		t.Error("the tab group is not one bordered box")
	}
}

// ---- contrast -------------------------------------------------------------------------

func cssVars(t *testing.T, block string) map[string]string {
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`--([a-z0-9-]+):\s*(#[0-9a-fA-F]{6});`).FindAllStringSubmatch(block, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func relLum(t *testing.T, hex string) float64 {
	var c [3]float64
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatal(err)
		}
		f := float64(v) / 255
		if f <= 0.03928 {
			c[i] = f / 12.92
		} else {
			c[i] = math.Pow((f+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

func ratio(t *testing.T, a, b string) float64 {
	la, lb := relLum(t, a), relLum(t, b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestR4_TextContrastIsAtLeast4_5InBothThemes(t *testing.T) {
	css := webFiles(t)["web/style.css"]
	i := strings.Index(css, "@media (prefers-color-scheme: dark)")
	if i < 0 {
		t.Fatal("no dark theme")
	}
	end := strings.Index(css[i:], "\n}\n")
	light := cssVars(t, css[:i])
	dark := cssVars(t, css[i:i+end])
	if len(dark) < 8 {
		t.Fatalf("dark block read %d colours", len(dark))
	}
	merged := map[string]string{}
	for k, v := range light {
		merged[k] = v
	}
	for k, v := range dark {
		merged[k] = v
	}
	themes := map[string]map[string]string{"light": light, "dark": merged}
	for name, th := range themes {
		for _, fg := range []string{"tx", "tx-2", "tx-3", "acc-text", "up-text", "warn-text", "down-text"} {
			for _, bg := range []string{"bg", "panel", "panel-2", "panel-3"} {
				if th[fg] == "" || th[bg] == "" {
					t.Errorf("%s: no %s or %s", name, fg, bg)
					continue
				}
				if r := ratio(t, th[fg], th[bg]); r < 4.5 {
					t.Errorf("%s theme: %s %s on %s %s is %.2f:1", name, fg, th[fg], bg, th[bg], r)
				}
			}
		}
	}
	// Both themes define every colour the page uses.
	for k := range dark {
		if _, ok := light[k]; !ok {
			t.Errorf("the dark theme defines --%s but the light one does not", k)
		}
	}
}
