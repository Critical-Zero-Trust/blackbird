// Package browser implements the browser command family:
// emit (Chrome managed plist + PAC file), launch (secure hand-off launcher),
// plan (declared-vs-actual diff), and status (current-state reporter).
//
// The managed plist is emitted for a device-management system to deliver. This
// package never writes to /Library/Managed Preferences directly — that path
// needs root, and only the policy commands of a caller use it.
package browser

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"unicode"
)

// ManagedPrefsPlistName is the staged filename written by `browser emit`.
// A device-management system delivers this to /Library/Managed Preferences/com.google.Chrome.plist.
const ManagedPrefsPlistName = "com.google.Chrome.managed.plist"

// PACFileName is the PAC file name written alongside the plist.
const PACFileName = "browser.pac"

// ManagedPolicyPath is the macOS root-owned managed-preferences path Chrome
// reads enterprise policy from. Writing here needs root.
const ManagedPolicyPath = "/Library/Managed Preferences/com.google.Chrome.plist"

// plistTemplate is the Chrome managed-prefs plist. Using text/template over
// hand-rolled string concatenation for readability on a larger bundle.
// Key order is deterministic (alphabetical within each logical group) so
// `emit` is idempotent — identical bytes for identical configuration input.
//
// Template data: plistData struct (below).
//
// Rationale for text/template + bytes.Buffer over encoding/plist:
// The Chrome managed-prefs format requires a specific DOCTYPE declaration and
// deterministic key ordering that a generic plist encoder would not preserve.
const plistTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    {{.BannerComment}}
{{.SchemeBlock}}    <key>AutoLaunchProtocolsFromOrigins</key>
    <array>
{{- range .NativeSchemes}}
      <dict>
        <key>allowed_origins</key>
        <array>
          <string>{{$.HomepageOrigin}}</string>
        </array>
        <key>protocol</key>
        <string>{{.}}</string>
      </dict>
{{- end}}
    </array>

{{- if .AutoSelectCertURLs}}
    {{.CertComment}}
    <key>AutoSelectCertificateForUrls</key>
    <array>
{{- range .AutoSelectCertURLs}}
      <string>{{.}}</string>
{{- end}}
    </array>
{{- end}}

    {{.DNSComment}}
    <key>BuiltInDnsClientEnabled</key>
    <{{if .BuiltInDNSClientEnabled}}true{{else}}false{{end}}/>
    <key>BrowserSignin</key>
    <integer>{{.BrowserSignin}}</integer>

    <!-- Pin download directory outside the ephemeral profile so downloads
         persist across throwaway group launches. -->
    <key>DefaultFileSystemReadGuardSetting</key>
    <integer>{{.FilesystemReadGuard}}</integer>
    <key>DefaultFileSystemWriteGuardSetting</key>
    <integer>{{.FilesystemWriteGuard}}</integer>
    <key>DownloadDirectory</key>
    <string>{{.DownloadDirectory}}</string>

    <key>DnsOverHttpsMode</key>
    <string>{{.DNSOverHTTPSMode}}</string>
{{- if .DNSOverHTTPSTemplates}}
    <key>DnsOverHttpsTemplates</key>
    <string>{{.DNSOverHTTPSTemplates}}</string>
{{- end}}

    <!-- Extension lockdown: block all by default, permit only explicitly-named IDs. -->
    <key>ExtensionInstallBlocklist</key>
    <array>
{{- if .ExtensionBlockAll}}
      <string>*</string>
{{- end}}
    </array>
    <key>ExtensionInstallAllowlist</key>
    <array>
{{- range .ExtensionAllowlist}}
      <string>{{.}}</string>
{{- end}}
    </array>
{{if .HomepageLocation}}
{{.HomepageBlock}}    <key>HomepageLocation</key>
    <string>{{.HomepageLocation}}</string>
{{end}}
    <key>ImportEnterpriseRoots</key>
    <{{if .ImportEnterpriseRoots}}true{{else}}false{{end}}/>
{{if .NewTabPageLocation}}
    <key>NewTabPageLocation</key>
    <string>{{.NewTabPageLocation}}</string>
{{end}}
    <key>PasswordManagerEnabled</key>
    <{{if .PasswordManagerEnabled}}true{{else}}false{{end}}/>

{{- if .ProxySettings}}
    <!-- PAC-driven traffic steering (proxy_host set by the owner). -->
    <key>ProxySettings</key>
    <dict>
      <key>ProxyMode</key>
      <string>pac_script</string>
      <key>ProxyPacUrl</key>
      <string>{{.ProxyPACUrl}}</string>
      <key>ProxyPacMandatory</key>
      <{{if .ProxyPACMandatory}}true{{else}}false{{end}}/>
    </dict>
{{- end}}

    <key>SyncDisabled</key>
    <{{if .SyncDisabled}}true{{else}}false{{end}}/>

    <!-- WebRTC: prevent STUN/ICE from leaking the real LAN/tunnel IP. -->
    <key>WebRtcIPHandling</key>
    <string>{{.WebRTCIPHandling}}</string>
</dict>
</plist>
`

// plistData is the data struct populated from the configuration and passed to plistTemplate.
type plistData struct {
	// XML comments (from Config.Names, or the neutral defaults), already rendered.
	BannerComment string
	CertComment   string
	DNSComment    string
	// SchemeBlock and HomepageBlock are the indented comments written before the
	// auto-launch key and the homepage key, with their line ends; empty (or, for
	// SchemeBlock, a bare line end) when Names gives no wording.
	SchemeBlock   string
	HomepageBlock string

	// AutoLaunchProtocolsFromOrigins data.
	NativeSchemes  []string
	HomepageOrigin string

	// AutoSelectCertificateForUrls — JSON-encoded strings (one per pattern).
	// Built via encoding/json for correct escaping.
	AutoSelectCertURLs []string

	// DoH.
	DNSOverHTTPSMode        string
	DNSOverHTTPSTemplates   string
	BuiltInDNSClientEnabled bool

	// Extension lockdown.
	ExtensionBlockAll  bool
	ExtensionAllowlist []string

	// Filesystem guards.
	FilesystemReadGuard  int
	FilesystemWriteGuard int

	// Credential + sync.
	PasswordManagerEnabled bool
	SyncDisabled           bool
	BrowserSignin          int
	ImportEnterpriseRoots  bool

	// Homepage / download.
	HomepageLocation   string
	NewTabPageLocation string
	DownloadDirectory  string

	// WebRTC.
	WebRTCIPHandling string

	// Proxy (only when proxy_host is set).
	ProxySettings     bool // true = emit the ProxySettings dict
	ProxyPACUrl       string
	ProxyPACMandatory bool
}

// ChromePlistEmitter generates the Chrome managed-prefs plist from the configuration's
// browser and hat settings. The output is deterministic (idempotent).
//
// The plist writes AutoLaunchProtocolsFromOrigins + AutoSelectCertificateForUrls when configured, and
// the full hardening bundle from the browser.policy block. This file is the
// reference artifact for a device-management system to deliver — it is NEVER written to
// /Library/Managed Preferences directly by this function.
//
// Callers validate the configuration (and its BrowserWarnings) before calling.
func ChromePlistEmitter(cfg Config) ([]byte, error) {
	if !cfg.Configured {
		hint := ""
		if cfg.Names.EmitCommand != "" {
			hint = " — run `" + cfg.Names.EmitCommand + "` only when browser: is configured"
		}
		return nil, fmt.Errorf("browser: the configuration has no browser block%s", hint)
	}

	data, err := buildPlistData(cfg)
	if err != nil {
		return nil, fmt.Errorf("browser policy: build plist data: %w", err)
	}

	out, err := renderPlist(plistTemplate, data)
	if err != nil {
		return nil, err
	}
	if err := refuseDataDestroyingKeys(out); err != nil {
		return nil, err
	}
	return out, nil
}

// renderPlist parses the template text and runs it on data. The emitter passes the
// program's own template and the data it built for it; the text is a parameter so that
// the two failures can be reached by a test with a template that is wrong.
func renderPlist(text string, data any) ([]byte, error) {
	tmpl, err := template.New("plist").Parse(text)
	if err != nil {
		return nil, fmt.Errorf("browser policy: parse plist template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("browser policy: execute plist template: %w", err)
	}
	return buf.Bytes(), nil
}

// dataDestroyingKeys are the two Chrome policy keys that act on every profile
// reading the bundle-wide file, durable hats and ordinary browsers included
// The builder never emits them.
var dataDestroyingKeys = []string{"ForceEphemeralProfiles", "ClearBrowsingDataOnExitList"}

// refuseDataDestroyingKeys is the structural guard behind that rule: whatever the
// source of the text (a template branch, or a configuration string written into the
// file unescaped), rendered output that carries either key is an error and
// nothing is returned. Two checks. (1) The raw text is searched for the key
// names. (2) The output is decoded with encoding/xml to the end and the full
// decoded text of every <key> element (character references, entities and
// CDATA resolved, comments skipped, split character data joined) is compared
// with the names, so an encoded spelling that a plist parser reads as the key is
// refused. Output the decoder cannot read to the end cannot be judged and is
// refused too. Accepted cost: a legitimate value that merely contains a key name
// as text is refused as well.
func refuseDataDestroyingKeys(out []byte) error {
	for _, k := range dataDestroyingKeys {
		if bytes.Contains(out, []byte(k)) {
			return fmt.Errorf("browser policy: refusing to emit the policy: the rendered text contains the key name %q, which the policy must never carry (it acts on every profile that reads the file); this also refuses a configuration value that merely contains the name as text — remove it from the browser: policy strings", k)
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(out))
	inKey := 0 // depth inside the current <key> element; 0 = not in one
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("browser policy: refusing to emit the policy: the rendered text is not readable XML, so it cannot be checked for the keys the policy must never carry: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if inKey > 0 {
				inKey++
			} else if t.Name.Local == "key" {
				inKey = 1
				text.Reset()
			}
		case xml.CharData:
			if inKey > 0 {
				text.Write(t)
			}
		case xml.EndElement:
			if inKey > 0 {
				inKey--
				if inKey == 0 {
					got := strings.TrimSpace(text.String())
					for _, k := range dataDestroyingKeys {
						if got == k {
							return fmt.Errorf("browser policy: refusing to emit the policy: a <key> element decodes to %q, which the policy must never carry (it acts on every profile that reads the file); the text spells it in an encoded form (character reference, entity, CDATA or split text) — remove it from the browser: policy strings", k)
						}
					}
				}
			}
		}
	}
	return nil
}

// buildPlistData populates plistData from the configuration. Inputs that depend
// on the calling program (native schemes, certificate URL
// patterns, loopback homepage, PAC URL) arrive already resolved in cfg.Policy.
func buildPlistData(cfg Config) (plistData, error) {
	p := cfg.Policy

	banner, err := plistComment(cfg.Names.PlistBanner, "Managed Chrome policy. DO NOT EDIT — regenerate it instead.")
	if err != nil {
		return plistData{}, err
	}
	certComment, err := plistComment(cfg.Names.PlistCertComment, "auto-select the client certificate for the listed URLs so a fresh tab presents it instead of failing mutual TLS.")
	if err != nil {
		return plistData{}, err
	}
	dnsComment, err := plistComment(cfg.Names.PlistDNSComment, `pin Chrome to the OS resolver. "off" means Chrome never upgrades to DoH on its own.`)
	if err != nil {
		return plistData{}, err
	}

	schemeBlock := "\n"
	if len(cfg.Names.PlistSchemeComment) > 0 {
		c, err := plistComment(cfg.Names.PlistSchemeComment, "")
		if err != nil {
			return plistData{}, err
		}
		schemeBlock = "\n    " + c + "\n"
	}
	homepageBlock := ""
	if len(cfg.Names.PlistHomepageComment) > 0 {
		c, err := plistComment(cfg.Names.PlistHomepageComment, "")
		if err != nil {
			return plistData{}, err
		}
		homepageBlock = "    " + c + "\n"
	}

	// ── AutoLaunchProtocolsFromOrigins ────────────────────────────────────────
	schemes := p.AutoLaunchSchemes

	// ── AutoSelectCertificateForUrls ──────────────────────────────────────────
	// Built via encoding/json for correct escaping of the inner JSON object.
	// Not injected here: URL patterns from other sources; they come from the input only.
	var certURLs []string
	cs := p.ClientCert
	if cs.IssuerCN != "" {
		for _, pat := range cs.URLPatterns {
			filter := map[string]interface{}{
				"ISSUER": map[string]string{"CN": cs.IssuerCN},
			}
			entry := map[string]interface{}{
				"pattern": pat,
				"filter":  filter,
			}
			j, err := json.Marshal(entry)
			if err != nil {
				return plistData{}, fmt.Errorf("AutoSelectCertificateForUrls JSON encode: %w", err)
			}
			certURLs = append(certURLs, string(j))
		}
	}

	// ── DoH mode ─────────────────────────────────────────────────────────────
	dohMode := p.DNSOverHTTPSMode
	if dohMode == "" {
		dohMode = "off" // safe default: OS resolver (the system resolver)
	}

	// ── Filesystem guards ─────────────────────────────────────────────────────
	fsRead := p.FilesystemReadGuard
	if fsRead == 0 {
		fsRead = 2 // default: block
	}
	fsWrite := p.FilesystemWriteGuard
	if fsWrite == 0 {
		fsWrite = 2 // default: block
	}

	// ── Homepage / download ───────────────────────────────────────────────────
	homepageLoc := p.HomepageLocation
	newTabLoc := p.NewTabPageLocation
	dlDir := p.DownloadDirectory
	if dlDir == "" {
		dlDir = "~/Downloads"
	}

	// ── WebRTC ────────────────────────────────────────────────────────────────
	webRTC := p.WebRTCIPHandling
	if webRTC == "" {
		webRTC = "disable_non_proxied_udp"
	}

	// ── Data hygiene: deliberately NOT in the policy ──────────────────────────
	// The file applies to every Chrome profile that reads it, durable hats
	// included, so ForceEphemeralProfiles (Chrome deletes the whole profile at the
	// next start) and ClearBrowsingDataOnExitList (Chrome clears named kinds of
	// data on exit) are never emitted, whatever any hat sets. A throwaway hat is
	// kept clean by the launch-time purge of its own folder (launch.go).

	return plistData{
		BannerComment:           banner,
		CertComment:             certComment,
		DNSComment:              dnsComment,
		SchemeBlock:             schemeBlock,
		HomepageBlock:           homepageBlock,
		NativeSchemes:           schemes,
		HomepageOrigin:          p.AutoLaunchOrigin,
		AutoSelectCertURLs:      certURLs,
		DNSOverHTTPSMode:        dohMode,
		DNSOverHTTPSTemplates:   p.DOHTemplate,
		BuiltInDNSClientEnabled: p.BuiltInDNSClientEnabled,
		ExtensionBlockAll:       p.ExtensionBlockAll,
		ExtensionAllowlist:      p.ExtensionAllowlist,
		FilesystemReadGuard:     fsRead,
		FilesystemWriteGuard:    fsWrite,
		PasswordManagerEnabled:  p.PasswordManagerEnabled,
		SyncDisabled:            p.SyncDisabled,
		BrowserSignin:           p.BrowserSignin,
		ImportEnterpriseRoots:   p.ImportEnterpriseRoots,
		HomepageLocation:        homepageLoc,
		NewTabPageLocation:      newTabLoc,
		DownloadDirectory:       dlDir,
		WebRTCIPHandling:        webRTC,
		ProxySettings:           p.ProxyEnabled,
		ProxyPACUrl:             p.ProxyPACURL,
		ProxyPACMandatory:       p.ProxyPACMandatory,
	}, nil
}

// installRun executes a command, returning combined output as part of any error. No
// policy writer calls it any more: every writer sets and clears the
// immutable flag through a descriptor (policyFchflags), never by path. It stays as the
// seam the tests use to prove that no by-path flag command is run.
var installRun = func(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Seams of the policy writers, Plan and Status: the effective-user check, the ownership
// change and the installed policy path, so a test can reach the success path without
// root. Defaults are the real calls. The ownership change takes the open temporary
// file, never its name: fchown cannot be redirected by a link.
var (
	installGeteuid                                     = os.Geteuid
	installChown        func(*os.File, int, int) error = (*os.File).Chown
	installedPolicyPath                                = ManagedPolicyPath
)

// FirefoxPoliciesJSON is a stub for a Firefox policy emitter that is not built.
// Returns (nil, nil): callers must handle nil output gracefully.
// A Firefox policies.json emitter is not implemented.
func FirefoxPoliciesJSON(_ Config) ([]byte, error) {
	return nil, nil
}

// KeyDiff returns a human-readable key-level diff between two plist byte slices.
// Used by `browser emit` to print what changed. Returns lines like
// "  DnsOverHttpsMode: \"automatic\" → \"off\"" or "+ NewKey" / "- RemovedKey".
// This is a simple line-based diff intended for human review, not binary patch.
func KeyDiff(before, after []byte) string {
	if bytes.Equal(before, after) {
		return "(no changes)"
	}
	// Parse key names from both plists by scanning for <key> lines.
	beforeKeys := extractPlistKeys(before)
	afterKeys := extractPlistKeys(after)

	var sb strings.Builder
	// Keys present in after but not before → added.
	for _, k := range afterKeys {
		found := false
		for _, bk := range beforeKeys {
			if bk == k {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintf(&sb, "  + %s\n", k)
		}
	}
	// Keys present in before but not after → removed.
	for _, k := range beforeKeys {
		found := false
		for _, ak := range afterKeys {
			if ak == k {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintf(&sb, "  - %s\n", k)
		}
	}
	if sb.Len() == 0 {
		return "(content changed, same keys)"
	}
	return sb.String()
}

// extractPlistKeys pulls out the string values of all <key>…</key> elements
// in a plist byte slice. Used for key-level diffing in KeyDiff.
func extractPlistKeys(data []byte) []string {
	var keys []string
	s := string(data)
	for {
		start := strings.Index(s, "<key>")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], "</key>")
		if end < 0 {
			break
		}
		key := s[start+5 : start+end]
		keys = append(keys, key)
		s = s[start+end+6:]
	}
	return keys
}

// plistComment renders lines as one XML comment, continuation lines indented to
// align under the first. Empty lines selects the single fallback line. A line
// containing "--" is refused: it would end the comment early or break the XML.
func plistComment(lines []string, fallback string) (string, error) {
	if len(lines) == 0 {
		lines = []string{fallback}
	}
	for _, l := range lines {
		if strings.Contains(l, "--") {
			return "", fmt.Errorf("browser policy: plist comment line contains \"--\"")
		}
	}
	return "<!-- " + strings.Join(lines, "\n         ") + " -->", nil
}

// Owner marker of the machine-wide policy file. The marker is
// one XML comment line, which Chrome ignores: `<!-- policy-owner: NAME -->`. A file
// with no marker is taken to be another tool's legacy file. Install does not read or
// write the marker; only InstallOwned and Remove do.
const policyOwnerPrefix = "<!-- policy-owner: "

var (
	policyOwnerRE     = regexp.MustCompile(`(?m)^[ \t]*<!-- policy-owner: ([A-Za-z0-9._:-]{1,128}) -->[ \t]*\r?$`)
	policyOwnerNameRE = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

// maxPolicyFile bounds what the owner check reads of an existing policy file.
const maxPolicyFile = 1 << 20

// PolicyOwner reports the owner named by the marker in plist. ok is false when the
// file has no marker. A file that mentions the marker text without being exactly one
// well-formed marker line returns ok=false and malformed=true: callers treat it as
// foreign.
func PolicyOwner(plist []byte) (owner string, ok, malformed bool) {
	m := policyOwnerRE.FindAllSubmatch(plist, -1)
	switch {
	case len(m) == 1 && bytes.Count(plist, []byte("policy-owner:")) == 1:
		return string(m[0][1]), true, false
	case len(m) == 0 && !bytes.Contains(plist, []byte("policy-owner:")):
		return "", false, false
	default:
		return "", false, true
	}
}

// readInstalledPolicy reads the installed policy file without following a symbolic
// link. exists=false means nothing is there. info is the identity of the file that
// was read, taken from the same open file as the bytes.
func readInstalledPolicy() (data []byte, info os.FileInfo, exists bool, err error) {
	fi, err := os.Lstat(installedPolicyPath)
	if os.IsNotExist(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, true, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, true, fmt.Errorf("%s is not a regular file", installedPolicyPath)
	}
	if fi.Size() > maxPolicyFile {
		return nil, nil, true, fmt.Errorf("%s is larger than %d bytes", installedPolicyPath, maxPolicyFile)
	}
	f, err := os.OpenFile(installedPolicyPath, os.O_RDONLY|policyOpenFlags, 0)
	if err != nil {
		return nil, nil, true, err
	}
	defer f.Close()
	got, err := f.Stat()
	if err != nil {
		return nil, nil, true, err
	}
	if !got.Mode().IsRegular() || got.Size() > maxPolicyFile {
		return nil, nil, true, fmt.Errorf("%s is not a regular file of at most %d bytes", installedPolicyPath, maxPolicyFile)
	}
	data, err = io.ReadAll(io.LimitReader(f, maxPolicyFile+1))
	if err == nil && len(data) > maxPolicyFile {
		err = fmt.Errorf("%s is larger than %d bytes", installedPolicyPath, maxPolicyFile)
	}
	return data, got, true, err
}

// PolicyInfo describes the installed machine-wide policy file for Plan, Status and
// the hats command. Err is set when the file is there (or its state is unknown) but
// could not be read.
type PolicyInfo struct {
	Exists, Marked, Malformed bool
	Owner                     string
	Err                       error
}

// InstalledPolicy reads the installed policy file's owner marker without following a
// link and without writing.
func InstalledPolicy() PolicyInfo {
	data, _, exists, err := readInstalledPolicy()
	if err != nil {
		return PolicyInfo{Exists: exists, Err: err}
	}
	if !exists {
		return PolicyInfo{}
	}
	owner, ok, malformed := PolicyOwner(data)
	return PolicyInfo{Exists: true, Marked: ok, Malformed: malformed, Owner: owner}
}

// RefusalFor returns why InstallOwned and Remove would refuse the file for owner, or
// "" when they would not (no file, or the file carries owner's marker).
func (p PolicyInfo) RefusalFor(owner string) string {
	switch {
	case p.Err != nil:
		return "the file could not be read: " + p.Err.Error()
	case !p.Exists:
		return ""
	case p.Malformed:
		return "its owner marker is unreadable (malformed or repeated)"
	case !p.Marked:
		return "it has no owner marker, so another tool owns it"
	case p.Owner != owner:
		return "it is marked as owned by " + p.Owner
	}
	return ""
}

// InstalledPolicyOwner reads the installed policy file's owner marker for Plan,
// Status and callers. exists=false: no file. ok=false with exists=true: unmarked,
// malformed or unreadable (an unmarked file is another tool's legacy file).
func InstalledPolicyOwner() (owner string, ok, exists bool) {
	p := InstalledPolicy()
	return p.Owner, p.Marked, p.Exists
}

// MarkedPolicy returns plist as InstallOwned would write it: with owner's marker.
func MarkedPolicy(plist []byte, owner string) ([]byte, error) { return withOwnerMarker(plist, owner) }

// withOwnerMarker returns plist with the marker line after the first top-level
// `<dict>` line. A plist that already mentions the marker is refused.
func withOwnerMarker(plist []byte, owner string) ([]byte, error) {
	if !policyOwnerNameRE.MatchString(owner) {
		return nil, fmt.Errorf("policy owner %q is not valid (1 to 128 of letters, digits and . _ : -)", owner)
	}
	if bytes.Contains(plist, []byte("policy-owner:")) {
		return nil, errors.New("the policy to install already carries an owner marker; refusing")
	}
	const dict = "<dict>\n"
	i := bytes.Index(plist, []byte(dict))
	if i < 0 {
		return nil, errors.New("the policy to install has no <dict> line to place the owner marker after")
	}
	i += len(dict)
	out := make([]byte, 0, len(plist)+len(owner)+48)
	out = append(out, plist[:i]...)
	out = append(out, "    "+policyOwnerPrefix+owner+" -->\n"...)
	return append(out, plist[i:]...), nil
}

// policyAfterRead is called after the policy file was read and before its owner is
// judged; a variable so that tests can interleave another writer there.
var policyAfterRead = func() {}

// policyBeforePlace is called after the last check of the policy path and right before
// the file is put there; a variable so that tests can put another file there.
var policyBeforePlace = func() {}

// policyAfterRename is called right after the temporary file was renamed into place and
// before the path is compared with the written file; a variable so that tests can put
// another file there.
var policyAfterRename = func() {}

// checkPolicyOwnedBy refuses unless the installed file is absent or marked by owner.
// It returns the identity of the file whose bytes carried the marker (nil when the
// file is absent), so that the change can be bound to that very file.
func checkPolicyOwnedBy(owner string, mustExist bool) (os.FileInfo, error) {
	info, _, _, err := checkPolicy(owner, mustExist, false)
	return info, err
}

// Why the replacing writer did not read the installed file (replace mode only): it
// is replaced or removed all the same, but never opened for reading, followed
// or compared.
const (
	policyNotRegular = "not a regular file: not compared"
	policyTooLarge   = "too large to compare"
)

// checkPolicy is checkPolicyOwnedBy, also returning the bytes that were judged. With
// replace set the replacing writer's rule applies (a tool that replaces owns the file
// whenever it is present): a file that is unmarked, marked by anyone, or has an unreadable marker is
// accepted. A link, a file that is not a regular file and a regular file over the
// size limit are accepted too but never read or followed: the returned note says why
// no bytes were compared, and the identity returned is the one of the entry itself
// (the link, not its target), so the change replaces or removes that entry. Only a
// folder at the path, a file that cannot be examined, or one that changed under the
// check is refused.
func checkPolicy(owner string, mustExist, replace bool) (os.FileInfo, []byte, string, error) {
	if replace {
		fi, err := os.Lstat(installedPolicyPath)
		switch {
		case err == nil:
			note := ""
			switch {
			case fi.IsDir():
				return nil, nil, "", fmt.Errorf("%s is a folder: it cannot be replaced or removed here; nothing changed", installedPolicyPath)
			case !fi.Mode().IsRegular():
				note = policyNotRegular
			case fi.Size() > maxPolicyFile:
				note = policyTooLarge
			}
			if note != "" {
				// Nothing was read; clearPolicyFlag compares the path with fi once more
				// before anything is changed.
				policyAfterRead()
				return fi, nil, note, nil
			}
		case !os.IsNotExist(err):
			return nil, nil, "", fmt.Errorf("cannot read %s: %w", installedPolicyPath, err)
		}
	}
	data, info, exists, err := readInstalledPolicy()
	if err != nil {
		return nil, nil, "", fmt.Errorf("cannot read %s: %w", installedPolicyPath, err)
	}
	if !exists {
		if mustExist {
			return nil, nil, "", errNoPolicy
		}
		return nil, nil, "", nil
	}
	policyAfterRead()
	if !replace {
		have, ok, malformed := PolicyOwner(data)
		switch {
		case malformed:
			return nil, nil, "", fmt.Errorf("%s has an unreadable owner marker; refusing, file unchanged", installedPolicyPath)
		case !ok:
			return nil, nil, "", fmt.Errorf("%s exists and has no owner marker: another tool owns it; refusing, file unchanged", installedPolicyPath)
		case have != owner:
			return nil, nil, "", fmt.Errorf("%s is marked as owned by %q, not %q; refusing, file unchanged", installedPolicyPath, have, owner)
		}
	}
	if !samePolicyFile(info) {
		if replace {
			return nil, nil, "", fmt.Errorf("%s changed while it was being read; refusing, file unchanged", installedPolicyPath)
		}
		return nil, nil, "", fmt.Errorf("%s changed while hats was reading it; refusing, file unchanged", installedPolicyPath)
	}
	return info, data, "", nil
}

// policyImmutable reports whether the file has the user immutable flag (uchg); a
// variable so that tests can state the flag without a real chflags.
var policyImmutable = fileImmutable

// policyUnlink removes a file; a variable so that tests can fail or interleave it.
var policyUnlink = os.Remove

var errNoPolicy = errors.New("no policy file installed")

// samePolicyFile reports whether the file now at the policy path is the one that was
// checked (same device and inode, size and modification time). It narrows the window
// between check and change; it cannot close it. The one lock (lockPolicyDir) keeps the
// other writers of this module out, not a tool that takes no lock.
func samePolicyFile(checked os.FileInfo) bool {
	now, err := os.Lstat(installedPolicyPath)
	return err == nil && os.SameFile(checked, now) && now.Size() == checked.Size() && now.ModTime().Equal(checked.ModTime())
}

// ufImmutable is the user immutable flag (uchg, UF_IMMUTABLE).
const ufImmutable = 0x2

// policyFchflags sets the file flags of an open file; a variable so that tests can
// observe which file it acts on without a real flag change.
var policyFchflags = fchflags

// heldPolicy is the checked policy file, held open: its flags are changed through
// the descriptor, so a file another writer puts at the path later is never touched.
type heldPolicy struct {
	f         *os.File
	orig      uint32 // flags the file had when it was checked
	immutable bool   // the file had uchg
}

func (h *heldPolicy) close() {
	if h != nil {
		h.f.Close()
	}
}

// restore puts the flag back on the checked file, if it had one.
func (h *heldPolicy) restore() {
	if h != nil && h.immutable {
		_ = policyFchflags(h.f, h.orig|ufImmutable)
	}
}

// clearPolicyFlag clears the immutable flag of the checked file through a descriptor
// whose identity is compared with the checked file, so the flag of any other file at
// the path is never changed. The caller closes the result. After the clear the path
// is compared again: a change refuses, puts the checked file's flag back and says the
// file now there is unchanged. An entry that is not a regular file (a link, a pipe, a
// socket) is never opened, and a regular file over the size limit only when it has the
// flag to clear: the result is then nil, which close and restore accept.
func clearPolicyFlag(checked os.FileInfo, doing string) (*heldPolicy, error) {
	changed := fmt.Errorf("%s changed while %s; refusing, file unchanged", installedPolicyPath, doing)
	immutable := policyImmutable(checked)
	if !samePolicyFile(checked) {
		return nil, changed
	}
	if !checked.Mode().IsRegular() || (checked.Size() > maxPolicyFile && !immutable) {
		return nil, nil
	}
	f, err := os.OpenFile(installedPolicyPath, os.O_RDONLY|policyOpenFlags, 0)
	if err != nil {
		return nil, changed
	}
	got, err := f.Stat()
	if err != nil || !os.SameFile(checked, got) || got.Size() != checked.Size() || !got.ModTime().Equal(checked.ModTime()) {
		f.Close()
		return nil, changed
	}
	h := &heldPolicy{f: f, orig: fileFlags(got), immutable: immutable}
	if err := policyFchflags(f, h.orig&^ufImmutable); err != nil {
		f.Close()
		return nil, fmt.Errorf("clear immutable flag: %w", err)
	}
	if !samePolicyFile(checked) {
		h.restore()
		f.Close()
		return nil, changed
	}
	return h, nil
}

// InstallOwned writes plist, marked with owner, to the machine-wide policy path, only
// when no file is there or the file carries the same owner's marker. It refuses a file
// with no marker or another owner's (another tool may own the file whenever it is
// present). REQUIRES root.
func InstallOwned(cfg Config, plist []byte, owner string) (string, error) {
	return installPolicy(cfg, plist, owner, false, nil)
}

// ReplaceOwned is the writer for a tool that owns the machine-wide policy file
// whenever the file is present. It writes plist, marked with owner, whatever the
// installed file is: absent, unmarked (that tool's own legacy file), marked by hats or
// by any other owner, or marked unreadably. What is
// at the path is replaced and never followed or read through: a link, a pipe, a socket
// or a file over the size limit is replaced by the new file (a note says so); a folder
// at the path is an error and is left. A file that appears at an empty path while the
// install runs is replaced too (it always replaces), so this writer places the
// file with a plain rename. Before anything is written it prints to out (when out is
// not nil) the key-level difference between the installed file and the bytes about
// to be written. REQUIRES root.
func ReplaceOwned(cfg Config, plist []byte, owner string, out io.Writer) (string, error) {
	return installPolicy(cfg, plist, owner, true, out)
}

// installPolicy is the one implementation of writing the machine-wide policy file.
// replace=false is the owner-only rule of InstallOwned; replace=true is ReplaceOwned.
func installPolicy(cfg Config, plist []byte, owner string, replace bool, out io.Writer) (string, error) {
	if installGeteuid() != 0 {
		if replace {
			msg := "--install requires root"
			if cfg.Names.InstallCommand != "" {
				msg += ": run `" + cfg.Names.InstallCommand + "`"
			}
			return "", errors.New(msg)
		}
		msg := "policy install requires root"
		if cfg.Names.InstallCommand != "" {
			msg += ": run `" + cfg.Names.InstallCommand + "`"
		}
		return "", errors.New(msg)
	}
	marked, err := withOwnerMarker(plist, owner)
	if err != nil {
		return "", err
	}
	installed := false
	doingText := "hats was installing"
	if replace {
		doingText = "the policy was being installed"
	}
	dir := filepath.Dir(installedPolicyPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", dir, err)
	}
	// One lock for every writer: two runs of any of them cannot interleave.
	unlock, err := lockPolicyDir(dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	// checked is the identity of the file whose bytes were judged, so that the change
	// can tell whether another writer put something else there since.
	checked, was, note, err := checkPolicy(owner, false, replace)
	if err != nil {
		return "", err
	}
	if replace && out != nil {
		if note != "" {
			fmt.Fprintf(out, "installed policy: %s; the new file replaces it\n", note)
		} else {
			fmt.Fprint(out, PolicyDifference(was, checked != nil, marked))
		}
	}
	if checked != nil {
		held, err := clearPolicyFlag(checked, doingText)
		if err != nil {
			return "", err
		}
		// Any failure below leaves the old file in place: put its flag back if it had
		// one. It is set through the descriptor, so only on the file that was checked.
		defer func() {
			if !installed {
				held.restore()
			}
			held.close()
		}()
	}
	// A unique name, created exclusively: concurrent installers never share a file.
	f, err := os.CreateTemp(dir, ".com.google.Chrome.plist.tmp-*")
	if err != nil {
		return "", fmt.Errorf("write temp: %w", err)
	}
	tmp := f.Name()
	placed := false
	defer func() {
		if !placed {
			os.Remove(tmp) // unlink: removes a link that took the name, never its target
		}
	}()
	// f stays open until the end: its owner and mode, and the final flag, are set
	// through it, so they land on the file that was written and never on whatever
	// another writer put at the temporary name or at the path since.
	defer f.Close()
	if _, err := f.Write(marked); err != nil {
		return "", fmt.Errorf("write temp: %w", err)
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("write temp: %w", err)
	}
	if err := installChown(f, 0, 0); err != nil {
		return "", fmt.Errorf("chown temp: %w", err)
	}
	if err := f.Chmod(0o644); err != nil {
		return "", fmt.Errorf("chmod temp: %w", err)
	}
	// The name must still be the file that was written; if not, nothing is renamed.
	if err := sameTempFile(tmp, f); err != nil {
		return "", err
	}
	exclusive := checked == nil && !replace
	if checked == nil {
		// Absent at the check: refuse when anything appeared since.
		if _, err := os.Lstat(installedPolicyPath); err == nil {
			return "", fmt.Errorf("%s appeared while %s; refusing, file unchanged", installedPolicyPath, doingText)
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("put into place: %w", err)
		}
	} else if !samePolicyFile(checked) {
		return "", fmt.Errorf("%s changed while %s; refusing, file unchanged", installedPolicyPath, doingText)
	}
	policyBeforePlace()
	if exclusive {
		// hats' install of an empty path: placed exclusively, never over anything that
		// is there at that instant, and never through a link at either name. If that
		// call cannot be made, nothing is installed (no fallback to a rename).
		if err := linkExclusive(dir, filepath.Base(tmp), filepath.Base(installedPolicyPath)); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return "", fmt.Errorf("%s appeared while %s; refusing, file unchanged", installedPolicyPath, doingText)
			}
			return "", fmt.Errorf("put into place (exclusive): %w; nothing was installed", err)
		}
		placed = true
		installed = true
		policyAfterRename()
		// The path now holds the file that was written, or whatever took the temporary
		// name just before; only the first is acceptable.
		if err := sameInstalledFile(f); err != nil {
			return "", err
		}
		// Drop the temporary name, only if it is still the file that was written.
		if got, err := os.Lstat(tmp); err == nil && got.Mode().IsRegular() {
			if want, err := f.Stat(); err == nil && os.SameFile(want, got) {
				os.Remove(tmp)
			}
		}
	} else {
		if err := os.Rename(tmp, installedPolicyPath); err != nil {
			return "", fmt.Errorf("rename into place: %w", err)
		}
		placed = true
		installed = true
		policyAfterRename()
		// What is at the path must be the file that was written.
		if err := sameInstalledFile(f); err != nil {
			return "", err
		}
	}
	// An immutable file cannot be renamed, so the flag is set only now, through the
	// descriptor of the file that was renamed into place.
	wrote, err := f.Stat()
	if err == nil {
		err = policyFchflags(f, fileFlags(wrote)|ufImmutable)
	}
	if err != nil {
		return "", fmt.Errorf("installed %s but NOT protected: it has no immutable flag (fchflags uchg: %w)", installedPolicyPath, err)
	}
	var summary string
	if replace {
		summary = fmt.Sprintf("installed %s (root:wheel 0644, uchg/immutable, %d bytes)\n  Fully quit + reopen Chrome; verify at chrome://policy.",
			installedPolicyPath, len(marked))
	} else {
		summary = fmt.Sprintf("installed %s (root:wheel 0644, uchg/immutable, %d bytes, owner %s)\n  Fully quit + reopen Chrome; verify at chrome://policy.",
			installedPolicyPath, len(marked), owner)
	}
	if cfg.Names.RemoveCommand != "" {
		summary += " Remove: " + cfg.Names.RemoveCommand
	}
	return summary, nil
}

// sameTempFile reports an error unless the temporary name is still the regular file
// that f has open (same device and inode). It is compared by name once, immediately
// before the rename; the owner, mode and flag of the file were set through f.
func sameTempFile(tmp string, f *os.File) error {
	want, err := f.Stat()
	if err != nil {
		return fmt.Errorf("write temp: %w", err)
	}
	got, err := os.Lstat(tmp)
	if err != nil || !got.Mode().IsRegular() || !os.SameFile(want, got) {
		return fmt.Errorf("the temporary file %s was replaced by another file; refusing, nothing was put in place", tmp)
	}
	return nil
}

// linkExclusive makes name in dir a hard link to the file tmp in dir, failing with an
// error that satisfies errors.Is(err, fs.ErrExist) when anything exists at name. It is
// linkat(2) through a handle on dir: neither name is followed when it is a link (the
// library documents that a link at tmp is linked itself, not its target; an existing
// entry of any kind, even a dangling link, at name is EEXIST).
func linkExclusive(dir, tmp, name string) error {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Link(tmp, name)
}

// sameInstalledFile reports an error unless the entry now at the policy path is the
// file that f has open. It runs after the rename: the install is then not reported.
func sameInstalledFile(f *os.File) error {
	want, err := f.Stat()
	if err != nil {
		return fmt.Errorf("installed %s but could not confirm it: %w", installedPolicyPath, err)
	}
	got, err := os.Lstat(installedPolicyPath)
	if err != nil || !got.Mode().IsRegular() || !os.SameFile(want, got) {
		return fmt.Errorf("%s is not the file that was written: another entry took its place when it was put there (any previous policy file is no longer there), so this is not reported as installed and no flag was set on it; check the path and run the install again", installedPolicyPath)
	}
	return nil
}

// PolicyDifference describes what writing next over the installed file changes: the
// owner and the key-level difference. exists=false means no file is installed. When
// the installed bytes are identical to next it says so and prints no difference. The
// difference names keys that were added, removed or whose value changed (key names
// only, never a value), and says so when only the owner marker differs. Everything
// printed from the installed file has its control characters removed.
func PolicyDifference(installed []byte, exists bool, next []byte) string {
	if !exists {
		return "installed policy: none; the new file is written as it is\n"
	}
	if bytes.Equal(installed, next) {
		return "installed policy: already has exactly this content\n"
	}
	if !isTextPlist(installed) {
		return "installed policy: not compared (not a text property list); the new file replaces it\n"
	}
	have := "no owner marker"
	if o, ok, malformed := PolicyOwner(installed); ok {
		have = "owner " + printable(o)
	} else if malformed {
		have = "an unreadable owner marker"
	}
	want := "no owner marker"
	if o, ok, _ := PolicyOwner(next); ok {
		want = "owner " + printable(o)
	}
	return fmt.Sprintf("policy difference (installed file -> new file; installed has %s, new has %s):\n%s\n", have, want, strings.TrimRight(valueDiff(installed, next), "\n"))
}

// isTextPlist is false for a binary property list or any bytes with a NUL (also a
// UTF-16 file): the key scan is textual and says nothing true about those.
func isTextPlist(b []byte) bool {
	return !bytes.HasPrefix(b, []byte("bplist")) && !bytes.Contains(b, []byte{0})
}

// plistNoiseRE finds comments and CDATA sections, which are not key elements.
var plistNoiseRE = regexp.MustCompile(`(?s)<!--.*?-->|<!\[CDATA\[.*?\]\]>`)

// withoutNoise drops comments and defuses CDATA (its text stays, with no tags in it),
// so key names come only from key elements.
func withoutNoise(s string) string {
	return plistNoiseRE.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "<!--") {
			return ""
		}
		in := strings.TrimSuffix(strings.TrimPrefix(m, "<![CDATA["), "]]>")
		return strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(in)
	})
}

// printable drops control characters and bounds the length of text taken from the
// installed file before it reaches a terminal.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	if len(s) > 128 {
		s = s[:128] + "..."
	}
	return s
}

// withoutMarker returns plist without its owner marker line(s).
func withoutMarker(plist []byte) []byte {
	return policyMarkerLineRE.ReplaceAll(plist, nil)
}

// policyMarkerLineRE is a marker line with its line end, so that taking the line out
// leaves the bytes the same as a file that never had it.
var policyMarkerLineRE = regexp.MustCompile(`(?m)^[ \t]*<!-- policy-owner: [A-Za-z0-9._:-]{1,128} -->[ \t]*\r?\n?`)

// nestTagRE finds the tags that open or close a dict or an array.
var nestTagRE = regexp.MustCompile(`</?(dict|array)>`)

// valueText cuts the text that follows a key at the end of the dict that holds the
// key: the closing tags of the dicts and arrays around it are not part of the value.
func valueText(region string) string {
	depth := 0
	for _, m := range nestTagRE.FindAllStringIndex(region, -1) {
		if region[m[0]+1] == '/' {
			depth--
			if depth < 0 {
				return region[:m[0]]
			}
		} else {
			depth++
		}
	}
	return region
}

// plistKeyValues maps each key of plist to the text of its value elements (the text
// between the key and the next key), one entry per occurrence, with white space
// squeezed. Used only to tell whether a value changed; the text is never printed.
func plistKeyValues(plist []byte) (order []string, vals map[string][]string) {
	vals = map[string][]string{}
	s := withoutNoise(string(plist))
	for {
		start := strings.Index(s, "<key>")
		if start < 0 {
			break
		}
		rest := s[start+len("<key>"):]
		end := strings.Index(rest, "</key>")
		if end < 0 {
			break
		}
		key := rest[:end]
		rest = rest[end+len("</key>"):]
		next := strings.Index(rest, "<key>")
		val := rest
		if next >= 0 {
			val = rest[:next]
		}
		if _, seen := vals[key]; !seen {
			order = append(order, key)
		}
		vals[key] = append(vals[key], strings.Join(strings.Fields(valueText(val)), " "))
		s = rest
	}
	return order, vals
}

// valueDiff lists the keys added ("+"), removed ("-") and whose value changed ("~").
func valueDiff(before, after []byte) string {
	if bytes.Equal(withoutMarker(before), withoutMarker(after)) {
		return "(only the owner marker differs; the policy is the same)"
	}
	bo, bv := plistKeyValues(before)
	ao, av := plistKeyValues(after)
	var sb strings.Builder
	for _, k := range ao {
		if _, ok := bv[k]; !ok {
			fmt.Fprintf(&sb, "  + %s\n", printable(k))
		}
	}
	for _, k := range bo {
		if _, ok := av[k]; !ok {
			fmt.Fprintf(&sb, "  - %s\n", printable(k))
		}
	}
	for _, k := range ao {
		if b, ok := bv[k]; ok && strings.Join(b, "\x00") != strings.Join(av[k], "\x00") {
			fmt.Fprintf(&sb, "  ~ %s (value changed)\n", printable(k))
		}
	}
	if sb.Len() == 0 {
		return "(content changed, same keys and values)"
	}
	return sb.String()
}

// Remove deletes the machine-wide policy file only when its marker names owner. It
// refuses an unmarked file, another owner's file and a file whose marker it cannot
// read, leaving them unchanged. An absent file is not an error. REQUIRES root.
func Remove(owner string) (string, error) {
	if installGeteuid() != 0 {
		return "", errors.New("policy remove requires root")
	}
	if !policyOwnerNameRE.MatchString(owner) {
		return "", fmt.Errorf("policy owner %q is not valid (1 to 128 of letters, digits and . _ : -)", owner)
	}
	return removePolicy(owner, false, func() string {
		return "removed " + installedPolicyPath + " (owner " + owner + ")"
	})
}

// RemoveInstalled is the remover for a tool that owns the machine-wide policy file
// whenever it is present: it removes the file whoever marked it, and so is the counterpart of ReplaceOwned. A link, a pipe, a
// socket or a file over the size limit at the path is removed without being read or
// followed (a note says so); a folder at the path is an error and is left. An absent
// file is not an error. REQUIRES root.
func RemoveInstalled(cfg Config) (string, error) {
	if installGeteuid() != 0 {
		msg := "--remove requires root"
		if cfg.Names.RemoveCommand != "" {
			msg += ": run `" + cfg.Names.RemoveCommand + "`"
		}
		return "", errors.New(msg)
	}
	return removePolicy("", true, func() string {
		return "removed " + installedPolicyPath + " (flag cleared + deleted). Fully quit + reopen Chrome to clear the policy."
	})
}

// removePolicy is the one implementation of removing the machine-wide policy file.
func removePolicy(owner string, replace bool, done func() string) (string, error) {
	unlock, err := lockPolicyDir(filepath.Dir(installedPolicyPath))
	if err != nil {
		return "", err
	}
	defer unlock()
	checked, _, _, err := checkPolicy(owner, true, replace)
	if err != nil {
		if errors.Is(err, errNoPolicy) {
			if replace {
				return installedPolicyPath + " not present — nothing to remove", nil
			}
			return "no policy file at " + installedPolicyPath + "; nothing to remove", nil
		}
		return "", err
	}
	doing := "hats was removing it"
	if replace {
		doing = "the policy was being removed"
	}
	held, err := clearPolicyFlag(checked, doing)
	if err != nil {
		return "", err
	}
	defer held.close()
	if err := policyUnlink(installedPolicyPath); err != nil {
		held.restore() // the checked file is still there
		return "", fmt.Errorf("remove %s: %w", installedPolicyPath, err)
	}
	return done(), nil
}
