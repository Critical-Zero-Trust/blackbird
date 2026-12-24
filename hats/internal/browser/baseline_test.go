package browser

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Baseline of the user-visible text of Install, Plan and Status,
// with example names. testdata/baseline-*.txt are
// the files; set UPDATE_BASELINE=1 only when the text is meant to change.

func baselineCompare(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_BASELINE") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Errorf("%s differs from the baseline\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// baselineNames returns the example names of testdata/names-neutral.json.
func baselineNames(t *testing.T) Names {
	t.Helper()
	return fullTestNames()
}

// scrub replaces the per-run temporary directory so the text is stable.
func scrub(s, dir string) string { return strings.ReplaceAll(s, dir, "<DIR>") }

func TestBaseline_InstallNonRoot(t *testing.T) {
	old := installGeteuid
	installGeteuid = func() int { return 501 }
	defer func() { installGeteuid = old }()
	_, err := ReplaceOwned(Config{Names: baselineNames(t)}, []byte("x"), "c", nil)
	if err == nil {
		t.Fatal("want an error for a non-root caller")
	}
	baselineCompare(t, "baseline-install-nonroot.txt", err.Error()+"\n")
}

func TestBaseline_InstallSuccessSummary(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldEuid, oldChown, oldPath, oldRun := installGeteuid, installChown, installedPolicyPath, installRun
	defer func() {
		installGeteuid, installChown, installedPolicyPath, installRun = oldEuid, oldChown, oldPath, oldRun
	}()
	oldFch := policyFchflags
	defer func() { policyFchflags = oldFch }()
	policyFchflags = func(*os.File, uint32) error { return nil } // no real flag on a test file
	installGeteuid = func() int { return 0 }
	installChown = func(*os.File, int, int) error { return nil }
	installedPolicyPath = filepath.Join(dir, "Managed Preferences", "com.google.Chrome.plist")
	var ran []string
	installRun = func(name string, args ...string) error {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return nil
	}
	plist := []byte("<plist>\n<dict>\n</dict>\n</plist>\n")
	summary, err := ReplaceOwned(Config{Names: baselineNames(t)}, plist, "c", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 0 {
		t.Fatalf("by-path flag command calls = %v (the flag is set through the descriptor)", ran)
	}
	// The text is the baseline's; only the byte count differs, because the
	// installed bytes now carry the owner marker.
	marked, err := MarkedPolicy(plist, "c")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Replace(scrub(summary, dir), strconv.Itoa(len(marked))+" bytes", "10 bytes", 1)
	baselineCompare(t, "baseline-install-summary.txt", got+"\n")
}

// planStatusText renders Plan and Status for one state of the installed policy file.
func planStatusText(t *testing.T, present bool, defaults map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldPath, oldDefaults := installedPolicyPath, defaultsRead
	defer func() { installedPolicyPath, defaultsRead = oldPath, oldDefaults }()
	installedPolicyPath = filepath.Join(dir, "absent.plist")
	if present {
		installedPolicyPath = filepath.Join(dir, "present.plist")
		if err := os.WriteFile(installedPolicyPath, []byte("01234567"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defaultsRead = func(key string) (string, error) {
		if v, ok := defaults[key]; ok {
			return v, nil
		}
		return "", os.ErrNotExist
	}
	bin := filepath.Join(dir, "chrome")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Names:      baselineNames(t),
		Configured: true,
		BinaryPath: bin,
		Hats:       []Hat{{Name: "work", Durability: "durable", ProfileDir: filepath.Join(dir, "profiles", "work")}},
		Policy:     Policy{ClientCert: ClientCert{IssuerCN: "Example CA"}},
	}
	plan, err := Plan(cfg, dir)
	if err != nil {
		t.Fatal(err)
	}
	return scrub("PLAN\n"+PrintPlanResult(plan)+"STATUS\n"+PrintStatus(Status(cfg, Deps{})), dir)
}

func TestBaseline_PlanStatus(t *testing.T) {
	baselineCompare(t, "baseline-planstatus-absent.txt", planStatusText(t, false, nil))
	baselineCompare(t, "baseline-planstatus-present.txt", planStatusText(t, true, map[string]string{
		"DnsOverHttpsMode":             "off",
		"AutoSelectCertificateForUrls": "issuer Example CA",
		"ExtensionInstallBlocklist":    "(*)",
	}))
	baselineCompare(t, "baseline-planstatus-present-mismatch.txt", planStatusText(t, true, map[string]string{
		"DnsOverHttpsMode":             "automatic",
		"AutoSelectCertificateForUrls": "issuer Other CA",
	}))
}

// Negative control: the comparison fails when the wording changes.
func TestBaseline_NegativeControl(t *testing.T) {
	got := planStatusText(t, false, nil)
	want, err := os.ReadFile(filepath.Join("testdata", "baseline-planstatus-absent.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatal("setup: text differs from the baseline already")
	}
	if strings.Replace(got, fullTestNames().EmitCommand, "other emit", 1) == string(want) {
		t.Fatal("a changed command name was not detected")
	}
}
