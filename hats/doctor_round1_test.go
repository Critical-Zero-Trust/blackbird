package hats

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

// Doctor: nothing taken from a foreign thing is printed, text
// from disk is escaped, the exemption from the exit code is narrow, and every bound and
// guard has a test that fails when it is removed.

// runWithDeadline runs one command and fails the test when it does not return in time.
func runWithDeadline(t *testing.T, e *env, args ...string) (int, string) {
	t.Helper()
	type res struct {
		rc  int
		out string
	}
	ch := make(chan res, 1)
	go func() {
		rc, out, _ := e.run(args...)
		ch <- res{rc, out}
	}()
	select {
	case r := <-ch:
		return r.rc, r.out
	case <-time.After(10 * time.Second):
		t.Fatalf("%v did not return within 10 seconds", args)
		return 0, ""
	}
}

func TestSafeEscapesWhatTheTerminalWouldAct(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b[2Jb":        `a\u001b[2Jb`,
		"a\nb\tc  d":       "a b c d",
		"x\x00y":           `x\u0000y`,
		"x\xffy":           `x\xffy`,
		"x\u202ey":         `x\u202ey`,
		"\x07":             `\u0007`,
		"plain text, é ok": "plain text, é ok",
	} {
		if got := safe(in); got != want {
			t.Errorf("safe(%q) = %q, want %q", in, got, want)
		}
	}
}

// A machine holding foreign things of every kind, with made-up hostile values in every
// place text can come from: nothing of them reaches the output, no byte of control gets
// through, and no line can be forged (every line starts with one of the known openings).
func TestDoctorForeignThingsOfEveryKindAreNeverEchoed(t *testing.T) {
	e := doctorEnv(t)
	evilName := "zqevil\x1b]0;owned\x07\x1b[2J\npass        policy   forged"
	// policy: another owner, a key built to look like a doctor line, a control-byte key.
	e.writePolicy("<!-- policy-owner: zqacme:q7 -->\n<key>FORGED\x1b[2J\npass        policy forged</key>\n<true/>\n<key>zqkey</key>\n")
	// agents: under the prefix (hostile name, hostile label, hostile owner), and not under it.
	e.writeAgent(agentLabelPrefix+evilName+".plist", agentLabelPrefix+evilName, "zqacme:q7")
	e.writeAgent(agentLabelPrefix+"label.plist", "FORGED\x1b[2J\nFAIL        config", "zqacme:q7")
	e.writeAgent(agentLabelPrefix+"owner.plist", agentLabelPrefix+"owner", "zqbad\x1b[2Jvalue\nFORGED")
	e.writeAgent("com.zqacme.zqwidget\x1b[2J.plist", "com.zqacme.zqwidget", "zqacme:q7")
	// profiles root: hat- folders of every kind with hostile names and hostile marker content.
	for i, body := range []string{
		`{"tool":"hats-managed","version":2,"installation":"` + otherInstall + `","hat":"FORGED\x1b[2J"}`,
		`{"tool":"FORGED\u001b[2J\npass        policy"}`,
		`{"tool":"hats-managed","version":1,"hat":"FORGED"}`,
	} {
		dir := filepath.Join(e.root, fmt.Sprintf("hat-zqevil%d\x1b[2J\nFORGED", i))
		os.Mkdir(dir, 0o700)
		os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte(body), 0o600)
	}
	os.Symlink(e.base(), filepath.Join(e.root, "hat-zqlink\x1b[2J"))
	os.WriteFile(filepath.Join(e.root, "hat-zqfile\x1b[2J"), nil, 0o600)
	os.Mkdir(filepath.Join(e.root, "zqProfile\x1b[2J FORGED"), 0o700)

	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, out)
	}
	for _, c := range out {
		if c != '\n' && (c < 0x20 || c == 0x7f || c == 0x85 || c == 0x202e) {
			t.Fatalf("a control character %U reached the output:\n%q", c, out)
		}
	}
	mustNotHave(t, "echo", out, "zqacme", "FORGED", "zqwidget", "zqkey", "zqevil", "owned", "zqProfile", "forged", otherInstall, "zqlink", "zqfile", "zqbad", "zqvalue")
	openings := []string{"blackbird hats doctor: ", "this installation (", "pass ", "FAIL ", "not checked ", "seen ", "seen elsewhere", " passed", "0 passed", "the hats page and editing"}
	for _, l := range strings.Split(out, "\n") {
		if l == "" {
			continue
		}
		okLine := false
		for _, o := range openings {
			if strings.HasPrefix(l, o) || (o == " passed" && strings.Contains(l, " passed, ")) {
				okLine = true
			}
		}
		if !okLine {
			t.Errorf("a line that no check printed: %q", l)
		}
	}
	if n := strings.Count(out, "FAIL        config") + strings.Count(out, "pass        policy"); n != 0 {
		t.Errorf("forged check line present %d times", n)
	}
	// What is there is described, by kind and count.
	s := seenSection(out)
	mustHave(t, "seen", s,
		"a policy file marked by another owner; 2 key(s)",
		"1 file(s) under hats' prefix marked by another installation",
		"1 file(s) under hats' prefix whose label does not match the file name",
		"1 file(s) under hats' prefix with no owner marker",
		"1 other file(s) in",
		"1 folder(s) under hats' prefix, not declared, with a marker of another installation",
		"1 folder(s) under hats' prefix, not declared, with a marker file that blackbird hats did not write",
		"1 folder(s) under hats' prefix, not declared, with a marker of an older version",
		"1 link(s) under hats' prefix in the profiles root (never followed)",
		"1 entr(ies) under hats' prefix in the profiles root that are not folders",
		"1 other entr(ies) in the profiles root not under hats' prefix",
	)
}

// The own section is prove's, line for line, and carries the same escaping: a hostile
// folder name that prove quotes (an unreadable undeclared folder) does not forge a line.
func TestDoctorOwnSectionEscapesTextFromDisk(t *testing.T) {
	e := doctorEnv(t)
	dir := filepath.Join(e.root, "hat-x\x1b[2J\nFAIL        config")
	os.Mkdir(dir, 0o700)
	os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte("{}"), 0o600)
	os.Chmod(dir, 0)
	defer os.Chmod(dir, 0o700)
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("folders are readable despite mode 0")
	}
	_, out := doctorRun(t, e)
	for _, c := range out {
		if c != '\n' && c < 0x20 {
			t.Fatalf("a control character %U reached the output:\n%q", c, out)
		}
	}
	if strings.Count(out, "\nFAIL        config") != 0 {
		t.Errorf("a forged line:\n%q", out)
	}
	if !strings.Contains(out, `\u001b[2J`) {
		t.Errorf("the hostile name was not shown escaped (prove names it in its own line):\n%q", out)
	}
}

// doctor's exit equals prove's in every generated state, except the policy file being a
// readable regular file that is unmarked or marked by another owner.
func TestDoctorExitEqualsProveExceptForeignReadablePolicy(t *testing.T) {
	type pstate struct {
		name   string
		exempt bool // prove 1, doctor as if the file were absent
		setup  func(t *testing.T, e *env)
	}
	own := "<!-- policy-owner: hats:" + testInstallationID + " -->\n"
	states := []pstate{
		{"absent", false, func(t *testing.T, e *env) {}},
		{"own", false, func(t *testing.T, e *env) { e.writePolicy(own + "<key>A</key>\n<true/>\n") }},
		{"own with the destroying keys", false, func(t *testing.T, e *env) {
			e.writePolicy(own + "<key>ForceEphemeralProfiles</key>\n<true/>\n<key>ClearBrowsingDataOnExitList</key>\n<array/>\n")
		}},
		{"another owner", true, func(t *testing.T, e *env) { e.writePolicy("<!-- policy-owner: zqacme:q7 -->\n<key>A</key>\n") }},
		{"another installation of hats", true, func(t *testing.T, e *env) { e.writePolicy("<!-- policy-owner: hats:" + otherInstall + " -->\n") }},
		{"unmarked", true, func(t *testing.T, e *env) { e.writePolicy("<key>A</key>\n<true/>\n") }},
		{"malformed marker", false, func(t *testing.T, e *env) {
			e.writePolicy("<!-- policy-owner: a -->\n<!-- policy-owner: b -->\n")
		}},
		{"link to a file with this installation's marker", false, func(t *testing.T, e *env) {
			tgt := filepath.Join(e.base(), "t.plist")
			os.WriteFile(tgt, []byte(policyHead+own+policyTail), 0o600)
			os.Symlink(tgt, e.a.policyPath)
		}},
		{"dangling link", false, func(t *testing.T, e *env) { os.Symlink(filepath.Join(e.base(), "nowhere"), e.a.policyPath) }},
		{"folder", false, func(t *testing.T, e *env) { os.Mkdir(e.a.policyPath, 0o700) }},
		{"named pipe", false, func(t *testing.T, e *env) { mkfifo(t, e.a.policyPath) }},
		{"larger than the bound", false, func(t *testing.T, e *env) {
			os.WriteFile(e.a.policyPath, []byte(strings.Repeat("x", 1<<20+1)), 0o600)
		}},
		{"unreadable", false, func(t *testing.T, e *env) {
			e.writePolicy(own)
			os.Chmod(e.a.policyPath, 0)
			t.Cleanup(func() { os.Chmod(e.a.policyPath, 0o600) })
			if f, err := os.Open(e.a.policyPath); err == nil {
				f.Close()
				t.Skip("files are readable despite mode 0")
			}
		}},
	}
	type ctx struct {
		name  string
		setup func(t *testing.T, e *env)
	}
	ctxs := []ctx{
		{"applied", func(t *testing.T, e *env) {}},
		{"not applied", func(t *testing.T, e *env) { os.RemoveAll(e.root) }},
		{"a declared hat's marker is another installation's", func(t *testing.T, e *env) {
			e.rewrite(e.markerPath("keep"), func(s string) string { return strings.Replace(s, testInstallationID, otherInstall, 1) })
		}},
		{"foreign agents of every kind", func(t *testing.T, e *env) {
			e.writeAgent(agentLabelPrefix+"a.plist", agentLabelPrefix+"a", "zqacme:q7")
			e.writeAgent("org.example.q.plist", "org.example.q", "")
			p := e.writeAgent(agentLabelPrefix+"u.plist", agentLabelPrefix+"u", "")
			os.Chmod(p, 0)
			t.Cleanup(func() { os.Chmod(p, 0o600) })
			mkfifo(t, filepath.Join(e.a.agentsDir, agentLabelPrefix+"p.plist"))
		}},
		{"launch agents folder is a link", func(t *testing.T, e *env) {
			os.MkdirAll(filepath.Dir(e.a.agentsDir), 0o700)
			os.Symlink(e.base(), e.a.agentsDir)
		}},
		{"not macOS", func(t *testing.T, e *env) { e.a.goos = "linux" }},
	}
	for _, c := range ctxs {
		for _, st := range states {
			t.Run(c.name+"/"+st.name, func(t *testing.T) {
				e := doctorEnv(t)
				c.setup(t, e)
				st.setup(t, e)
				prc, pout := runWithDeadline(t, e, "prove", "--config", e.cfgPath)
				drc, dout := doctorWithDeadline(t, e)
				want := prc
				if st.exempt && e.a.goos != "linux" {
					// What prove says when the policy file is not there.
					os.Remove(e.a.policyPath)
					want, _ = runWithDeadline(t, e, "prove", "--config", e.cfgPath)
				}
				if drc != want {
					t.Errorf("doctor rc=%d, prove rc=%d, expected %d\nprove:\n%s\ndoctor:\n%s", drc, prc, want, pout, dout)
				}
				if !st.exempt && drc != prc {
					t.Errorf("a state outside the exemption differs: doctor %d, prove %d", drc, prc)
				}
			})
		}
	}
}

// The exemption is real: a foreign readable policy on an otherwise healthy installation
// makes prove 1 and doctor 0; the same file as a link, folder, pipe, oversized or
// unreadable path makes both 1.
func TestDoctorExemptionIsNarrow(t *testing.T) {
	e := doctorEnv(t)
	e.writePolicy("<key>A</key>\n")
	if rc, _, _ := e.run("prove", "--config", e.cfgPath); rc != 1 {
		t.Fatalf("prove rc=%d, want 1", rc)
	}
	if rc, out := doctorRun(t, e); rc != 0 {
		t.Fatalf("doctor rc=%d, want 0\n%s", rc, out)
	}
	for name, setup := range map[string]func(e *env){
		"link":      func(e *env) { os.Remove(e.a.policyPath); os.Symlink(e.base(), e.a.policyPath) },
		"folder":    func(e *env) { os.Remove(e.a.policyPath); os.Mkdir(e.a.policyPath, 0o700) },
		"oversized": func(e *env) { os.WriteFile(e.a.policyPath, []byte(strings.Repeat("x", 1<<20+1)), 0o600) },
	} {
		setup(e)
		if rc, out := doctorRun(t, e); rc != 1 {
			t.Errorf("%s: doctor rc=%d, want 1\n%s", name, rc, out)
		}
	}
}

// The summary counts only what is not this installation's; with nothing foreign it says so.
func TestDoctorSummaryCountsOnlyForeignThings(t *testing.T) {
	e := doctorEnv(t)
	own := "<!-- policy-owner: hats:" + testInstallationID + " -->\n"
	e.writePolicy(own + "<key>A</key>\n")
	e.writeAgent(agentLabelPrefix+"d.plist", agentLabelPrefix+"d", "hats:"+testInstallationID)
	_, out := doctorRun(t, e)
	mustHave(t, "own only", out, "10 passed, 0 failed, 0 not checked; no other item(s) seen")

	e = doctorEnv(t)
	e.writePolicy("<key>A</key>\n")
	e.writeAgent(agentLabelPrefix+"a.plist", agentLabelPrefix+"a", "zqacme:1")
	e.writeAgent(agentLabelPrefix+"b.plist", agentLabelPrefix+"b", "zqacme:2")
	e.writeAgent("org.example.one.plist", "org.example.one", "")
	e.writeAgent("org.example.two.plist", "org.example.two", "")
	os.Mkdir(filepath.Join(e.root, "Default"), 0o700)
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	// 1 policy + 2 agents under the prefix + 2 other files + 1 other folder in the root
	mustHave(t, "foreign", out, "; 6 other item(s) seen")
}

// Negative control for each bound.
func TestDoctorBoundsProfilesRootAndAgentLines(t *testing.T) {
	e := doctorEnv(t)
	for i := 0; i < 2005; i++ {
		os.Mkdir(filepath.Join(e.root, fmt.Sprintf("d%05d", i)), 0o700)
	}
	rc, out := doctorRun(t, e)
	if rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	mustHave(t, "root bound", out, "other entr(ies) in the profiles root", "only the first 2000 entries were examined")

	// 300 agents under the prefix make one line, not 300.
	e = doctorEnv(t)
	for i := 0; i < 300; i++ {
		e.writeAgent(fmt.Sprintf("%sn%03d.plist", agentLabelPrefix, i), fmt.Sprintf("%sn%03d", agentLabelPrefix, i), "zqacme:1")
	}
	_, out = doctorRun(t, e)
	mustHave(t, "agent lines", out, "300 file(s) under hats' prefix marked by another installation")
	if n := strings.Count(out, "\n"); n > 40 {
		t.Errorf("%d lines of output for one kind of agent", n)
	}
}

// A marker over its size bound is reported and never read, even when what it says would
// be reported otherwise.
func TestDoctorMarkerSizeBound(t *testing.T) {
	e := doctorEnv(t)
	dir := filepath.Join(e.root, "hat-big")
	os.Mkdir(dir, 0o700)
	big := `{"tool":"hats-managed","version":2,"installation":"` + otherInstall + `","pad":"` + strings.Repeat("x", 4096) + `"}`
	os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), []byte(big), 0o600)
	_, out := doctorRun(t, e)
	mustHave(t, "oversized marker", out, "1 folder(s) under hats' prefix, not declared, with a marker path that is not a usable file")
	mustNotHave(t, "oversized marker", out, "a marker of another installation")
}

// An owner value outside the restricted characters is no owner marker at all.
func TestDoctorAgentOwnerValueIsRestricted(t *testing.T) {
	e := doctorEnv(t)
	e.writeAgent(agentLabelPrefix+"o.plist", agentLabelPrefix+"o", "zqbad\x1b[2Jvalue")
	e.writeAgent(agentLabelPrefix+"s.plist", agentLabelPrefix+"s", "has space")
	_, out := doctorRun(t, e)
	mustHave(t, "owner", out, "2 file(s) under hats' prefix with no owner marker")
	mustNotHave(t, "owner", out, "marked by another installation")
}

// readSmall opens nothing that is not a regular file and nothing over the bound.
type fakeInfo struct {
	mode fs.FileMode
	size int64
}

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func TestReadSmallOpensOnlyRegularFilesWithinTheBound(t *testing.T) {
	for _, c := range []struct {
		name string
		info fakeInfo
		kind string
	}{
		{"named pipe", fakeInfo{mode: os.ModeNamedPipe | 0o600}, "a named pipe"},
		{"device", fakeInfo{mode: os.ModeDevice | 0o600}, "a device"},
		{"socket", fakeInfo{mode: os.ModeSocket | 0o600}, "a socket"},
		{"link", fakeInfo{mode: os.ModeSymlink | 0o777}, "a symbolic link"},
		{"folder", fakeInfo{mode: os.ModeDir | 0o700}, "a folder"},
		{"over the bound", fakeInfo{mode: 0o600, size: 11}, "larger than 10 bytes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, kind, err := readSmall(func() (fs.FileInfo, error) { return c.info, nil },
				func(int) (*os.File, error) { t.Fatalf("opened a %s", c.name); return nil, nil }, 10)
			if err != nil || kind != c.kind {
				t.Errorf("kind=%q err=%v, want %q", kind, err, c.kind)
			}
		})
	}
}

// A folder is asked for at most the bound plus one entry, never to its end.
type fakeDir struct{ asked []int }

func (f *fakeDir) ReadDir(n int) ([]fs.DirEntry, error) {
	f.asked = append(f.asked, n)
	if n < 0 || n > 5000 {
		n = 5000
	}
	var out []fs.DirEntry
	for i := 0; i < n; i++ {
		out = append(out, fakeEntry(fmt.Sprintf("e%05d", i)))
	}
	return out, nil
}

type fakeEntry string

func (f fakeEntry) Name() string               { return string(f) }
func (f fakeEntry) IsDir() bool                { return false }
func (f fakeEntry) Type() fs.FileMode          { return 0 }
func (f fakeEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

func TestFirstEntriesNeverReadsAFolderToItsEnd(t *testing.T) {
	d := &fakeDir{}
	ents, more, err := firstEntries(d)
	if err != nil || !more || len(ents) != maxSeenEntries {
		t.Fatalf("ents=%d more=%v err=%v", len(ents), more, err)
	}
	if len(d.asked) != 1 || d.asked[0] != maxSeenEntries+1 {
		t.Errorf("ReadDir asked for %v, want one request for %d", d.asked, maxSeenEntries+1)
	}
}
