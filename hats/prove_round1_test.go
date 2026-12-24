package hats

// `blackbird hats prove`: the install record is compared with the disk,
// the proxy file with the configuration, links above the root are named, an unreadable
// item is "not checked", and more conditions.

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// looseListing is fullListing for trees that contain folders made unreadable on
// purpose: a path that cannot be looked at is listed as such, not a failure.
func looseListing(dir string) string {
	var lines []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		fi, lerr := os.Lstat(p)
		if lerr != nil {
			lines = append(lines, p+" LSTATERR "+lerr.Error())
			return nil
		}
		line := fmt.Sprintf("%s %s size=%d mtime=%d", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() {
			if b, rerr := os.ReadFile(p); rerr == nil {
				line += fmt.Sprintf(" len=%d sum=%x", len(b), b)
			}
		}
		lines = append(lines, line)
		return nil
	})
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// proveLoose runs prove like proveResults, with the listing that tolerates unreadable folders.
func proveLoose(t *testing.T, e *env) (int, string, map[string]string) {
	t.Helper()
	before := looseListing(e.base())
	rc, out, er := e.run("prove", "--config", e.cfgPath)
	if after := looseListing(e.base()); after != before {
		t.Errorf("prove changed the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if rc == 2 {
		t.Fatalf("usage error: %q", er)
	}
	got := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		for _, st := range []string{"not checked", "pass", "FAIL"} {
			if strings.HasPrefix(l, st+" ") {
				got[strings.Fields(strings.TrimSpace(strings.TrimPrefix(l, st)))[0]] = st
			}
		}
	}
	return rc, out, got
}

// lineOf returns the output line of check name.
func lineOf(out, name string) string {
	for _, l := range strings.Split(out, "\n") {
		for _, st := range []string{"not checked", "pass", "FAIL"} {
			if rest, ok := strings.CutPrefix(l, st+" "); ok && strings.HasPrefix(strings.TrimSpace(rest), name+" ") {
				return l
			}
		}
	}
	return ""
}

// onlyFailing requires exactly the named check to FAIL and the exit to be non-zero.
func onlyFailing(t *testing.T, rc int, out string, got map[string]string, name string) {
	t.Helper()
	if rc == 0 {
		t.Errorf("exit 0\n%s", out)
	}
	if f := failing(got); len(f) != 1 || f[0] != name {
		t.Errorf("failing checks %v, want exactly [%s]\n%s", f, name, out)
	}
}

func skipIfCanReadDespiteMode(t *testing.T, p string, wasDir bool) {
	t.Helper()
	if wasDir {
		if d, err := os.Open(p); err == nil {
			d.Close()
			t.Skip("can read despite mode 000 (running as root?)")
		}
		return
	}
	if f, err := os.Open(p); err == nil {
		f.Close()
		t.Skip("can read despite mode 000 (running as root?)")
	}
}

// ---- the install record is compared with the disk ----

// Apply killed after it made hat-tmp and its marker, before it recorded them.
func killedBeforeRecordingHat(t *testing.T) (*env, string) {
	t.Helper()
	e := applyEnv(t)
	e.a.goos = "darwin"
	kill := filepath.Join(e.root, "hat-tmp")
	e.a.beforeRecord = func(f, m []string) {
		if anyIs(f, kill) {
			panic("killed")
		}
	}
	if !killedRun(e) {
		t.Fatal("apply was not killed")
	}
	e.a.beforeRecord = nil
	return e, kill
}

// Apply killed after it made the root and its marker, before it recorded them; apply run again.
func killedBeforeRecordingRoot(t *testing.T) *env {
	t.Helper()
	e := applyEnv(t)
	e.a.goos = "darwin"
	e.a.beforeRecord = func(f, m []string) {
		if anyIs(f, e.root) {
			panic("killed")
		}
	}
	if !killedRun(e) {
		t.Fatal("apply was not killed")
	}
	e.a.beforeRecord = nil
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("apply again: rc=%d %q %q", rc, out, er)
	}
	return e
}

// A hat added to the configuration after apply, then launched (launch adopts and marks it).
func hatAddedThenLaunched(t *testing.T) (*env, string) {
	t.Helper()
	e := proveEnv(t)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "hats:\n", "hats:\n  - name: newhat\n    class: durable\n", 1)
	})
	e.mustLaunch("newhat")
	return e, filepath.Join(e.root, "hat-newhat")
}

func TestProveInstallRecordMissingEntries(t *testing.T) {
	t.Run("apply killed before recording a hat it made", func(t *testing.T) {
		e, dir := killedBeforeRecordingHat(t)
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if l := lineOf(out, "install-record"); !strings.Contains(l, dir) || !strings.Contains(l, "not list") {
			t.Errorf("the line does not name %s as unrecorded:\n%s", dir, out)
		}
		// A second apply does not record what it did not make: still a finding.
		if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
			t.Fatalf("apply again: %d %q %q", rc, out, er)
		}
		rc, out, got = proveResults(t, e)
		onlyFailing(t, rc, out, got, "install-record")
	})
	t.Run("apply killed before recording the root, then run again", func(t *testing.T) {
		e := killedBeforeRecordingRoot(t)
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if l := lineOf(out, "install-record"); !strings.Contains(l, e.root) || !strings.Contains(l, browser.RootMarkerName) {
			t.Errorf("the line does not name the root and its marker:\n%s", out)
		}
	})
	t.Run("hat added to the configuration after apply, then launched", func(t *testing.T) {
		e, dir := hatAddedThenLaunched(t)
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if l := lineOf(out, "install-record"); !strings.Contains(l, dir) {
			t.Errorf("the line does not name %s:\n%s", dir, out)
		}
	})
	t.Run("a hat folder in the root, not declared, this installation's, not recorded", func(t *testing.T) {
		e := proveEnv(t)
		addStray(t, e, false)
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if l := lineOf(out, "install-record"); !strings.Contains(l, "hat-stray") || !strings.Contains(l, "not declared") {
			t.Errorf("the line does not name hat-stray:\n%s", out)
		}
	})
	t.Run("the same folder, recorded, passes", func(t *testing.T) {
		e := proveEnv(t)
		addStray(t, e, true)
		if rc, out, got := proveResults(t, e); rc != 0 || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a record that lists the markers but not the folders (adopted) passes", func(t *testing.T) {
		e := proveEnv(t)
		e.writeRecord(func(r *hatsconfig.InstallRecord) { r.Folders = []string{} })
		if rc, out, got := proveResults(t, e); rc != 0 || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a healthy install passes 10 of 10", func(t *testing.T) {
		e := proveEnv(t)
		if rc, out, _ := proveResults(t, e); rc != 0 || !strings.Contains(out, "10 passed, 0 failed, 0 not checked") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
}

// addStray makes <root>/hat-stray carry a valid marker of this installation for a hat
// the configuration does not declare, and lists it in the record when recorded is set.
func addStray(t *testing.T, e *env, recorded bool) {
	t.Helper()
	d := filepath.Join(e.root, "hat-stray")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.markerPath("keep"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, browser.ProfileMarkerName), []byte(strings.Replace(string(b), `"hat":"keep"`, `"hat":"stray"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if recorded {
		e.writeRecord(func(r *hatsconfig.InstallRecord) {
			r.Add([]string{d}, []string{filepath.Join(d, browser.ProfileMarkerName)})
		})
	}
}

// ---- the rule: prove passes only if uninstall would leave nothing of this installation's ----

// leftovers lists what is on disk after uninstall and still verifies as this
// installation's, by the same ownership functions: a hat folder with its marker, the
// root with its marker. What uninstall keeps by design is not a leftover: a hat folder
// that holds profile data besides its marker, and a root that holds anything besides its marker.
func leftovers(t *testing.T, e *env) []string {
	t.Helper()
	own := browser.Owner{ID: testInstallationID}
	var out []string
	entries, err := os.ReadDir(e.root)
	if err != nil {
		return nil
	}
	onlyMarker := true
	for _, en := range entries {
		if en.Name() == browser.RootMarkerName {
			continue
		}
		onlyMarker = false
		hat, ok := strings.CutPrefix(en.Name(), browser.ProfileDirPrefix)
		if !ok || !en.IsDir() {
			continue
		}
		for _, class := range []string{"durable", "throwaway"} {
			if st, perr := browser.ProfileOwnership(e.root, hat, class, own); perr == nil && st == "owned" {
				inside, _ := os.ReadDir(filepath.Join(e.root, en.Name()))
				if len(inside) == 1 { // only its marker: uninstall should have removed it
					out = append(out, filepath.Join(e.root, en.Name()))
				}
				break
			}
		}
	}
	if st, err := browser.CheckManagedRoot(e.root, own); err == nil && st == browser.RootMarked && onlyMarker {
		out = append(out, e.root)
	}
	return out
}

// requireRule: when prove exits 0 on the current state, uninstall leaves nothing of this
// installation's behind. Each state is its own temporary installation, so running
// uninstall on it afterwards is running it on a copy.
func requireRule(t *testing.T, e *env, label string) (proved bool) {
	t.Helper()
	rc, out, _ := proveLoose(t, e)
	if rc != 0 {
		return false
	}
	e.a.euid = func() int { return 501 }
	urc, uout, uer := e.run("uninstall", "--config", e.cfgPath)
	if left := leftovers(t, e); len(left) > 0 {
		t.Errorf("%s: prove exited 0 (\n%s) but uninstall (rc=%d) left %v\n%s%s", label, out, urc, left, uout, uer)
	}
	return true
}

func TestProveRuleThreeStates(t *testing.T) {
	t.Run("kill before recording a hat", func(t *testing.T) {
		e, _ := killedBeforeRecordingHat(t)
		if requireRule(t, e, "kill before hat") {
			t.Error("prove passed")
		}
	})
	t.Run("kill before recording the root", func(t *testing.T) {
		e := killedBeforeRecordingRoot(t)
		if requireRule(t, e, "kill before root") {
			t.Error("prove passed")
		}
	})
	t.Run("hat added then launched", func(t *testing.T) {
		e, _ := hatAddedThenLaunched(t)
		if requireRule(t, e, "hat added") {
			t.Error("prove passed")
		}
	})
	t.Run("healthy: passes, and uninstall leaves nothing", func(t *testing.T) {
		e := proveEnv(t)
		if !requireRule(t, e, "healthy") {
			t.Error("prove failed on a healthy install")
		}
		if exists(e.root) {
			t.Errorf("the root is still there after uninstall")
		}
	})
}

type roundHatFault int

const (
	rhNone roundHatFault = iota
	rhMarkerGone
	rhMarkerForeign
	rhMarkerOtherHat
	rhFolderGone
	rhFolderLink
	rhFolderFile
	rhMarkerLink
	rhData
	rhNested
	rhMarkerV1
	rhEmptyFolder
	rhUnrecorded       // the hat's folder and marker are not in the record
	rhMarkerUnrecorded // only the marker is not in the record
	rhCount
)

var rhNames = []string{"none", "marker-gone", "marker-foreign", "marker-other-hat", "folder-gone", "folder-link", "folder-file", "marker-link", "data", "nested", "marker-v1", "empty-folder", "unrecorded", "marker-unrecorded"}

func applyRoundHatFault(t *testing.T, e *env, h string, f roundHatFault) {
	m := e.markerPath(h)
	d := filepath.Dir(m)
	dropFromRecord := func(folder bool) {
		e.writeRecord(func(r *hatsconfig.InstallRecord) {
			keep := func(l []string, drop ...string) []string {
				out := []string{}
				for _, x := range l {
					skip := false
					for _, dd := range drop {
						if x == dd {
							skip = true
						}
					}
					if !skip {
						out = append(out, x)
					}
				}
				return out
			}
			r.Markers = keep(r.Markers, m)
			if folder {
				r.Folders = keep(r.Folders, d)
			}
		})
	}
	switch f {
	case rhMarkerGone:
		os.Remove(m)
		os.WriteFile(filepath.Join(d, "Cookies"), []byte("x"), 0o600)
	case rhMarkerForeign:
		e.rewrite(m, func(s string) string { return strings.ReplaceAll(s, testInstallationID, otherID) })
	case rhMarkerOtherHat:
		other := "tmp"
		if h == "tmp" {
			other = "keep"
		}
		e.rewrite(m, func(s string) string { return strings.Replace(s, `"hat":"`+h+`"`, `"hat":"`+other+`"`, 1) })
	case rhFolderGone:
		os.Remove(m)
		os.Remove(d)
	case rhFolderLink:
		os.Rename(d, d+"-real")
		os.Symlink(d+"-real", d)
	case rhFolderFile:
		os.Remove(m)
		os.Remove(d)
		os.WriteFile(d, []byte("x"), 0o600)
	case rhMarkerLink:
		os.Rename(m, m+"-real")
		os.Symlink(m+"-real", m)
	case rhData:
		os.WriteFile(filepath.Join(d, "Cookies"), []byte("x"), 0o600)
	case rhNested:
		os.MkdirAll(filepath.Join(d, "sub"), 0o700)
		b, _ := os.ReadFile(e.markerPath(""))
		os.WriteFile(filepath.Join(d, "sub", browser.RootMarkerName), b, 0o600)
	case rhMarkerV1:
		e.rewrite(m, func(s string) string {
			s = strings.Replace(s, `"installation":"`+testInstallationID+`",`, "", 1)
			return strings.Replace(s, `"version":2`, `"version":1`, 1)
		})
	case rhEmptyFolder:
		os.Remove(m)
	case rhUnrecorded:
		dropFromRecord(true)
	case rhMarkerUnrecorded:
		dropFromRecord(false)
	}
}

// 200 generated states: one root fault and one fault per hat each. Whenever prove exits 0,
// uninstall leaves nothing that verifies as this installation's.
func TestProveRuleGeneratedStates(t *testing.T) {
	r := rand.New(rand.NewSource(602))
	proved, byUnrecorded := 0, 0
	for i := 0; i < 200; i++ {
		rootF := r.Intn(8) // 0 and 5: none; 1 marker gone; 2 foreign; 3 link; 4 class swap; 6 root marker unrecorded; 7 a stray hat folder
		if rootF == 5 {
			rootF = 0
		}
		pick := func() roundHatFault {
			if r.Intn(3) == 0 {
				return rhNone
			}
			return roundHatFault(r.Intn(int(rhCount)))
		}
		faults := map[string]roundHatFault{"keep": pick(), "tmp": pick()}
		e := proveEnv(t)
		for _, h := range []string{"keep", "tmp"} {
			applyRoundHatFault(t, e, h, faults[h])
		}
		switch rootF {
		case 1:
			os.Remove(e.markerPath(""))
		case 2:
			e.rewrite(e.markerPath(""), func(s string) string { return strings.ReplaceAll(s, testInstallationID, otherID) })
		case 3:
			moved := e.root + "-real"
			os.Rename(e.root, moved)
			os.Symlink(moved, e.root)
		case 4:
			e.rewrite(e.cfgPath, func(s string) string {
				return strings.Replace(s, "name: keep\n    class: durable", "name: keep\n    class: throwaway", 1)
			})
		case 6: // root marker not in the record
			e.writeRecord(func(r *hatsconfig.InstallRecord) {
				m := []string{}
				for _, x := range r.Markers {
					if x != e.markerPath("") {
						m = append(m, x)
					}
				}
				r.Markers = m
			})
		case 7:
			if faults["keep"] != rhNone {
				break // the stray marker is copied from keep's
			}
			if r.Intn(2) == 0 {
				addStray(t, e, false)
			} else {
				addStray(t, e, true)
			}
		}
		label := fmt.Sprintf("state %d root=%d keep=%s tmp=%s", i, rootF, rhNames[faults["keep"]], rhNames[faults["tmp"]])
		if requireRule(t, e, label) {
			proved++
		}
		// States with entries missing from the record (their count only proves the generator reaches them).
		if rootF == 6 || faults["keep"] >= rhUnrecorded || faults["tmp"] >= rhUnrecorded {
			byUnrecorded++
		}
	}
	if proved < 10 {
		t.Errorf("only %d of 200 states passed prove: the rule is barely exercised", proved)
	}
	if byUnrecorded < 20 {
		t.Errorf("only %d states had unrecorded entries", byUnrecorded)
	}
	t.Logf("200 states: prove passed %d; %d had unrecorded entries", proved, byUnrecorded)
}

// ---- the proxy file against the configuration ----

const roundProxyBlock = "proxy:\n  default: direct\n  proxies:\n    - name: work\n      address: proxy.example.test:3128\n  via:\n    - proxy: work\n      hosts: [\"*.corp.example.test\"]\n"

func TestProveProxyFileContent(t *testing.T) {
	write := func(t *testing.T, e *env) {
		t.Helper()
		f, err := hatsconfig.Load(e.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.WriteProxyFile(filepath.Dir(e.cfgPath)); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("the file equals what the configuration renders", func(t *testing.T) {
		e := proveEnv(t)
		e.rewrite(e.cfgPath, func(s string) string { return s + roundProxyBlock })
		write(t, e)
		rc, out, got := proveResults(t, e)
		if rc != 0 || got["proxy-file"] != "pass" || !strings.Contains(lineOf(out, "proxy-file"), "equals what the configuration renders") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("the configuration changed after the file was written", func(t *testing.T) {
		e := proveEnv(t)
		e.rewrite(e.cfgPath, func(s string) string { return s + roundProxyBlock })
		write(t, e)
		e.rewrite(e.cfgPath, func(s string) string {
			return strings.Replace(s, "proxy.example.test:3128", "other.example.test:8080", 1)
		})
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "proxy-file")
		if !strings.Contains(lineOf(out, "proxy-file"), "stale") {
			t.Errorf("the line does not say stale:\n%s", out)
		}
	})
	t.Run("the file is there but the configuration has no proxy section", func(t *testing.T) {
		e := proveEnv(t)
		e.rewrite(e.cfgPath, func(s string) string { return s + roundProxyBlock })
		write(t, e)
		e.rewrite(e.cfgPath, func(s string) string { return strings.Replace(s, roundProxyBlock, "", 1) })
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "proxy-file")
		if !strings.Contains(lineOf(out, "proxy-file"), "no proxy: section") {
			t.Errorf("the line does not say so:\n%s", out)
		}
	})
	t.Run("the configuration has a proxy section and no file is there", func(t *testing.T) {
		e := proveEnv(t)
		e.rewrite(e.cfgPath, func(s string) string { return s + roundProxyBlock })
		if rc, out, got := proveResults(t, e); rc != 0 || got["proxy-file"] != "pass" {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
}

// ---- links above the root and at the configuration are named ----

func TestProveNamesLinksAboveTheRootAndAtTheConfiguration(t *testing.T) {
	t.Run("no link: nothing is added", func(t *testing.T) {
		e := proveEnv(t)
		_, out, _ := proveResults(t, e)
		if strings.Contains(out, "resolves to") {
			t.Errorf("a note without a link:\n%s", out)
		}
	})
	t.Run("the folder above the root is a link", func(t *testing.T) {
		e := proveEnv(t)
		parent := filepath.Dir(e.root)
		real := filepath.Join(e.base(), "elsewhere")
		if err := os.Rename(parent, real); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, parent); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveResults(t, e)
		if rc != 0 || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
		if l := lineOf(out, "root-folder"); !strings.Contains(l, "resolves to "+filepath.Join(real, filepath.Base(e.root))) {
			t.Errorf("root-folder does not say where the link leads:\n%s", out)
		}
	})
	t.Run("the configuration file is a link", func(t *testing.T) {
		e := proveEnv(t)
		real := filepath.Join(e.base(), "elsewhere-config.yaml")
		b, _ := os.ReadFile(e.cfgPath)
		os.WriteFile(real, b, 0o600)
		os.Remove(e.cfgPath)
		os.Symlink(real, e.cfgPath)
		rc, out, _ := proveResults(t, e)
		if rc != 0 || !strings.Contains(lineOf(out, "config"), "resolves to "+real) {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
}

// ---- more conditions ----

func TestProveRound1Conditions(t *testing.T) {
	t.Run("an empty root with no marker (a kill between the marker's removal and the folder's)", func(t *testing.T) {
		e := proveEnv(t)
		entries, _ := os.ReadDir(e.root)
		for _, en := range entries {
			if err := os.RemoveAll(filepath.Join(e.root, en.Name())); err != nil {
				t.Fatal(err)
			}
		}
		rc, out, got := proveResults(t, e)
		if rc == 0 || got["root-marker"] != "FAIL" || !strings.Contains(lineOf(out, "root-marker"), "empty") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a regular file where the root should be is refused with the configuration", func(t *testing.T) {
		e := proveEnv(t)
		if err := os.RemoveAll(e.root); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.root, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveResults(t, e)
		// The configuration check (Validate) looks at the root first, so this is where it
		// shows; the root-folder check's own "not a folder" branch is only a guard for a
		// change between the two looks.
		if rc == 0 || got["config"] != "FAIL" || !strings.Contains(lineOf(out, "config"), "is not a directory") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a regular file where a hat folder should be", func(t *testing.T) {
		e := proveEnv(t)
		d := filepath.Dir(e.markerPath("keep"))
		os.Remove(e.markerPath("keep"))
		os.Remove(d)
		if err := os.WriteFile(d, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveResults(t, e)
		if rc == 0 || got["hat-folders"] != "FAIL" || !strings.Contains(lineOf(out, "hat-folders"), "is not a folder") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a hat entry that cannot be looked at is not checked", func(t *testing.T) {
		e := proveEnv(t)
		if err := os.Chmod(e.root, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(e.root, 0o700) })
		skipIfCanReadDespiteMode(t, e.root, true)
		rc, out, got := proveLoose(t, e)
		if rc == 0 || got["hat-folders"] != "not checked" || got["root-marker"] != "not checked" || len(failing(got)) != 0 {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("a folder above the root that cannot be searched is a configuration finding, never a pass", func(t *testing.T) {
		e := proveEnv(t)
		parent := filepath.Dir(e.root)
		if err := os.Chmod(parent, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(parent, 0o700) })
		if _, err := os.Lstat(e.root); err == nil {
			t.Skip("can look through a folder without search permission (running as root?)")
		}
		rc, out, got := proveLoose(t, e)
		if rc == 0 || got["config"] != "FAIL" || !strings.Contains(lineOf(out, "config"), "permission denied") || strings.Contains(out, "pass        root-folder") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	// An unreadable marker or folder is "not checked", and the reason given is true.
	for _, c := range []struct {
		name  string
		path  func(e *env) string
		dir   bool
		check string
		say   string
	}{
		{"the root's marker", func(e *env) string { return e.markerPath("") }, false, "root-marker", "cannot read the profiles root's marker"},
		{"a hat's marker", func(e *env) string { return e.markerPath("keep") }, false, "hat-markers", "cannot read the marker"},
		{"a hat's folder", func(e *env) string { return filepath.Dir(e.markerPath("keep")) }, true, "hat-markers", "cannot read inside"},
	} {
		t.Run("unreadable: "+c.name, func(t *testing.T) {
			e := proveEnv(t)
			p := c.path(e)
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(p, 0o700) })
			skipIfCanReadDespiteMode(t, p, c.dir)
			rc, out, got := proveLoose(t, e)
			if rc == 0 || got[c.check] != "not checked" || len(failing(got)) != 0 {
				t.Errorf("rc=%d\n%s", rc, out)
			}
			if !strings.Contains(lineOf(out, c.check), c.say) || strings.Contains(lineOf(out, c.check), "not created by this tool") {
				t.Errorf("the reason is not the true one:\n%s", out)
			}
		})
	}
}

// A link, a folder or a file too large at the machine-wide policy path is a file hats
// refuses (FAIL); a read that failed for the operating system's reasons is "not checked".
func TestProvePolicyPathShapeIsAFinding(t *testing.T) {
	for _, msg := range []string{"/p.plist is not a regular file", "/p.plist is larger than 1048576 bytes"} {
		e := proveEnv(t)
		e.a.policyState = func() browser.PolicyInfo { return browser.PolicyInfo{Exists: true, Err: errors.New(msg)} }
		rc, out, got := proveResults(t, e)
		onlyFailing(t, rc, out, got, "policy")
		if !strings.Contains(lineOf(out, "policy"), "refuse") {
			t.Errorf("%s:\n%s", msg, out)
		}
	}
	e := proveEnv(t)
	e.a.policyState = func() browser.PolicyInfo {
		return browser.PolicyInfo{Exists: true, Err: &fs.PathError{Op: "lstat", Path: "/p.plist", Err: syscall.EIO}}
	}
	if rc, out, got := proveResults(t, e); rc == 0 || got["policy"] != "not checked" || len(failing(got)) != 0 {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// A check's message stays on one line, whatever the error underneath says.
func TestProveOneLine(t *testing.T) {
	if got := oneLine("first\n  second\tthird\n"); got != "first second third" {
		t.Errorf("%q", got)
	}
	e := proveEnv(t)
	if err := os.WriteFile(e.cfgPath, []byte("schema_version: 2\nbad: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := proveResults(t, e)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.HasPrefix(l, "FAIL ") && !strings.HasPrefix(l, "not checked ") && !strings.HasPrefix(l, "pass ") && !strings.Contains(l, " passed, ") {
			t.Errorf("a check message spans lines: %q\n%s", l, out)
		}
	}
}
