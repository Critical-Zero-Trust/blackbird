package browser

import (
	"strings"
	"testing"
)

// The policy builder never emits the two keys that destroy profile data.
const (
	keyForceEphemeral = "<key>ForceEphemeralProfiles</key>"
	keyClearOnExit    = "<key>ClearBrowsingDataOnExitList</key>"
)

func emitFor(t *testing.T, cfg Config) string {
	t.Helper()
	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	return string(out)
}

// Every hat, durable or not, default or not, sets both hygiene settings: neither
// key is emitted, whichever hat is the default.
func TestPolicy_NeverEmitsDataDestroyingKeys(t *testing.T) {
	for _, def := range []string{"managed-throwaway", "work", ""} {
		cfg := testConfig()
		cfg.DefaultHat = def
		for i := range cfg.Hats {
			cfg.Hats[i].ForceEphemeralProfiles = true
			cfg.Hats[i].ClearOnExitList = []string{"cookies_and_other_site_data", "passwords"}
		}
		s := emitFor(t, cfg)
		for _, k := range []string{keyForceEphemeral, keyClearOnExit} {
			if strings.Contains(s, k) {
				t.Errorf("default hat %q: policy carries %s (never emitted)", def, k)
			}
		}
	}
}

// A durable hat's data cannot be made ephemeral or cleared by the policy: the
// emitted bytes are identical whatever the hats' hygiene settings are.
func TestPolicy_HygieneSettingsDoNotChangeThePolicy(t *testing.T) {
	for _, def := range []string{"managed-throwaway", "work"} {
		plain := testConfig()
		loud := testConfig()
		plain.DefaultHat, loud.DefaultHat = def, def
		for i := range plain.Hats {
			plain.Hats[i].ForceEphemeralProfiles = false
			plain.Hats[i].ClearOnExitList = nil
			loud.Hats[i].ForceEphemeralProfiles = true
			loud.Hats[i].ClearOnExitList = []string{"browsing_history"}
		}
		if emitFor(t, loud) != emitFor(t, plain) {
			t.Errorf("default hat %q: hygiene settings changed the policy bytes", def)
		}
	}
}

// The structural refusal. A key name injected through any
// free-text policy string is refused with an error naming the key; nothing is returned.
func TestPolicy_RefusesKeyNameInjectedThroughPolicyString(t *testing.T) {
	inject := "~/Downloads</string><key>ForceEphemeralProfiles</key><true/><key>X</key><string>x"
	cfg := testConfig()
	cfg.Policy.DownloadDirectory = inject
	out, err := ChromePlistEmitter(cfg)
	if err == nil || !strings.Contains(err.Error(), "ForceEphemeralProfiles") {
		t.Fatalf("want an error naming ForceEphemeralProfiles, got %v", err)
	}
	if out != nil {
		t.Errorf("nothing may be returned on refusal, got %d bytes", len(out))
	}

	cfg = testConfig()
	cfg.Policy.HomepageLocation = "http://x/</string><key>ClearBrowsingDataOnExitList</key><array/><string>"
	out, err = ChromePlistEmitter(cfg)
	if err == nil || !strings.Contains(err.Error(), "ClearBrowsingDataOnExitList") || out != nil {
		t.Errorf("want a refusal naming ClearBrowsingDataOnExitList and no output, got %v / %d bytes", err, len(out))
	}
}

// Accepted cost: a legitimate value that merely contains a key name as text is refused too,
// and the message says so.
func TestPolicy_RefusesKeyNameAsPlainText(t *testing.T) {
	cfg := testConfig()
	cfg.Policy.DownloadDirectory = "~/notes-on-ForceEphemeralProfiles"
	_, err := ChromePlistEmitter(cfg)
	if err == nil || !strings.Contains(err.Error(), "merely contains the name as text") {
		t.Fatalf("want a refusal that says plain text is refused too, got %v", err)
	}
}

// The guard itself, independent of any template: a template that emits either key
// under any condition (proxy, hygiene, default hat) is caught by the same check.
func TestRefuseDataDestroyingKeys_Direct(t *testing.T) {
	for _, k := range []string{"ForceEphemeralProfiles", "ClearBrowsingDataOnExitList"} {
		err := refuseDataDestroyingKeys([]byte("<plist><key>" + k + "</key></plist>"))
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s not refused: %v", k, err)
		}
	}
	if err := refuseDataDestroyingKeys([]byte("<plist><key>Other</key></plist>")); err != nil {
		t.Errorf("clean output refused: %v", err)
	}
}

// Proxy on, every hygiene setting on every hat: neither key, no error.
func TestPolicy_NeverEmitsKeys_WithProxyAndEveryHygieneSetting(t *testing.T) {
	cfg := testConfig()
	cfg.Policy.ProxyEnabled = true
	for i := range cfg.Hats {
		cfg.Hats[i].ForceEphemeralProfiles = true
		cfg.Hats[i].ClearOnExitList = []string{"cookies_and_other_site_data", "passwords"}
	}
	s := emitFor(t, cfg)
	mustContain(t, s, "<key>ProxySettings</key>")
	for _, k := range []string{keyForceEphemeral, keyClearOnExit} {
		if strings.Contains(s, k) {
			t.Errorf("policy carries %s", k)
		}
	}
}

// The refusal reads the output as XML and compares the decoded
// text of every <key> element, so encoded spellings are refused. Assertions are on
// the refusal naming the decoded key, not on the raw text.
func TestRefuseDataDestroyingKeys_EncodedForms(t *testing.T) {
	cases := map[string]struct{ in, key string }{
		"charref":         {"<key>&#70;orceEphemeralProfiles</key><true/>", "ForceEphemeralProfiles"},
		"hexref":          {"<key>&#x46;orceEphemeralProfiles</key><true/>", "ForceEphemeralProfiles"},
		"cdata-split":     {"<key><![CDATA[Force]]>EphemeralProfiles</key><true/>", "ForceEphemeralProfiles"},
		"comment-between": {"<key>Force<!-- c -->EphemeralProfiles</key><true/>", "ForceEphemeralProfiles"},
		"charref-clear":   {"<key>&#67;learBrowsingDataOnExitList</key><array><string>passwords</string></array>", "ClearBrowsingDataOnExitList"},
		"text+cdata+ref":  {"<key>Clear<![CDATA[Browsing]]>&#68;ataOnExitList</key><array/>", "ClearBrowsingDataOnExitList"},
	}
	for name, c := range cases {
		err := refuseDataDestroyingKeys([]byte("<plist><dict>" + c.in + "</dict></plist>"))
		if err == nil || !strings.Contains(err.Error(), `decodes to "`+c.key+`"`) {
			t.Errorf("%s: want a decoded-key refusal for %s, got %v", name, c.key, err)
		}
	}
}

// Through the emitter: four encoded inputs, set as a configuration string
// that is written into the file unescaped, are refused and nothing is returned.
func TestPolicy_RefusesEncodedKeyInjectedThroughPolicyString(t *testing.T) {
	for name, frag := range map[string]string{
		"charref": "<key>&#70;orceEphemeralProfiles</key><true/>",
		"hexref":  "<key>&#x46;orceEphemeralProfiles</key><true/>",
		"cdata":   "<key><![CDATA[Force]]>EphemeralProfiles</key><true/>",
		"clear":   "<key>&#67;learBrowsingDataOnExitList</key><array><string>passwords</string></array>",
	} {
		cfg := testConfig()
		cfg.Policy.DownloadDirectory = "~/Downloads</string>" + frag + "<key>X</key><string>x"
		out, err := ChromePlistEmitter(cfg)
		if err == nil || out != nil || !strings.Contains(err.Error(), "decodes to") {
			t.Errorf("%s: want a refusal and no output, got out=%d bytes err=%v", name, len(out), err)
		}
	}
}

// A template that emits an encoded key under a condition is refused by the
// same check, exercised on the guard directly.
func TestRefuseDataDestroyingKeys_EncodedMutantShape(t *testing.T) {
	out := []byte("<plist><dict><key>ProxySettings</key><dict/>\n    <key>&#67;learBrowsingDataOnExitList</key><array><string>passwords</string></array>\n</dict></plist>")
	if err := refuseDataDestroyingKeys(out); err == nil {
		t.Error("encoded-key output not refused")
	}
}

// A document the decoder cannot read to the end is refused, with a message that says so.
func TestRefuseDataDestroyingKeys_UnreadableRefused(t *testing.T) {
	for name, in := range map[string]string{
		"unclosed":       "<plist><dict><key>Other</key>",
		"undefined-ent":  "<plist><key>Other&nbsp;</key></plist>",
		"bad-after-key":  "<plist><key>Other</key></plist><",
		"mismatched-end": "<plist><key>A</plist>",
	} {
		err := refuseDataDestroyingKeys([]byte(in))
		if err == nil || !strings.Contains(err.Error(), "not readable XML") {
			t.Errorf("%s: want an unreadable-XML refusal, got %v", name, err)
		}
	}
}

// Clean keys, including ones that merely start with or contain part of a name
// and a nested element inside <key>, are not refused.
func TestRefuseDataDestroyingKeys_CleanDecodedKeysPass(t *testing.T) {
	for _, in := range []string{
		"<plist><dict><key>Force</key><key>EphemeralProfiles</key><string>ForceEphemeralProfile</string></dict></plist>",
		"<plist><dict><key>Fo&#114;ce</key><key>A<!-- c -->B</key></dict></plist>",
	} {
		if err := refuseDataDestroyingKeys([]byte(in)); err != nil {
			t.Errorf("clean input refused: %v", err)
		}
	}
}
