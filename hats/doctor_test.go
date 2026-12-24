package hats

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

const (
	otherInstall = "fedcba9876543210fedcba9876543210"
	policyHead   = "<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>\n"
	policyTail   = "</dict>\n</plist>\n"
)

// doctorEnv is an applied installation on a "macOS" platform seam, with the policy file
// and the launch agents folder inside the temporary tree. Nothing reads the real
// machine-wide policy path or the real launch agents folder.
func doctorEnv(t *testing.T) *env {
	t.Helper()
	e := proveEnv(t)
	e.a.policyPath = filepath.Join(e.home, "policy.plist")
	e.a.agentsDir = filepath.Join(e.home, "Library", "LaunchAgents")
	e.a.policyState = func() browser.PolicyInfo {
		// Like the real reader (browser.readInstalledPolicy): nothing there is "absent"; a
		// path that is not a regular file, or is over the bound, is an error that is not a
		// path error; a read that fails is a path error; nothing is opened that is not a
		// regular file.
		fi, err := os.Lstat(e.a.policyPath)
		if os.IsNotExist(err) {
			return browser.PolicyInfo{}
		}
		if err != nil {
			return browser.PolicyInfo{Exists: true, Err: err}
		}
		if !fi.Mode().IsRegular() {
			return browser.PolicyInfo{Exists: true, Err: fmt.Errorf("%s is not a regular file", e.a.policyPath)}
		}
		if fi.Size() > 1<<20 {
			return browser.PolicyInfo{Exists: true, Err: fmt.Errorf("%s is larger than %d bytes", e.a.policyPath, 1<<20)}
		}
		b, err := os.ReadFile(e.a.policyPath)
		if err != nil {
			return browser.PolicyInfo{Exists: true, Err: err}
		}
		o, ok, mal := browser.PolicyOwner(b)
		return browser.PolicyInfo{Exists: true, Marked: ok, Malformed: mal, Owner: o}
	}
	return e
}

func (e *env) writePolicy(body string) {
	e.t.Helper()
	if err := os.WriteFile(e.a.policyPath, []byte(policyHead+body+policyTail), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) writeAgent(name, label, owner string) string {
	e.t.Helper()
	if err := os.MkdirAll(e.a.agentsDir, 0o700); err != nil {
		e.t.Fatal(err)
	}
	body := "<dict>\n<key>Label</key>\n<string>" + label + "</string>\n"
	if owner != "" {
		body += "<key>" + agentOwnerKey + "</key>\n<string>" + owner + "</string>\n"
	}
	body += "</dict>\n"
	p := filepath.Join(e.a.agentsDir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// doctorWithDeadline runs doctor in the background and waits at most five seconds; a
// pipe that doctor opened is released by the test, which then fails.
func doctorWithDeadline(t *testing.T, e *env, fifos ...string) (int, string) {
	t.Helper()
	type res struct {
		rc  int
		out string
	}
	ch := make(chan res, 1)
	go func() {
		rc, out, _ := e.run("doctor", "--config", e.cfgPath)
		ch <- res{rc, out}
	}()
	select {
	case r := <-ch:
		return r.rc, r.out
	case <-time.After(5 * time.Second):
		for _, p := range fifos {
			if h, err := os.OpenFile(p, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
				defer h.Close()
			}
		}
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
		}
		t.Fatalf("doctor did not return within 5 seconds: it opened a named pipe")
		return 0, ""
	}
}

// doctorRun runs doctor with a deadline and requires the whole temporary tree to be
// unchanged (path, mode, size, mtime, content hash), then returns rc and output.
func doctorRun(t *testing.T, e *env, fifos ...string) (int, string) {
	t.Helper()
	before := looseListing(e.base())
	rc, out := doctorWithDeadline(t, e, fifos...)
	if after := looseListing(e.base()); after != before {
		t.Errorf("doctor changed the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if rc == 2 {
		t.Fatalf("usage error: %q", out)
	}
	return rc, out
}

func seenSection(out string) string {
	_, s, _ := strings.Cut(out, "seen elsewhere")
	return s
}

func ownSection(out string) string {
	s, _, _ := strings.Cut(out, "seen elsewhere")
	return s
}

func mustHave(t *testing.T, label, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s: output lacks %q:\n%s", label, w, text)
		}
	}
}

func mustNotHave(t *testing.T, label, text string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(text, w) {
			t.Errorf("%s: output has %q:\n%s", label, w, text)
		}
	}
}

func TestDoctorHealthyNothingElse(t *testing.T) {
	e := doctorEnv(t)
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, out)
	}
	mustHave(t, "healthy", out, "this installation (the checks prove makes):", "10 passed, 0 failed, 0 not checked; no other item(s) seen")
	for _, n := range proveCheckNames {
		if !strings.Contains(ownSection(out), n) {
			t.Errorf("own section lacks check %s", n)
		}
	}
	mustHave(t, "healthy", seenSection(out), "no machine-wide policy file", "no launch agents folder", "0 other entr")
}

// The one-sentence difference from prove is in the usage text and the behaviour page.
func TestDoctorUsageSentenceAndReadme(t *testing.T) {
	e := newEnv(t)
	_, _, er := e.run()
	sentence := "Unlike prove, which answers only whether this installation matches its"
	mustHave(t, "usage", strings.Join(strings.Fields(er), " "), strings.Join(strings.Fields(sentence), " "), "doctor [--config PATH]")
	b, err := readDoc("docs/reference/behaviour.md")
	if err != nil {
		t.Fatal(err)
	}
	mustHave(t, "behaviour page", string(b), "## `blackbird hats doctor`", "`prove` answers only whether this installation matches its")
	if rc, _, er := e.run("doctor", "x"); rc != 2 || !strings.Contains(er, "unexpected argument") {
		t.Errorf("extra argument: rc=%d %q", rc, er)
	}
	if rc, _, _ := e.run("doctor", "--bogus"); rc != 2 {
		t.Errorf("bad flag: rc=%d", rc)
	}
}

// Availability line: doctor is no longer listed as missing; the rest is unchanged.
func TestDoctorAvailabilityLine(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	for _, c := range []string{"plan", "status"} {
		_, out, _ := e.run(c, "--config", e.cfgPath)
		mustNotHave(t, c, out, "doctor (no diagnostics command)")
		mustHave(t, c, out, "proxy file generation", "background cleanup agent", "migration from another tool")
	}
}

// Fixture table: state -> lines reported -> exit.
func TestDoctorFixtureTable(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, e *env)
		rc    int
		seen  []string // in the seen-elsewhere section
		own   []string // in the own section
		not   []string // nowhere in the output
	}
	other := "other:" + otherInstall[:8]
	for _, c := range []tc{
		{"policy marked by another owner", func(t *testing.T, e *env) {
			e.writePolicy("<!-- policy-owner: " + other + " -->\n<key>HomepageLocation</key>\n<string>x</string>\n")
		}, 0, []string{"a policy file marked by another owner; 1 key(s)"}, []string{"seen        policy"}, []string{other, "other:", "HomepageLocation"}},
		{"policy with no marker", func(t *testing.T, e *env) { e.writePolicy("<key>A</key>\n<true/>\n<key>B</key>\n<true/>\n") },
			0, []string{"a policy file with no owner marker, so not marked as this installation's; 2 key(s)"}, nil, nil},
		{"policy marker malformed", func(t *testing.T, e *env) {
			e.writePolicy("<!-- policy-owner: a -->\n<!-- policy-owner: b -->\n")
		}, 1 /* prove fails it and the exemption does not cover it */, []string{"unreadable owner marker (malformed or repeated)"}, []string{"FAIL        policy"}, nil},
		{"policy sets the two data-deleting keys", func(t *testing.T, e *env) {
			e.writePolicy("<key>ForceEphemeralProfiles</key>\n<true/>\n<key>ClearBrowsingDataOnExitList</key>\n<array/>\n")
		}, 0, []string{"it sets ForceEphemeralProfiles and ClearBrowsingDataOnExitList, which act on every hat's profile data"}, nil, nil},
		{"policy marked as this installation's", func(t *testing.T, e *env) {
			e.writePolicy("<!-- policy-owner: hats:" + testInstallationID + " -->\n<key>A</key>\n<true/>\n")
		}, 0, []string{"the policy file is marked as this installation's; 1 key(s)"}, []string{"pass        policy"}, nil},
		{"policy path is a link", func(t *testing.T, e *env) {
			tgt := filepath.Join(e.base(), "elsewhere.plist")
			os.WriteFile(tgt, []byte(policyHead+"<key>Z</key>\n"+policyTail), 0o600)
			os.Symlink(tgt, e.a.policyPath)
		}, 1, []string{"not a usable file (it is a symbolic link); not opened"}, []string{"FAIL        policy"}, []string{"1 key(s)"}},
		{"policy path is a folder", func(t *testing.T, e *env) { os.Mkdir(e.a.policyPath, 0o700) },
			1, []string{"(it is a folder); not opened"}, []string{"FAIL        policy"}, nil},
		{"policy larger than the bound", func(t *testing.T, e *env) {
			os.WriteFile(e.a.policyPath, []byte(strings.Repeat("x", 1<<20+1)), 0o600)
		}, 1, []string{"(it is larger than 1048576 bytes); not opened"}, []string{"FAIL        policy"}, nil},
		{"agent marked by another installation", func(t *testing.T, e *env) {
			e.writeAgent(agentLabelPrefix+"a.plist", agentLabelPrefix+"a", "hats:"+otherInstall)
		}, 0, []string{"1 file(s) under hats' prefix marked by another installation"}, nil, []string{otherInstall, "marker text", agentLabelPrefix + "a"}},
		{"agent under the prefix with no owner key", func(t *testing.T, e *env) {
			e.writeAgent(agentLabelPrefix+"b.plist", agentLabelPrefix+"b", "")
		}, 0, []string{"1 file(s) under hats' prefix with no owner marker; blackbird hats would not touch them"}, nil, []string{agentLabelPrefix + "b"}},
		{"agent whose label differs from its name", func(t *testing.T, e *env) {
			e.writeAgent(agentLabelPrefix+"c.plist", agentLabelPrefix+"zzz", "hats:"+testInstallationID)
		}, 0, []string{"1 file(s) under hats' prefix whose label does not match the file name"}, nil, []string{agentLabelPrefix + "zzz", agentLabelPrefix + "c"}},
		{"agent of this installation", func(t *testing.T, e *env) {
			e.writeAgent(agentLabelPrefix+"d.plist", agentLabelPrefix+"d", "hats:"+testInstallationID)
		}, 0, []string{"1 agent file(s) of this installation; 0 other file(s)"}, nil, nil},
		{"agents not under the prefix are counted, never named", func(t *testing.T, e *env) {
			e.writeAgent("org.example.one.plist", "org.example.one", "hats:"+otherInstall)
			e.writeAgent("org.example.two.plist", "org.example.two", "")
		}, 0, []string{"2 other file(s) in", "not under hats' prefix, counted only and not opened"}, nil, []string{"org.example", otherInstall}},
		{"launch agents folder is a link", func(t *testing.T, e *env) {
			out := filepath.Join(e.base(), "outside")
			os.MkdirAll(out, 0o700)
			os.WriteFile(filepath.Join(out, agentLabelPrefix+"e.plist"), []byte("<key>Label</key>"), 0o600)
			os.MkdirAll(filepath.Dir(e.a.agentsDir), 0o700)
			os.Symlink(out, e.a.agentsDir)
		}, 0, []string{"is a symbolic link (never followed)"}, nil, []string{agentLabelPrefix + "e"}},
		{"undeclared hat folder with another installation's marker", func(t *testing.T, e *env) {
			dir := filepath.Join(e.root, "hat-extra")
			os.Mkdir(dir, 0o700)
			os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte(`{"tool":"hats-managed","version":2,"installation":"`+otherInstall+`","kind":"profile","hat":"extra","class":"durable"}`), 0o600)
		}, 0, []string{"1 folder(s) under hats' prefix, not declared, with a marker of another installation"}, nil, []string{otherInstall, "hat-extra"}},
		{"undeclared hat folder with an older marker", func(t *testing.T, e *env) {
			dir := filepath.Join(e.root, "hat-old")
			os.Mkdir(dir, 0o700)
			os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte(`{"tool":"hats-managed","version":1,"kind":"profile","hat":"old","class":"durable"}`), 0o600)
		}, 0, []string{"1 folder(s) under hats' prefix, not declared, with a marker of an older version, with no installation id"}, nil, []string{"hat-old"}},
		{"undeclared hat folder with a marker hats did not write", func(t *testing.T, e *env) {
			dir := filepath.Join(e.root, "hat-odd")
			os.Mkdir(dir, 0o700)
			os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte(`{"tool":"something-else"}`), 0o600)
		}, 0, []string{"1 folder(s) under hats' prefix, not declared, with a marker file that blackbird hats did not write"}, nil, []string{"something-else", "hat-odd"}},
		{"hat- link in the root is not followed", func(t *testing.T, e *env) {
			out := filepath.Join(e.base(), "outside2")
			os.MkdirAll(out, 0o700)
			os.WriteFile(filepath.Join(out, browser.ProfileMarkerName), []byte(`{"tool":"hats-managed","version":2,"installation":"`+otherInstall+`","kind":"profile","hat":"l","class":"durable"}`), 0o600)
			os.Symlink(out, filepath.Join(e.root, "hat-l"))
		}, 0 /* prove does not list an undeclared link */, []string{"1 link(s) under hats' prefix in the profiles root (never followed)"}, nil, []string{otherInstall, "hat-l"}},
		{"folders in the root not under the prefix are counted", func(t *testing.T, e *env) {
			os.Mkdir(filepath.Join(e.root, "Default"), 0o700)
			os.Mkdir(filepath.Join(e.root, "Profile 1"), 0o700)
		}, 0, []string{"2 other entr(ies) in the profiles root not under hats' prefix, counted only and not opened"}, nil, []string{"Profile 1"}},
		{"a declared hat's marker is another installation's", func(t *testing.T, e *env) {
			e.rewrite(e.markerPath("keep"), func(s string) string { return strings.Replace(s, testInstallationID, otherInstall, 1) })
		}, 1 /* own state is broken: launch would refuse it */, []string{"a marker of another installation in "}, []string{"FAIL        hat-markers"}, []string{otherInstall}},
		{"the root's marker is another installation's", func(t *testing.T, e *env) {
			e.rewrite(e.markerPath(""), func(s string) string { return strings.Replace(s, testInstallationID, otherInstall, 1) })
		}, 1, []string{"a marker of another installation in the profiles root"}, []string{"FAIL        root-marker"}, []string{otherInstall}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := doctorEnv(t)
			c.setup(t, e)
			rc, out := doctorRun(t, e)
			if rc != c.rc {
				t.Errorf("rc=%d, want %d\n%s", rc, c.rc, out)
			}
			s, o := seenSection(out), ownSection(out)
			for _, w := range c.seen {
				mustHave(t, "seen", s, w)
			}
			for _, w := range c.own {
				mustHave(t, "own", o, w)
			}
			mustNotHave(t, "output", out, c.not...)
		})
	}
}

func TestDoctorNothingInstalledIsOwnBroken(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.a.goos = "darwin"
	e.a.policyPath = filepath.Join(e.home, "policy.plist")
	e.a.agentsDir = filepath.Join(e.home, "agents")
	rc, out := doctorRun(t, e)
	if rc != 1 {
		t.Errorf("rc=%d, want 1\n%s", rc, out)
	}
	mustHave(t, "not applied", out, "FAIL        install-record", "FAIL        root-folder")
}

func TestDoctorInvalidConfiguration(t *testing.T) {
	e := doctorEnv(t)
	os.WriteFile(e.cfgPath, []byte("schema_version: 99\n"), 0o600)
	rc, out := doctorRun(t, e)
	if rc != 1 {
		t.Errorf("rc=%d, want 1", rc)
	}
	mustHave(t, "invalid config", out, "FAIL        config", "not checked all", "nothing can be told apart")
}

// An unreadable policy file is unknown, not foreign: prove's "not checked" makes the exit
// 1, and so does doctor's. An unreadable agent under hats' prefix is only a line.
func TestDoctorUnreadablePolicyIsNotCheckedAndExitsOne(t *testing.T) {
	e := doctorEnv(t)
	e.writePolicy("<key>A</key>\n")
	os.Chmod(e.a.policyPath, 0)
	defer os.Chmod(e.a.policyPath, 0o600)
	if f, err := os.Open(e.a.policyPath); err == nil {
		f.Close()
		t.Skip("files are readable despite mode 0")
	}
	rc, out := doctorRun(t, e)
	if rc != 1 {
		t.Errorf("rc=%d, want 1\n%s", rc, out)
	}
	mustHave(t, "unreadable", out, "not checked policy", "cannot be read")
	mustNotHave(t, "unreadable", out, "not this installation's; described below")
}

func TestDoctorUnreadableAgentDoesNotChangeExit(t *testing.T) {
	e := doctorEnv(t)
	p := e.writeAgent(agentLabelPrefix+"u.plist", agentLabelPrefix+"u", "")
	os.Chmod(p, 0)
	defer os.Chmod(p, 0o600)
	if f, err := os.Open(p); err == nil {
		f.Close()
		t.Skip("files are readable despite mode 0")
	}
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Errorf("rc=%d, want 0\n%s", rc, out)
	}
	mustHave(t, "unreadable", seenSection(out), "not checked agents", "1 file(s) under hats' prefix that could not be read (")
	mustNotHave(t, "unreadable", out, agentLabelPrefix+"u")
}

// A named pipe at any path doctor would open is reported and never opened.
func TestDoctorNeverOpensANonRegularFile(t *testing.T) {
	for _, c := range []struct {
		name  string
		place func(e *env) string
		want  string
	}{
		{"policy", func(e *env) string { return e.a.policyPath }, "(it is a named pipe); not opened"},
		{"agent under the prefix", func(e *env) string {
			os.MkdirAll(e.a.agentsDir, 0o700)
			return filepath.Join(e.a.agentsDir, agentLabelPrefix+"p.plist")
		}, "not usable files (a link, folder, pipe or oversized); not opened"},
		{"agent not under the prefix", func(e *env) string {
			os.MkdirAll(e.a.agentsDir, 0o700)
			return filepath.Join(e.a.agentsDir, "org.example.q.plist")
		}, "1 other file(s)"},
		{"root marker", func(e *env) string { return e.markerPath("") }, "a marker path that is not a usable file (a link, folder, pipe or oversized); not opened in the profiles root"},
		{"hat marker", func(e *env) string { return e.markerPath("keep") }, "a marker path that is not a usable file (a link, folder, pipe or oversized); not opened in "},
		{"undeclared hat marker", func(e *env) string {
			os.Mkdir(filepath.Join(e.root, "hat-zz"), 0o700)
			return filepath.Join(e.root, "hat-zz", browser.ProfileMarkerName)
		}, "folder(s) under hats' prefix, not declared, with a marker path that is not a usable file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := doctorEnv(t)
			p := c.place(e)
			os.Remove(p)
			mkfifo(t, p)
			rc, out := doctorRun(t, e, p)
			wantRC := 0
			if c.name == "policy" {
				wantRC = 1 // prove fails a policy path that is not a regular file
			}
			if c.name == "undeclared hat marker" {
				wantRC = 1 // prove says "not checked" for it, and doctor repeats prove's lines
			}
			if c.name == "policy" || strings.Contains(c.name, "agent") || c.name == "undeclared hat marker" {
				if rc != wantRC {
					t.Errorf("rc=%d, want %d\n%s", rc, wantRC, out)
				}
			}
			mustHave(t, c.name, out, c.want)
		})
	}
}

// The read-only claim, by content of the new file: no call that can write or remove.
func TestDoctorSourceHasNoWritingCall(t *testing.T) {
	b, err := os.ReadFile("doctor.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{"os.Create", "WriteFile", "os.Remove", "RemoveAll", "os.Rename", "os.Mkdir", "MkdirAll", "os.Chmod", "os.Chtimes", "os.Symlink", "os.Link(", "O_WRONLY", "O_RDWR", "O_CREATE", "O_TRUNC", "O_APPEND", "os/exec", "exec.Command", "launchctl", "Truncate", "Unlink", "Mkfifo", "Chown", "chflags", "syscall.Open"} {
		if strings.Contains(src, bad) {
			t.Errorf("doctor.go contains %q", bad)
		}
	}
}

// Output wording never names another component: whatever the foreign files are called
// or contain, none of it appears (the marker text, the label, the file name, the key).
func TestDoctorNamesNoOneAtAll(t *testing.T) {
	e := doctorEnv(t)
	e.writePolicy("<!-- policy-owner: zqacme:q7 -->\n<key>zqkey</key>\n")
	e.writeAgent("com.zqacme.zqwidget.plist", "com.zqacme.zqwidget", "zqacme:q7")
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, out)
	}
	mustHave(t, "policy", out, "a policy file marked by another owner; 1 key(s)")
	mustNotHave(t, "names", out, "zqacme", "zqwidget", "zqkey")
}

// Other commands' output is unchanged by the doctor command's presence: same text as
// before for plan, status, prove (except the availability line pinned above).
func TestDoctorLeavesProveUnchanged(t *testing.T) {
	e := doctorEnv(t)
	_, p1, _ := e.run("prove", "--config", e.cfgPath)
	e.run("doctor", "--config", e.cfgPath)
	_, p2, _ := e.run("prove", "--config", e.cfgPath)
	if p1 != p2 || !strings.Contains(p1, "10 passed, 0 failed, 0 not checked") {
		t.Errorf("prove output changed:\n%s\n%s", p1, p2)
	}
}

// Past the bound doctor says it stopped looking.
func TestDoctorBoundsLargeFolders(t *testing.T) {
	e := doctorEnv(t)
	os.MkdirAll(e.a.agentsDir, 0o700)
	for i := 0; i < 2005; i++ {
		os.WriteFile(filepath.Join(e.a.agentsDir, fmt.Sprintf("o%05d.plist", i)), nil, 0o600)
	}
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	mustHave(t, "bound", out, "only the first 2000 entries were examined", "2000 other file(s)")
}

// An agent of this installation is counted, not listed as something foreign.
func TestDoctorOwnAgentIsNotListedAsForeign(t *testing.T) {
	e := doctorEnv(t)
	e.writeAgent(agentLabelPrefix+"d.plist", agentLabelPrefix+"d", "hats:"+testInstallationID)
	_, out := doctorRun(t, e)
	if n := strings.Count(seenSection(out), "seen        agents"); n != 1 {
		t.Errorf("%d agents lines, want 1 (the count only):\n%s", n, out)
	}
}
