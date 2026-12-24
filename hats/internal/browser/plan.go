package browser

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// PlanResult holds the output of Plan(): declared vs actual key-level diff.
type PlanResult struct {
	// Lines are human-readable diff lines, one per key or status message.
	// Plain text, a human-readable diff table.
	Lines []string

	// Warnings are non-blocking advisories (such as a missing plist).
	Warnings []string

	// Errors are blocking issues (fatal config mismatches).
	Errors []string
}

// Plan computes a key-level diff of declared policy vs actual disk state.
//
// Reads the installed plist at /Library/Managed Preferences/com.google.Chrome.plist
// via `defaults read` (unprivileged). Tolerates the plist being absent — that is
// the normal state before the profile has been delivered.
//
// Also compares: staged plist vs declared policy, PAC file present/absent.
// The output is plain text, a human-readable diff table.
func Plan(cfg Config, catalogDir string) (PlanResult, error) {
	var result PlanResult

	if !cfg.Configured {
		result.Lines = append(result.Lines, "browser: block absent — browser subcommand family is dormant")
		return result, nil
	}

	// ── Installed plist check ─────────────────────────────────────────────────
	// Missing-plist detection: if the installed plist is absent, warn.
	if _, err := os.Stat(installedPolicyPath); os.IsNotExist(err) {
		result.Warnings = append(result.Warnings, "WARN: managed plist not installed — Chrome policy is unmanaged"+cfg.Names.PlanUnmanagedNote)
	} else if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("WARN: managed plist stat error: %v", err))
	} else {
		if owner, ok, _ := InstalledPolicyOwner(); ok {
			result.Lines = append(result.Lines, "  Policy owner: "+owner)
		}
		// Plist exists — do a key-level spot check on critical keys.
		checkDOH(&result)
		checkCertSelect(&result, cfg)
		checkExtBlock(&result)
	}

	// ── Profile dir check ─────────────────────────────────────────────────────
	for _, g := range cfg.Hats {
		profileDir := expandHome(g.ProfileDir)
		if profileDir == "" {
			continue
		}
		if g.ManagedRoot != "" {
			if _, err := checkManagedRoot(g.ManagedRoot, managedHomes(), cfg.owner(false)); err != nil {
				result.Lines = append(result.Lines, fmt.Sprintf("  WARN: guard[%q]: profiles root refused, launch, reap and flush will not act on it: %v", g.Name, err))
			} else {
				result.Lines = append(result.Lines, fmt.Sprintf("  guard[%q]: marker-based, under profiles root %s", g.Name, g.ManagedRoot))
			}
		}
		info, err := os.Stat(profileDir)
		if os.IsNotExist(err) {
			result.Lines = append(result.Lines, fmt.Sprintf("  WARN: profile_dir absent for group %q — `browser launch` will create it at 0700: %s", g.Name, profileDir))
		} else if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("  WARN: profile_dir[%q] stat error: %v", g.Name, err))
		} else if info.Mode().Perm() != 0o700 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("  WARN: profile_dir[%q] permissions are %04o (want 0700) — %s", g.Name, info.Mode().Perm(), cfg.permFixHint()))
		} else {
			result.Lines = append(result.Lines, fmt.Sprintf("  profile_dir[%q]: present (0700)", g.Name))
		}
	}

	// ── Staged plist ──────────────────────────────────────────────────────────
	if catalogDir != "" {
		stagedPlist := catalogDir + "/" + ManagedPrefsPlistName
		if _, err := os.Stat(stagedPlist); os.IsNotExist(err) {
			result.Lines = append(result.Lines, "  staged plist: absent"+cfg.emitHint())
		} else if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("  WARN: staged plist stat: %v", err))
		} else {
			result.Lines = append(result.Lines, "  staged plist: present")
		}

		// ── PAC file ─────────────────────────────────────────────────────────
		stagedPAC := catalogDir + "/" + PACFileName
		if _, err := os.Stat(stagedPAC); os.IsNotExist(err) {
			result.Lines = append(result.Lines, "  PAC file: absent"+cfg.emitHint())
		} else {
			result.Lines = append(result.Lines, "  PAC file: present")
		}
	}

	return result, nil
}

// checkDOH reads the DnsOverHttpsMode key from the installed plist and checks
// that it is "off" or "secure" (never "automatic").
func checkDOH(result *PlanResult) {
	val, err := defaultsRead("DnsOverHttpsMode")
	if err != nil || val == "" {
		result.Warnings = append(result.Warnings, "  DnsOverHttpsMode: KEY MISSING in installed plist: the resolver setting is not pinned")
		return
	}
	if val == "automatic" {
		result.Warnings = append(result.Warnings, fmt.Sprintf("  DnsOverHttpsMode: WARN: value is %q: Chrome would bypass the system resolver", val))
	} else {
		result.Lines = append(result.Lines, fmt.Sprintf("  DnsOverHttpsMode: %q (OK)", val))
	}
}

// checkCertSelect reads AutoSelectCertificateForUrls from the installed plist.
func checkCertSelect(result *PlanResult, cfg Config) {
	val, err := defaultsRead("AutoSelectCertificateForUrls")
	if err != nil || val == "" {
		result.Warnings = append(result.Warnings, "  AutoSelectCertificateForUrls: KEY MISSING in installed plist")
		return
	}
	result.Lines = append(result.Lines, "  AutoSelectCertificateForUrls: present")

	// Check that the issuer CN matches the configuration.
	{
		expectedCN := cfg.Policy.ClientCert.IssuerCN
		if expectedCN != "" && !strings.Contains(val, expectedCN) {
			result.Warnings = append(result.Warnings, fmt.Sprintf("  AutoSelectCertificateForUrls: WARN: installed CN does not match catalog issuer_cn %q", expectedCN))
		}
	}
}

// checkExtBlock reads ExtensionInstallBlocklist from the installed plist.
func checkExtBlock(result *PlanResult) {
	val, err := defaultsRead("ExtensionInstallBlocklist")
	if err != nil || val == "" {
		result.Warnings = append(result.Warnings, "  ExtensionInstallBlocklist: KEY MISSING in installed plist")
		return
	}
	result.Lines = append(result.Lines, "  ExtensionInstallBlocklist: present")
}

// defaultsRead runs `defaults read /Library/Managed\ Preferences/com.google.Chrome <key>`
// and returns the trimmed output. Returns ("", err) when the key is absent or
// the plist is not installed (normal state — tolerated, not a hard failure).
var defaultsRead = func(key string) (string, error) {
	//nolint:gosec // key is a hard-coded constant, not user input.
	cmd := exec.Command("defaults", "read",
		"/Library/Managed Preferences/com.google.Chrome", key)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// StatusItem represents one row in the `browser status` output table.
type StatusItem struct {
	Item   string
	Status string // "OK" | "WARN" | "MISSING" | "ERROR"
	Value  string
}

// Status collects the current-state report for the browser status command.
// All checks are read-only; no privileges required (except `security find-identity`
// which is unprivileged but requires the login session).
//
// Emits log events for an unpinned resolver setting (doh_missing) and a mismatched issuer (cert_mispin).
// log is nil-safe (see safeLogger).
func Status(cfg Config, d Deps) []StatusItem {
	log := safeLogger(d.Log)
	var items []StatusItem

	if !cfg.Configured {
		return []StatusItem{{Item: "browser: block", Status: "MISSING", Value: "not configured — browser subcommand family dormant"}}
	}

	// Chrome binary.
	chromePath, err := FindBinary(cfg)
	if err != nil {
		items = append(items, StatusItem{Item: "Chrome binary", Status: "MISSING", Value: err.Error()})
	} else {
		if _, err := os.Stat(chromePath); err != nil {
			items = append(items, StatusItem{Item: "Chrome binary", Status: "MISSING", Value: chromePath})
		} else {
			items = append(items, StatusItem{Item: "Chrome binary", Status: "OK", Value: chromePath})
		}
	}

	// Installed plist.
	if info, err := os.Stat(installedPolicyPath); err == nil {
		items = append(items, StatusItem{Item: "Installed plist", Status: "OK", Value: fmt.Sprintf("present (%d bytes)", info.Size())})
		if owner, ok, _ := InstalledPolicyOwner(); ok {
			items = append(items, StatusItem{Item: "Policy owner", Status: "OK", Value: owner})
		}
	} else {
		items = append(items, StatusItem{Item: "Installed plist", Status: "MISSING", Value: "Chrome policy is unmanaged" + cfg.Names.StatusUnmanagedHint})
	}

	// DnsOverHttpsMode in installed plist.
	dohVal, err := defaultsRead("DnsOverHttpsMode")
	if err != nil || dohVal == "" {
		items = append(items, StatusItem{Item: "DnsOverHttpsMode", Status: "WARN", Value: "KEY MISSING: the resolver setting is not pinned"})
		log.Warn(cfg.event("status.doh_missing"), map[string]any{
			"key":   "DnsOverHttpsMode",
			"state": "absent",
		})
	} else {
		items = append(items, StatusItem{Item: "DnsOverHttpsMode", Status: "OK", Value: dohVal})
	}

	// AutoSelectCertificateForUrls in installed plist.
	certVal, err := defaultsRead("AutoSelectCertificateForUrls")
	if err != nil || certVal == "" {
		items = append(items, StatusItem{Item: "AutoSelectCertificateForUrls", Status: "MISSING", Value: "KEY MISSING"})
	} else {
		// Check that the issuer CN matches.
		expectedCN := cfg.Policy.ClientCert.IssuerCN
		if expectedCN != "" && !strings.Contains(certVal, expectedCN) {
			items = append(items, StatusItem{Item: "AutoSelectCertificateForUrls", Status: "WARN", Value: fmt.Sprintf("issuer CN mismatch: want %q", expectedCN)})
			log.Warn(cfg.event("status.cert_mispin"), map[string]any{
				"current_issuer_cn":  "REDACTED", // do not log raw cert content
				"expected_issuer_cn": expectedCN,
			})
		} else {
			items = append(items, StatusItem{Item: "AutoSelectCertificateForUrls", Status: "OK", Value: "present"})
		}
	}

	// ExtensionInstallBlocklist.
	extVal, err := defaultsRead("ExtensionInstallBlocklist")
	if err != nil || extVal == "" {
		items = append(items, StatusItem{Item: "ExtensionInstallBlocklist", Status: "MISSING", Value: "KEY MISSING"})
	} else {
		items = append(items, StatusItem{Item: "ExtensionInstallBlocklist", Status: "OK", Value: "present"})
	}

	// Hats that name their own profiles root say which guard applies to them.
	for _, g := range cfg.Hats {
		if g.ManagedRoot != "" {
			if _, err := checkManagedRoot(g.ManagedRoot, managedHomes(), cfg.owner(false)); err != nil {
				items = append(items, StatusItem{Item: "Profile guard: " + g.Name, Status: "FAIL", Value: "profiles root refused: " + err.Error()})
			} else {
				items = append(items, StatusItem{Item: "Profile guard: " + g.Name, Status: "OK", Value: "marker-based, under profiles root " + g.ManagedRoot})
			}
		}
	}

	// Caller-supplied rows (a deployment's own checks), in order.
	for _, probe := range d.StatusProbes {
		items = append(items, probe()...)
	}

	return items
}

// PrintPlanResult writes a PlanResult to a strings.Builder for display.
func PrintPlanResult(result PlanResult) string {
	var sb strings.Builder
	for _, w := range result.Warnings {
		fmt.Fprintln(&sb, w)
	}
	for _, e := range result.Errors {
		fmt.Fprintln(&sb, "ERROR:", e)
	}
	for _, l := range result.Lines {
		fmt.Fprintln(&sb, l)
	}
	return sb.String()
}

// PrintStatus formats StatusItems as a table for the browser status command.
func PrintStatus(items []StatusItem) string {
	var sb strings.Builder
	fmt.Fprintln(&sb, "Browser status:")
	for _, it := range items {
		fmt.Fprintf(&sb, "  %-35s %-8s %s\n", it.Item, it.Status, it.Value)
	}
	return sb.String()
}

// emitHint is the " — run `<emit command>` to generate it" tail of a Plan line, or
// "" when no emit command is configured.
func (c Config) emitHint() string {
	if c.Names.EmitCommand == "" {
		return ""
	}
	return " — run `" + c.Names.EmitCommand + "` to generate it"
}

// permFixHint is the tail of the profile-permissions warning.
func (c Config) permFixHint() string {
	if c.Names.EmitCommand == "" {
		return "run `browser launch` to correct"
	}
	return "run `" + c.Names.EmitCommand + "` + `browser launch` to correct"
}
