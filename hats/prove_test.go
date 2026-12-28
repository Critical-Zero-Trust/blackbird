package hats

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// proveEnv is an applied installation on a "macOS" platform seam, so the policy check
// runs wherever the test does. Nothing reads the real machine-wide policy path.
func proveEnv(t *testing.T) *env {
	t.Helper()
	e := applyEnv(t)
	e.a.goos = "darwin"
	e.applied()
	return e
}

// fullListing records, for every path under dir, its type, mode, size and modification
// time (and a content hash for regular files that can be read), so that two listings are equal only if
// nothing was created, removed, rewritten, re-moded or touched.
func fullListing(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		line := fmt.Sprintf("%s %s size=%d mtime=%d", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() {
			if b, err := os.ReadFile(p); err == nil { // a file made unreadable on purpose is listed without a hash
				h := sha256.Sum256(b)
				line += " sha256=" + hex.EncodeToString(h[:])
			}
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// proveResults runs prove, requires the temporary tree to be exactly as before, and
// returns the exit code, the output and a map name -> status from its lines.
func proveResults(t *testing.T, e *env) (int, string, map[string]string) {
	t.Helper()
	before := fullListing(t, e.base())
	rc, out, er := e.run("prove", "--config", e.cfgPath)
	if after := fullListing(t, e.base()); after != before {
		t.Errorf("prove changed the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if rc == 2 {
		t.Fatalf("usage error: %q", er)
	}
	got := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		for _, st := range []string{"not checked", "pass", "FAIL"} {
			if strings.HasPrefix(l, st+" ") {
				f := strings.Fields(strings.TrimSpace(strings.TrimPrefix(l, st)))
				got[f[0]] = st
			}
		}
	}
	return rc, out, got
}

func failing(got map[string]string) []string {
	var f []string
	for n, s := range got {
		if s == "FAIL" {
			f = append(f, n)
		}
	}
	sort.Strings(f)
	return f
}

func TestProveHealthyInstallAllPassExitZero(t *testing.T) {
	e := proveEnv(t)
	rc, out, got := proveResults(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, out)
	}
	for _, n := range proveCheckNames {
		if got[n] != "pass" {
			t.Errorf("check %s: %q, want pass\n%s", n, got[n], out)
		}
	}
	if len(got) != len(proveCheckNames) || !strings.Contains(out, "10 passed, 0 failed, 0 not checked") {
		t.Errorf("unexpected output:\n%s", out)
	}
	// One line per check, plus the summary.
	if n := len(strings.Split(strings.TrimSpace(out), "\n")); n != len(proveCheckNames)+1 {
		t.Errorf("%d lines, want %d:\n%s", n, len(proveCheckNames)+1, out)
	}
}

func (e *env) markerPath(hat string) string {
	if hat == "" {
		return filepath.Join(e.root, browser.RootMarkerName)
	}
	return filepath.Join(e.root, browser.ManagedProfileDirName(hat), browser.ProfileMarkerName)
}

func (e *env) rewrite(p string, mutate func(string) string) {
	e.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(mutate(string(b))), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

const otherID = "fedcba9876543210fedcba9876543210"

// TestProveFixtureMatrix: every deliberate fault yields exactly the named failing
// check and a non-zero exit; the checks that depend on it say "not checked".
func TestProveFixtureMatrix(t *testing.T) {
	foreignPolicy := browser.PolicyInfo{Exists: true, Marked: true, Owner: "hats:" + otherID}
	rows := []struct {
		name       string
		fault      func(e *env)
		fail       string
		notChecked []string
	}{
		{"configuration invalid", func(e *env) { e.rewrite(e.cfgPath, func(string) string { return "schema_version: 2\n" }) }, "config",
			[]string{"start-page", "install-record", "root-folder", "root-marker", "hat-folders", "hat-markers", "proxy-file", "policy", "browser"}},
		{"install record absent", func(e *env) { _ = os.Remove(e.recPath()) }, "install-record", nil},
		{"install record of another installation", func(e *env) {
			e.writeRecord(func(r *hatsconfig.InstallRecord) { r.InstallationID = otherID })
		}, "install-record", nil},
		{"install record corrupt", func(e *env) { e.rewrite(e.recPath(), func(string) string { return "{not json" }) }, "install-record", nil},
		{"profiles root absent", func(e *env) { _ = os.RemoveAll(e.root) }, "root-folder", []string{"root-marker", "hat-folders", "hat-markers"}},
		{"profiles root is a link", func(e *env) {
			moved := e.root + "-real"
			if err := os.Rename(e.root, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, e.root); err != nil {
				t.Fatal(err)
			}
		}, "root-folder", []string{"root-marker", "hat-folders", "hat-markers"}},
		{"root marker removed", func(e *env) { _ = os.Remove(e.markerPath("")) }, "root-marker", []string{"hat-markers"}},
		{"root marker of another installation", func(e *env) {
			e.rewrite(e.markerPath(""), func(s string) string { return strings.ReplaceAll(s, testInstallationID, otherID) })
		}, "root-marker", []string{"hat-markers"}},
		{"hat folder absent", func(e *env) {
			_ = os.Remove(e.markerPath("keep"))
			_ = os.Remove(filepath.Dir(e.markerPath("keep")))
		}, "hat-folders", nil},
		{"hat folder is a link", func(e *env) {
			dir := filepath.Dir(e.markerPath("keep"))
			moved := dir + "-real"
			if err := os.Rename(dir, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, dir); err != nil {
				t.Fatal(err)
			}
		}, "hat-folders", nil},
		{"hat marker removed", func(e *env) { _ = os.Remove(e.markerPath("keep")) }, "hat-markers", nil},
		{"hat marker of another installation", func(e *env) {
			e.rewrite(e.markerPath("tmp"), func(s string) string { return strings.ReplaceAll(s, testInstallationID, otherID) })
		}, "hat-markers", nil},
		{"hat marker of another hat", func(e *env) {
			e.rewrite(e.markerPath("tmp"), func(s string) string { return strings.ReplaceAll(s, `"hat":"tmp"`, `"hat":"keep"`) })
		}, "hat-markers", nil},
		{"hat class differs from the marker", func(e *env) {
			e.rewrite(e.cfgPath, func(s string) string {
				return strings.Replace(s, "name: keep\n    class: durable", "name: keep\n    class: throwaway", 1)
			})
		}, "hat-markers", nil},
		{"hat marker is a link", func(e *env) {
			m := e.markerPath("keep")
			real := filepath.Join(e.home, "real-marker")
			if err := os.Rename(m, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, m); err != nil {
				t.Fatal(err)
			}
		}, "hat-markers", nil},
		{"proxy file is another installation's", func(e *env) {
			_ = os.WriteFile(filepath.Join(filepath.Dir(e.cfgPath), hatsconfig.ProxyFileName), []byte("// not ours\nfunction FindProxyForURL(){return \"DIRECT\";}\n"), 0o600)
		}, "proxy-file", nil},
		{"proxy file is a link", func(e *env) {
			real := filepath.Join(e.home, "real.pac")
			_ = os.WriteFile(real, []byte("x\n"), 0o600)
			if err := os.Symlink(real, filepath.Join(filepath.Dir(e.cfgPath), hatsconfig.ProxyFileName)); err != nil {
				t.Fatal(err)
			}
		}, "proxy-file", nil},
		{"policy has no marker", func(e *env) { e.a.policyState = func() browser.PolicyInfo { return browser.PolicyInfo{Exists: true} } }, "policy", nil},
		{"policy marker unreadable", func(e *env) {
			e.a.policyState = func() browser.PolicyInfo { return browser.PolicyInfo{Exists: true, Malformed: true} }
		}, "policy", nil},
		{"policy owned by another installation", func(e *env) { e.a.policyState = func() browser.PolicyInfo { return foreignPolicy } }, "policy", nil},
		{"browser not found", func(e *env) {
			e.rewrite(e.cfgPath, func(s string) string { return strings.Replace(s, e.fake, filepath.Join(e.home, "no-such-browser"), 1) })
		}, "browser", nil},
	}
	// What the failing check's line must say where the name alone does not tell faults apart.
	details := map[string]string{
		"profiles root is a link":                "symbolic link",
		"hat folder is a link":                   "symbolic link",
		"root marker of another installation":    "belongs to another installation",
		"hat marker of another installation":     "another installation",
		"hat class differs from the marker":      "was created as",
		"proxy file is a link":                   "not a regular file",
		"install record of another installation": "another installation",
	}
	covered := map[string]bool{}
	for _, r := range rows {
		covered[r.fail] = true
		t.Run(r.name, func(t *testing.T) {
			e := proveEnv(t)
			// Negative control: before the fault, the very same checks all pass.
			if rc, out, got := proveResults(t, e); rc != 0 || len(failing(got)) != 0 {
				t.Fatalf("healthy before the fault: rc=%d\n%s", rc, out)
			}
			r.fault(e)
			rc, out, got := proveResults(t, e)
			if rc == 0 {
				t.Errorf("exit 0 with a fault\n%s", out)
			}
			if f := failing(got); len(f) != 1 || f[0] != r.fail {
				t.Errorf("failing checks %v, want exactly [%s]\n%s", f, r.fail, out)
			}
			if detail := details[r.name]; detail != "" {
				found := false
				for _, l := range strings.Split(out, "\n") {
					if strings.HasPrefix(l, "FAIL ") && strings.Contains(l, " "+r.fail+" ") && strings.Contains(l, detail) {
						found = true
					}
				}
				if !found {
					t.Errorf("the %s line does not say %q\n%s", r.fail, detail, out)
				}
			}
			nc := map[string]bool{}
			for _, n := range r.notChecked {
				nc[n] = true
			}
			for _, n := range proveCheckNames {
				switch {
				case n == r.fail:
				case nc[n]:
					if got[n] != "not checked" {
						t.Errorf("%s: %q, want not checked\n%s", n, got[n], out)
					}
				default:
					if got[n] != "pass" {
						t.Errorf("%s: %q, want pass\n%s", n, got[n], out)
					}
				}
			}
		})
	}
	for _, n := range proveCheckNames {
		if n == "start-page" {
			continue // its fault needs no installed state; TestProveStartPage covers it
		}
		if !covered[n] {
			t.Errorf("no fault in the matrix for check %s", n)
		}
	}
}

// A check that cannot run is "not checked", never pass, and the exit is non-zero.
func TestProveNotCheckedIsNeverPass(t *testing.T) {
	t.Run("policy cannot be read", func(t *testing.T) {
		e := proveEnv(t)
		e.a.policyState = func() browser.PolicyInfo {
			// What the operating system returns for a file hats may not read: a *fs.PathError.
			return browser.PolicyInfo{Exists: true, Err: &fs.PathError{Op: "open", Path: "/policy.plist", Err: syscall.EACCES}}
		}
		rc, out, got := proveResults(t, e)
		if got["policy"] != "not checked" || rc == 0 || len(failing(got)) != 0 || !strings.Contains(out, "permission denied") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("proxy file unreadable", func(t *testing.T) {
		e := proveEnv(t)
		p := filepath.Join(filepath.Dir(e.cfgPath), hatsconfig.ProxyFileName)
		if err := os.WriteFile(p, []byte("x\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		if f, err := os.Open(p); err == nil {
			f.Close()
			t.Skip("file can be read despite mode 000 (running as root?)")
		}
		rc, out, got := proveResults(t, e)
		if got["proxy-file"] != "not checked" || rc == 0 || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("install record unreadable", func(t *testing.T) {
		e := proveEnv(t)
		if err := os.Chmod(e.recPath(), 0o000); err != nil {
			t.Fatal(err)
		}
		if f, err := os.Open(e.recPath()); err == nil {
			f.Close()
			t.Skip("file can be read despite mode 000 (running as root?)")
		}
		rc, out, got := proveResults(t, e)
		if got["install-record"] != "not checked" || rc == 0 || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("policy path does not exist on this platform", func(t *testing.T) {
		e := proveEnv(t)
		e.a.goos = "linux"
		e.a.policyState = func() browser.PolicyInfo {
			t.Error("the policy was read on a platform without it")
			return browser.PolicyInfo{}
		}
		rc, out, got := proveResults(t, e)
		if got["policy"] != "not checked" || !strings.Contains(out, "only on macOS") {
			t.Errorf("policy: %q\n%s", got["policy"], out)
		}
		// Not applicable is shown, not hidden, and does not make a healthy install fail.
		if rc != 0 || len(failing(got)) != 0 || !strings.Contains(out, "9 passed, 0 failed, 1 not checked") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
}

// A present policy carrying this installation's marker, and none at all, both pass.
func TestProvePolicyStates(t *testing.T) {
	e := proveEnv(t)
	e.a.policyState = func() browser.PolicyInfo {
		return browser.PolicyInfo{Exists: true, Marked: true, Owner: policyOwner(&hatsconfig.File{InstallationID: testInstallationID})}
	}
	rc, out, got := proveResults(t, e)
	if rc != 0 || got["policy"] != "pass" || !strings.Contains(out, "this installation") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// A link is a finding and is never followed: what lies behind it is not read or changed.
func TestProveNeverFollowsALink(t *testing.T) {
	e := proveEnv(t)
	outside := filepath.Join(e.home, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	// Behind the link: a perfectly valid copy of the hat folder.
	dir := filepath.Dir(e.markerPath("keep"))
	if err := os.Rename(dir, filepath.Join(outside, "hat-keep")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "hat-keep"), dir); err != nil {
		t.Fatal(err)
	}
	rc, out, got := proveResults(t, e)
	if rc == 0 || got["hat-folders"] != "FAIL" || !strings.Contains(out, "symbolic link") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
	if got["hat-markers"] != "pass" || !strings.Contains(out, "1 hat marker(s)") {
		t.Errorf("the linked hat was read through the link:\n%s", out)
	}
}

func TestProveUsage(t *testing.T) {
	e := proveEnv(t)
	if rc, _, er := e.run("prove", "extra", "--config", e.cfgPath); rc != 2 || !strings.Contains(er, "unexpected argument") {
		t.Errorf("rc=%d %q", rc, er)
	}
	if rc, _, er := e.run("prove", "--nope"); rc != 2 || !strings.Contains(er, "usage:") {
		t.Errorf("rc=%d %q", rc, er)
	}
	_, _, er := e.run("version")
	_ = er
}

// The new command changes the others' text in one place only: plan and status say that
// prove is available (and, since doctor exists, doctor too: its "not available" line is gone and
// the rest stays), and the usage names prove.
func TestProveLeavesOtherOutputsUnchanged(t *testing.T) {
	e := proveEnv(t)
	for _, c := range []string{"plan", "status"} {
		rc, out, _ := e.run(c, "--config", e.cfgPath)
		if rc != 0 || strings.Contains(out, "doctor (no diagnostics command)") || !strings.Contains(out, "  - proxy file generation\n") || strings.Contains(out, "prove and doctor") {
			t.Errorf("%s: rc=%d\n%s", c, rc, out)
		}
	}
	if rc, _, er := e.run(); rc != 2 || !strings.Contains(er, "  prove    [--config PATH]") {
		t.Errorf("usage: %d %q", rc, er)
	}
}

// What the user sees after an apply that ran beside a launch on a Mac with no profiles
// root, when the launch wrote the root marker into the root the apply made. The apply
// keeps that root and does not record it; internal/browser shows that the record and the
// folders are then exactly those of the earlier flow (the apply refused, the user ran it
// again). Here that state is built (a root made and marked by this installation, not by
// apply) and both endings are checked: one apply, and an apply run a second time. Both
// exit 0 and prove fails install-record the same way, naming the root's marker.
func TestApplyBesideLaunchKeptRootProveNamesIt(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if err := os.MkdirAll(filepath.Dir(e.root), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := browser.EnsureManaged(e.root, nil, browser.Owner{ID: testInstallationID}); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for run := 1; run <= 2; run++ {
		e.mustRun(t, "apply", "--config", e.cfgPath)
		rc, out, got := proveResults(t, e)
		if rc != 1 || got["install-record"] != "FAIL" || len(failing(got)) != 1 {
			t.Fatalf("after apply %d: rc=%d failing %v\n%s", run, rc, failing(got), out)
		}
		var line string
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[0] == "FAIL" && f[1] == "install-record" {
				line = l
			}
		}
		if !strings.Contains(line, "uninstall will not remove it") || !strings.Contains(line, e.markerPath("")) {
			t.Errorf("after apply %d: %q\n%s", run, line, out)
		}
		lines = append(lines, line)
	}
	if lines[0] != lines[1] {
		t.Errorf("a second apply changed what prove says:\n%s\n%s", lines[0], lines[1])
	}
}
