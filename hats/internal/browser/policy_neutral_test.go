package browser

import (
	"strings"
	"testing"
)

// A policy rendered with the neutral (zero) Names, and with no homepage or new-tab
// value, holds no wording about a home page, no comment before the auto-launch key, and
// neither the homepage nor the new-tab key.
func TestPolicyNeutralWording_NoHomepage(t *testing.T) {
	cfg := Config{Configured: true}
	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, bad := range []string{"homepage", "new-tab", "Auto-launch"} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(bad)) {
			t.Errorf("neutral policy contains %q:\n%s", bad, s)
		}
	}
	for _, key := range []string{"<key>HomepageLocation</key>", "<key>NewTabPageLocation</key>"} {
		if strings.Contains(s, key) {
			t.Errorf("neutral policy with no value writes %s", key)
		}
	}
	if !strings.Contains(s, "<key>AutoLaunchProtocolsFromOrigins</key>") {
		t.Error("the auto-launch key is still written")
	}
}

// Each of the two keys is written when, and only when, it has a value.
func TestPolicyHomepageKeys_OnlyWhenSet(t *testing.T) {
	render := func(home, tab string) string {
		cfg := Config{Configured: true}
		cfg.Policy.HomepageLocation = home
		cfg.Policy.NewTabPageLocation = tab
		out, err := ChromePlistEmitter(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	s := render("http://127.0.0.1:1/", "")
	if !strings.Contains(s, "<key>HomepageLocation</key>") || strings.Contains(s, "<key>NewTabPageLocation</key>") {
		t.Errorf("homepage only: wrong keys:\n%s", s)
	}
	s = render("", "http://127.0.0.1:1/")
	if strings.Contains(s, "<key>HomepageLocation</key>") || !strings.Contains(s, "<key>NewTabPageLocation</key>") {
		t.Errorf("new tab only: wrong keys:\n%s", s)
	}
}

// Names carries the wording of the comments before the auto-launch and homepage
// keys; it is written when set.
func TestPolicyComments_FromNames(t *testing.T) {
	cfg := Config{Configured: true, Names: Names{
		PlistSchemeComment:   []string{"scheme line one", "scheme line two"},
		PlistHomepageComment: []string{"homepage line"},
	}}
	cfg.Policy.HomepageLocation = "http://127.0.0.1:1/"
	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"<!-- scheme line one\n         scheme line two -->\n    <key>AutoLaunchProtocolsFromOrigins</key>", "<!-- homepage line -->\n    <key>HomepageLocation</key>"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if !strings.Contains(s, "</array>\n\n    <!-- homepage line -->\n") {
		t.Errorf("exactly one blank line must separate the extension list and the homepage comment:\n%s", s)
	}
	if strings.Contains(s, "\n\n\n") {
		t.Errorf("the policy holds two blank lines in a row:\n%s", s)
	}
	cfg.Names.PlistHomepageComment = []string{"bad -- line"}
	if _, err := ChromePlistEmitter(cfg); err == nil {
		t.Error("a comment line holding two hyphens is accepted")
	}
}
