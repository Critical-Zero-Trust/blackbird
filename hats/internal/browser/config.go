package browser

import (
	"fmt"
	"strconv"
	"strings"
)

// Configuration types for the package. The package reads only these; a caller builds them from
// whatever configuration source it has (for example an adapter in the calling command).

// Hat is one managed browser profile.
type Hat struct {
	// Name identifies the hat.
	Name string
	// Durability is "throwaway" (profile purged at session start and by the reaper)
	// or "durable". Any other value is neither purged nor treated as durable.
	Durability string
	// ProfileDir is the profile directory (a leading "~/" is expanded at runtime).
	ProfileDir string
	// DisplayName is the profile-name chip label; empty means Name.
	DisplayName string
	// ThemeColor is "R,G,B" or "#RRGGBB"; empty means the palette entry by position.
	ThemeColor string
	// LaunchFlags are appended after Config.LaunchFlags (same de-duplication).
	LaunchFlags []string
	// HomepageHidden keeps the hat out of user-facing listings.
	HomepageHidden bool
	// ForceEphemeralProfiles and ClearOnExitList are the hat's data-hygiene settings;
	// none reach the bundle-wide policy (the builder never emits the keys).
	ForceEphemeralProfiles bool
	ClearOnExitList        []string
	// ManagedRoot, when non-empty, names the profiles root this hat lives under and
	// puts the hat on the marker-based guard under that root, whatever
	// Config.ManagedRoot says. Empty follows Config.ManagedRoot (legacy guard when
	// that is empty too). It needs Config.InstallationID like Config.ManagedRoot does.
	ManagedRoot string
	// InNewLayout is set by the caller when a profiles root is configured and this
	// hat's profile_dir is exactly <root>/hat-<name>, whether or not the rule selected
	// the hat. It only picks the wording of a refusal at launch; it grants nothing.
	InNewLayout bool
}

// DisplayLabel returns the human label for the hat (DisplayName or Name).
func (h Hat) DisplayLabel() string {
	if h.DisplayName != "" {
		return h.DisplayName
	}
	return h.Name
}

// ClientCert configures AutoSelectCertificateForUrls. An empty IssuerCN emits
// nothing; URLPatterns are used exactly as given (the caller derives defaults).
type ClientCert struct {
	IssuerCN    string
	URLPatterns []string
}

// Policy is the bundle-wide Chrome managed-preferences policy (the
// policy-relevant parts of the caller's configuration).
// Derived values (native URL schemes, certificate URL patterns, loopback
// homepage defaults) are resolved by the caller, not here.
type Policy struct {
	DNSOverHTTPSMode        string // "" means "off"
	DOHTemplate             string
	BuiltInDNSClientEnabled bool
	ClientCert              ClientCert
	WebRTCIPHandling        string // "" means disable_non_proxied_udp
	ExtensionBlockAll       bool
	ExtensionAllowlist      []string
	FilesystemReadGuard     int // 0 means 2 (block)
	FilesystemWriteGuard    int // 0 means 2 (block)
	PasswordManagerEnabled  bool
	SyncDisabled            bool
	BrowserSignin           int
	ImportEnterpriseRoots   bool
	HomepageLocation        string // emitted as given; "" leaves the key out
	NewTabPageLocation      string // emitted as given; "" leaves the key out
	DownloadDirectory       string // "" means ~/Downloads

	// AutoLaunchSchemes (sorted) and AutoLaunchOrigin feed AutoLaunchProtocolsFromOrigins.
	AutoLaunchSchemes []string
	AutoLaunchOrigin  string

	// ProxyEnabled emits the ProxySettings dict pointing at ProxyPACURL.
	ProxyEnabled      bool
	ProxyPACURL       string
	ProxyPACMandatory bool
}

// Names are the labels, folder names, event names and wording a deployment gives
// the package. The zero value is neutral: events are prefixed "hats.", no legacy
// profile folder is accepted (the legacy purge rule refuses every path; use
// ManagedRoot), and user-visible text names no product or command.
type Names struct {
	// EventPrefix is put in front of every event name the package emits
	// (e.g. "<prefix>launch", "<prefix>reap.purged"). Empty means "hats.".
	EventPrefix string
	// LegacyFolder is the folder name the legacy purge rule requires on the path of
	// a profile (used only while ManagedRoot is empty). Empty disables that rule:
	// no path passes it.
	LegacyFolder string
	// InspectTempPattern is the os.CreateTemp pattern for the read-only copy of a
	// profile database made by InspectProfile. Empty means "hats-inspect-*.db".
	InspectTempPattern string
	// LaunchEventFields are added to the "launch" event (key to value). Nil adds none.
	LaunchEventFields map[string]any

	// EmitCommand, InstallCommand and RemoveCommand are the commands user-visible text
	// tells the user to run, without backticks (InstallCommand includes any privilege
	// prefix). Empty drops the instruction.
	EmitCommand    string
	InstallCommand string
	RemoveCommand  string
	// PlanUnmanagedNote ends the Plan warning for an absent installed plist and
	// StatusUnmanagedHint ends the Status row for it; each is appended as given
	// (include the leading space or dash). Empty appends nothing.
	PlanUnmanagedNote   string
	StatusUnmanagedHint string

	// PlistBanner, PlistCertComment and PlistDNSComment are the lines of the XML
	// comments written before the plist's first key, the certificate auto-select key
	// and the DNS key. Empty selects a neutral comment. No line may contain "--".
	PlistBanner      []string
	PlistCertComment []string
	PlistDNSComment  []string
	// StartPageParam is the query parameter that names the hat on the start page URL.
	// Empty adds no parameter.
	StartPageParam string
	// PlistSchemeComment and PlistHomepageComment are the lines of the XML comments
	// written before the auto-launch key and before the homepage keys. Empty writes no
	// comment. No line may contain "--".
	PlistSchemeComment   []string
	PlistHomepageComment []string
}

// Config is everything the package reads about the deployment.
type Config struct {
	// Names are the deployment's labels and wording (see Names).
	Names Names
	// Configured is false when the configuration source had no browser block; the
	// entry points then fail (or report dormant) exactly as they did for a nil block.
	Configured  bool
	BinaryPath  string
	DefaultHat  string
	LaunchFlags []string
	Hats        []Hat
	Policy      Policy
	// ManagedRoot, when non-empty, is the only directory in which profiles live and
	// may be purged: each profile is <ManagedRoot>/hat-<hat>. Launch creates the root
	// (marker file) if it is absent or empty and refuses a non-empty root it did not
	// create; a profile is deleted only if it carries the ownership marker written
	// when it was created. Identity checks reject the home directory, its parents
	// and system directories. Empty keeps the older rule (a path component named
	// by Names.LegacyFolder; no marker). A caller that sets it can only be stricter.
	ManagedRoot string
	// InstallationID names this installation in every ownership marker it writes and
	// is the only id whose markers it acts on. Required (see
	// ValidInstallationID) whenever ManagedRoot is set; without it every managed-root
	// operation is refused. Ignored while ManagedRoot is empty.
	InstallationID string
	// AdoptLegacyMarkers, set only by an explicit adoption step, makes Launch accept
	// version 1 markers (installation unknown) under ManagedRoot and rewrite them as
	// this installation's. Reap and flush never adopt.
	AdoptLegacyMarkers bool
	// StartPage is the managed-browser start page opened first in every launch,
	// tagged ?<Names.StartPageParam>=<hat> when that name is set. Empty means no
	// start-page tab.
	StartPage string
	// QuietBrowserOutput, when true, attaches the spawned browser's standard input,
	// output and error to the null device instead of the caller's. False keeps the
	// historical behaviour (output stays attached).
	QuietBrowserOutput bool
	// StrictBinaryPath, when true and BinaryPath is non-empty, makes FindBinary
	// return an error if BinaryPath is not an executable regular file (symbolic
	// links followed), and never fall back to the standard locations. False keeps
	// the historical fallback.
	StrictBinaryPath bool
}

// event returns the full name of an event: the prefix plus suffix.
func (c Config) event(suffix string) string {
	p := c.Names.EventPrefix
	if p == "" {
		p = "hats."
	}
	return p + suffix
}

// owner is the installation the package acts for; adopt says whether version 1
// markers are accepted (Launch only).
func (c Config) owner(adopt bool) Owner {
	return Owner{ID: c.InstallationID, AdoptLegacy: adopt && c.AdoptLegacyMarkers}
}

// guardRoot returns the profiles root whose marker-based guard applies to h, or ""
// when h is on the legacy guard.
func (c Config) guardRoot(h Hat) string {
	if h.ManagedRoot != "" {
		return h.ManagedRoot
	}
	return c.ManagedRoot
}

// Hat returns the named hat.
func (c Config) Hat(name string) (Hat, bool) {
	for _, h := range c.Hats {
		if h.Name == name {
			return h, true
		}
	}
	return Hat{}, false
}

// browserPalette is the built-in 6-colour frame palette (R,G,B), assigned to hats
// by declared order when a hat sets no explicit theme colour.
var browserPalette = [6][3]int{
	{200, 40, 40},  // 1 red    — ephemeral / "don't trust this to persist"
	{40, 90, 200},  // 2 blue   — durable / shared work identity
	{30, 150, 70},  // 3 green  — personal / third-party logins
	{210, 140, 20}, // 4 amber
	{130, 60, 190}, // 5 purple
	{20, 150, 160}, // 6 teal
}

// parseThemeColor parses "R,G,B" or "#RRGGBB"/"RRGGBB" into 0-255 components.
// Returns ok=false on any malformed value (caller falls back to the palette).
func parseThemeColor(s string) (r, g, b int, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, 0, false
	}
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		if len(parts) != 3 {
			return 0, 0, 0, false
		}
		v := make([]int, 3)
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 || n > 255 {
				return 0, 0, 0, false
			}
			v[i] = n
		}
		return v[0], v[1], v[2], true
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) != 6 {
		return 0, 0, 0, false
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return int(n >> 16 & 0xff), int(n >> 8 & 0xff), int(n & 0xff), true
}

// ResolveThemeColor returns the "R,G,B" frame colour for the named hat: its explicit
// theme colour if valid, else the palette entry for its declared position (cycling
// past six). ok=false only when the hat is unknown.
func (c Config) ResolveThemeColor(hatName string) (rgb string, ok bool) {
	idx := -1
	for i, g := range c.Hats {
		if g.Name == hatName {
			idx = i
			if r, gr, b, parsed := parseThemeColor(g.ThemeColor); parsed {
				return fmt.Sprintf("%d,%d,%d", r, gr, b), true
			}
			break
		}
	}
	if idx < 0 {
		return "", false
	}
	p := browserPalette[idx%len(browserPalette)]
	return fmt.Sprintf("%d,%d,%d", p[0], p[1], p[2]), true
}
