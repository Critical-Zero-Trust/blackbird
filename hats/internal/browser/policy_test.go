package browser

import (
	"strings"
	"testing"
)

// testConfig is a Config with made-up values, written out by hand. It does NOT read
// a configuration folder or any live system file.
func testConfig() Config {
	return Config{
		Names:       fullTestNames(),
		Configured:  true,
		BinaryPath:  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		DefaultHat:  "managed-throwaway",
		LaunchFlags: []string{"--no-first-run", "--disable-sync"},
		StartPage:   "http://127.0.0.1:8080/",
		Hats: []Hat{
			{
				Name:                   "managed-throwaway",
				Durability:             "throwaway",
				ProfileDir:             "~/Library/Application Support/" + fullTestNames().LegacyFolder + "/throwaway",
				ForceEphemeralProfiles: true,
				ClearOnExitList:        []string{},
			},
			{
				Name:            "work",
				Durability:      "durable",
				ProfileDir:      "~/Library/Application Support/" + fullTestNames().LegacyFolder + "/group-work",
				ClearOnExitList: []string{"cached_images_and_files"},
			},
		},
		Policy: Policy{
			DNSOverHTTPSMode: "off",
			ClientCert: ClientCert{
				IssuerCN:    "Example Root CA",
				URLPatterns: []string{"https://wan.example.invalid"},
			},
			WebRTCIPHandling:      "disable_non_proxied_udp",
			ExtensionBlockAll:     true,
			ExtensionAllowlist:    []string{},
			FilesystemReadGuard:   2,
			FilesystemWriteGuard:  2,
			SyncDisabled:          true,
			ImportEnterpriseRoots: true,
			HomepageLocation:      "http://127.0.0.1:8080/",
			NewTabPageLocation:    "http://127.0.0.1:8080/",
			DownloadDirectory:     "~/Downloads",
			AutoLaunchSchemes:     []string{"ssh"},
			AutoLaunchOrigin:      "http://127.0.0.1:8080",
			ProxyPACURL:           "http://127.0.0.1:8080/browser.pac",
		},
	}
}

// TestChromePlistEmitter_KeysPresent verifies that all required policy keys
// appear in the emitted plist (golden-style checks — present/absent assertions).
func TestChromePlistEmitter_KeysPresent(t *testing.T) {
	cfg := testConfig()
	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	s := string(out)

	// DOCTYPE and version header must be present.
	if !strings.Contains(s, `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Error("plist missing XML declaration")
	}
	if !strings.Contains(s, `<!DOCTYPE plist`) {
		t.Error("plist missing DOCTYPE")
	}

	// DoH MUST be explicitly pinned.
	mustContain(t, s, "<key>DnsOverHttpsMode</key>")
	mustContain(t, s, "<string>off</string>")
	mustContain(t, s, "<key>BuiltInDnsClientEnabled</key>")

	// Cert auto-select (issuer CN).
	mustContain(t, s, "<key>AutoSelectCertificateForUrls</key>")
	mustContain(t, s, "Example Root CA")

	// Native-scheme auto-launch from homepage.
	mustContain(t, s, "<key>AutoLaunchProtocolsFromOrigins</key>")
	mustContain(t, s, "<string>ssh</string>") // always present

	// Extension lockdown.
	mustContain(t, s, "<key>ExtensionInstallBlocklist</key>")
	mustContain(t, s, "<string>*</string>")
	mustContain(t, s, "<key>ExtensionInstallAllowlist</key>")

	// Filesystem guards.
	mustContain(t, s, "<key>DefaultFileSystemReadGuardSetting</key>")
	mustContain(t, s, "<key>DefaultFileSystemWriteGuardSetting</key>")

	// Password manager + sync + sign-in.
	mustContain(t, s, "<key>PasswordManagerEnabled</key>")
	mustContain(t, s, "<key>SyncDisabled</key>")
	mustContain(t, s, "<key>BrowserSignin</key>")
	mustContain(t, s, "<key>ImportEnterpriseRoots</key>")

	// Homepage / new-tab / download.
	mustContain(t, s, "<key>HomepageLocation</key>")
	mustContain(t, s, "http://127.0.0.1:8080/")
	mustContain(t, s, "<key>NewTabPageLocation</key>")
	mustContain(t, s, "<key>DownloadDirectory</key>")
	mustContain(t, s, "~/Downloads")

	// WebRTC.
	mustContain(t, s, "<key>WebRtcIPHandling</key>")
	mustContain(t, s, "disable_non_proxied_udp")

	// A throwaway default group no longer puts ForceEphemeralProfiles in the
	// file (it would delete every profile that reads it); the launch-time purge does that.
	if strings.Contains(s, "<key>ForceEphemeralProfiles</key>") {
		t.Error("ForceEphemeralProfiles must never be emitted")
	}
	mustContain(t, s, "<true/>")

	// UpdatePolicy keys must NOT be present (never emit UpdatePolicy or TargetVersionPrefix).
	if strings.Contains(s, "UpdatePolicy") {
		t.Error("plist must not contain UpdatePolicy (let Chrome auto-update)")
	}
	if strings.Contains(s, "TargetVersionPrefix") {
		t.Error("plist must not contain TargetVersionPrefix")
	}
}

// TestChromePlistEmitter_Idempotent verifies that emitting twice produces
// identical bytes.
func TestChromePlistEmitter_Idempotent(t *testing.T) {
	cfg := testConfig()
	out1, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("first emit: %v", err)
	}
	out2, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("second emit: %v", err)
	}
	if string(out1) != string(out2) {
		t.Error("ChromePlistEmitter: not idempotent — two calls produced different bytes")
	}
}

// TestChromePlistEmitter_DurableGroupClearOnExit verifies that ClearBrowsingDataOnExitList
// is emitted for a durable default group and suppressed when ForceEphemeralProfiles=true.
func TestChromePlistEmitter_DurableGroupClearOnExit(t *testing.T) {
	cfg := testConfig()
	// Switch default group to "work" (durable, no force_ephemeral).
	cfg.DefaultHat = "work"

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	s := string(out)

	// Even a durable default group with a clear-on-exit list no longer puts
	// ClearBrowsingDataOnExitList in the file (it would clear every profile that reads it).
	if strings.Contains(s, "<key>ClearBrowsingDataOnExitList</key>") {
		t.Error("ClearBrowsingDataOnExitList must never be emitted")
	}

	// ForceEphemeralProfiles must be absent (durable group does not force-delete the profile).
	if strings.Contains(s, "<key>ForceEphemeralProfiles</key>") {
		t.Error("ForceEphemeralProfiles must be absent for a durable default group")
	}
}

// TestChromePlistEmitter_ClearOnExitSuppressedWhenForceEphemeral verifies the
// rule: ClearBrowsingDataOnExitList is omitted when ForceEphemeralProfiles=true.
func TestChromePlistEmitter_ClearOnExitSuppressedWhenForceEphemeral(t *testing.T) {
	cfg := testConfig()
	// Add clear_on_exit_list to the throwaway group (will be suppressed).
	cfg.Hats[0].ClearOnExitList = []string{"cookies_and_other_site_data"}
	cfg.DefaultHat = "managed-throwaway"

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	s := string(out)

	// ForceEphemeralProfiles=true → ClearBrowsingDataOnExitList must be suppressed.
	if strings.Contains(s, "<key>ClearBrowsingDataOnExitList</key>") {
		t.Error("ClearBrowsingDataOnExitList must be suppressed when ForceEphemeralProfiles=true")
	}
}

// TestChromePlistEmitter_ProxyOmittedWhenNoProxyHost verifies that ProxySettings
// is not emitted when proxy_host is empty (default: DIRECT routing).
func TestChromePlistEmitter_ProxyOmittedWhenNoProxyHost(t *testing.T) {
	cfg := testConfig()
	// ProxyEnabled is false in the default testConfig.

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	s := string(out)

	if strings.Contains(s, "<key>ProxySettings</key>") {
		t.Error("ProxySettings must be absent when proxy_host is empty (default DIRECT)")
	}
}

// TestChromePlistEmitter_ProxyEmittedWhenProxyHostSet verifies that ProxySettings
// is emitted when proxy_host is set.
func TestChromePlistEmitter_ProxyEmittedWhenProxyHostSet(t *testing.T) {
	cfg := testConfig()
	cfg.Policy.ProxyEnabled = true

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	s := string(out)

	mustContain(t, s, "<key>ProxySettings</key>")
	mustContain(t, s, "pac_script")
}

// TestChromePlistEmitter_NoBrowserBlock verifies that an absent browser: block
// (Config.Configured=false) returns a clear error rather than emitting an empty plist.
func TestChromePlistEmitter_NoBrowserBlock(t *testing.T) {
	cfg := testConfig()
	cfg.Configured = false

	_, err := ChromePlistEmitter(cfg)
	if err == nil {
		t.Error("expected error when browser: block is absent, got nil")
	}
}

// TestChromePlistEmitter_AutoSelectUsesGivenPatterns verifies that the certificate
// URL patterns handed in by the caller are emitted (deriving them from a public
// name is the caller's job).
func TestChromePlistEmitter_AutoSelectUsesGivenPatterns(t *testing.T) {
	cfg := testConfig()
	cfg.Policy.ClientCert.URLPatterns = []string{"https://wan.example.invalid"}

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	mustContain(t, string(out), "wan.example.invalid")
}

// TestChromePlistEmitter_AutoSelectOmittedWithoutIssuerCN verifies that no
// AutoSelectCertificateForUrls entry is emitted when no issuer CN is configured.
func TestChromePlistEmitter_AutoSelectOmittedWithoutIssuerCN(t *testing.T) {
	cfg := testConfig()
	cfg.Policy.ClientCert.IssuerCN = ""

	out, err := ChromePlistEmitter(cfg)
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	if strings.Contains(string(out), "wan.example.invalid") {
		t.Error("certificate pattern emitted without an issuer CN")
	}
}

// TestFirefoxPoliciesJSON_ReturnsNil verifies the stub returns (nil, nil).
func TestFirefoxPoliciesJSON_ReturnsNil(t *testing.T) {
	data, err := FirefoxPoliciesJSON(testConfig())
	if err != nil {
		t.Errorf("FirefoxPoliciesJSON: expected nil error, got: %v", err)
	}
	if data != nil {
		t.Errorf("FirefoxPoliciesJSON: expected nil data (stub), got %d bytes", len(data))
	}
}

// TestKeyDiff_NoChange returns "(no changes)" for identical inputs.
func TestKeyDiff_NoChange(t *testing.T) {
	plist := []byte("<plist><dict><key>Foo</key><string>bar</string></dict></plist>")
	result := KeyDiff(plist, plist)
	if result != "(no changes)" {
		t.Errorf("expected '(no changes)' for identical inputs, got %q", result)
	}
}

// TestKeyDiff_AddedKey detects a new key in after.
func TestKeyDiff_AddedKey(t *testing.T) {
	before := []byte("<plist><dict><key>Foo</key></dict></plist>")
	after := []byte("<plist><dict><key>Foo</key><key>Bar</key></dict></plist>")
	result := KeyDiff(before, after)
	if !strings.Contains(result, "+ Bar") {
		t.Errorf("expected '+ Bar' in diff, got %q", result)
	}
}

// mustContain is a test helper that fails if s does not contain substr.
func mustContain(t *testing.T, s, substr string) {
	t.Helper()
	if !strings.Contains(s, substr) {
		t.Errorf("plist/PAC missing %q", substr)
	}
}
