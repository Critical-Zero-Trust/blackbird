package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDriver stands in for the program and the browser. It behaves as a browser page would: it
// asks the page server for the page, keeps a cookie and a local storage item per profile folder,
// and posts what it finds back to the server, as the page's script does.
type fakeDriver struct {
	t       *testing.T
	workdir string

	leak        bool // every folder shares one state: a browser that ignores the folder
	silent      bool // the page never reports
	directBlind bool // a browser started directly sees an empty state, whatever the folder
	noPurge     bool // a throwaway hat is not emptied at launch
	sharedFold  bool // both durable hats are started on one folder

	removeTakesNeighbour bool // remove also deletes the other durable hat's folder
	uninstallKeepsEmpty  bool // uninstall leaves the empty folder and marker that apply made
	uninstallTakesData   bool // uninstall deletes a folder that holds data
	purgeTakesForeign    bool // the throwaway purge deletes the foreign file

	mu      sync.Mutex
	state   map[string]*fstate
	running map[string]bool
	dirs    map[string]bool
	files   map[string]string
}

type fstate struct{ cookie, store string }

func newFake(t *testing.T) *fakeDriver {
	return &fakeDriver{t: t, workdir: "/work", state: map[string]*fstate{}, running: map[string]bool{}, dirs: map[string]bool{}, files: map[string]string{}}
}

func (f *fakeDriver) key(folder string) string {
	if f.leak {
		return "shared"
	}
	return folder
}

func (f *fakeDriver) Prepare() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range []string{"a", "b", "t", "u"} {
		d := f.HatFolder(h)
		f.dirs[d] = true
		f.files[d+"/.hats-profile.json"] = "marker"
	}
	return nil
}
func (f *fakeDriver) ProfilesRoot() string { return f.workdir + "/profiles" }
func (f *fakeDriver) HatFolder(hat string) string {
	if f.sharedFold && hat == "b" {
		hat = "a"
	}
	return f.workdir + "/profiles/hat-" + hat
}
func (f *fakeDriver) Environment() Env {
	return Env{OSVersion: "26.0", Browser: "Fake Browser", BrowserVersion: "1.2.3.4"}
}
func (f *fakeDriver) QuitAll() {}

func (f *fakeDriver) Launch(hat, u string) error {
	folder := f.HatFolder(hat)
	f.mu.Lock()
	f.dirs[folder] = true
	if hat == "t" && !f.running[folder] && !f.noPurge {
		delete(f.state, f.key(folder))
		if f.purgeTakesForeign {
			for p := range f.files {
				if !strings.HasSuffix(p, "marker.json") && !strings.HasSuffix(p, ".hats-profile.json") {
					delete(f.files, p)
				}
			}
		}
	}
	f.running[folder] = true
	f.mu.Unlock()
	f.page(f.key(folder), u)
	return nil
}

func (f *fakeDriver) LaunchDirect(folder, u string) error {
	f.mu.Lock()
	f.running[folder] = true
	f.mu.Unlock()
	k := f.key(folder)
	if f.directBlind {
		k = "blind-" + folder
	}
	f.page(k, u)
	return nil
}

func (f *fakeDriver) Running() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []string
	for k, v := range f.running {
		if v {
			res = append(res, k)
		}
	}
	sort.Strings(res)
	return res, nil
}

func (f *fakeDriver) Quit(folder string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, folder)
	return nil
}

func (f *fakeDriver) HasContent(folder string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.state[f.key(folder)]
	return st != nil && (st.cookie != "" || st.store != "")
}

func (f *fakeDriver) dropFolder(folder string) {
	delete(f.state, f.key(folder))
	delete(f.dirs, folder)
	delete(f.files, folder+"/.hats-profile.json")
}

func (f *fakeDriver) Remove(hat string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running[f.HatFolder(hat)] {
		return errors.New("a browser is running")
	}
	f.dropFolder(f.HatFolder(hat))
	if f.removeTakesNeighbour {
		f.dropFolder(f.workdir + "/profiles/hat-b")
	}
	return nil
}

func (f *fakeDriver) Uninstall() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range []string{"a", "b", "t", "u"} {
		d := f.workdir + "/profiles/hat-" + h
		st := f.state[f.key(d)]
		has := st != nil && (st.cookie != "" || st.store != "")
		if (!has && !f.uninstallKeepsEmpty) || (has && f.uninstallTakesData) {
			f.dropFolder(d)
		}
	}
	return nil
}

func (f *fakeDriver) WriteForeign(name, content string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.ProfilesRoot() + "/" + name
	f.files[p] = content
	return p, nil
}

func (f *fakeDriver) ReadFile(path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.files[path]
	return c, ok
}

func (f *fakeDriver) Exists(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[path]
	return ok || f.dirs[path]
}

func (f *fakeDriver) RemoveAll(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropFolder(path)
	return nil
}

func (f *fakeDriver) EmptyCopy(src, dst string) error { return nil }

var dataAttr = regexp.MustCompile(`data-(mode|step|nonce|v)="([^"]*)"`)

// page does what the browser and the page's script do for one address.
func (f *fakeDriver) page(key, u string) {
	f.t.Helper()
	pu, err := url.Parse(u)
	if err != nil {
		f.t.Fatal(err)
	}
	resp, err := http.Get(u)
	if err != nil {
		f.t.Errorf("fake browser: %v", err)
		return
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		f.t.Errorf("fake browser: %s answered %d", pu.Path, resp.StatusCode)
		return
	}
	attrs := map[string]string{}
	for _, m := range dataAttr.FindAllStringSubmatch(string(body), -1) {
		attrs[m[1]] = m[2]
	}
	f.mu.Lock()
	st := f.state[key]
	if st == nil {
		st = &fstate{}
		f.state[key] = st
	}
	if attrs["mode"] == "set" {
		for _, c := range resp.Cookies() {
			if c.Name == "proofv" && c.MaxAge > 0 {
				st.cookie = c.Value
			}
		}
		st.store = attrs["v"]
	}
	rep := map[string]string{"step": attrs["step"], "nonce": attrs["nonce"], "cookie": st.cookie, "store": st.store}
	f.mu.Unlock()
	if f.silent {
		return
	}
	b, _ := json.Marshal(rep)
	r2, err := http.Post(pu.Scheme+"://"+pu.Host+"/report", "application/json", bytes.NewReader(b))
	if err != nil {
		f.t.Errorf("fake browser: report: %v", err)
		return
	}
	r2.Body.Close()
}

func testSettings() settings {
	return settings{Version: "test", Runner: "user", Timeout: 2 * time.Second, Workdir: "/work"}
}

func testEnv(d Driver) Environment { return environment(d, "user", "en_US", "UTC") }

func byID(ev []Evidence) map[string]Evidence {
	m := map[string]Evidence{}
	for _, e := range ev {
		m[e.PropertyID] = e
	}
	return m
}

func TestGoodCaseIsProven(t *testing.T) {
	f := newFake(t)
	ev, err := runScenario(f, testSettings(), testEnv(f))
	if err != nil {
		t.Fatal(err)
	}
	if len(ev) != 4 {
		t.Fatalf("want four properties, got %d", len(ev))
	}
	for _, e := range ev {
		if e.Result != resPass || e.Control.Result != ctlFailed || e.Verdict != verdProven {
			t.Errorf("%s: result %s, control %s, verdict %s, detail %v", e.PropertyID, e.Result, e.Control.Result, e.Verdict, e.Detail)
		}
		if err := validateEvidence(e); err != nil {
			t.Errorf("evidence is not valid: %v", err)
		}
	}
}

func TestSharedStateFailsTheProperties(t *testing.T) {
	f := newFake(t)
	f.leak = true
	ev, err := runScenario(f, testSettings(), testEnv(f))
	if err != nil {
		t.Fatal(err)
	}
	m := byID(ev)
	if e := m[idShare]; e.Result != resFail || e.Verdict != verdNot {
		t.Errorf("a browser that shares state: share property is %s/%s", e.Result, e.Verdict)
	}
}

func TestOneFolderForTwoHatsFailsTheFolderProperty(t *testing.T) {
	f := newFake(t)
	f.sharedFold = true
	ev, err := runScenario(f, testSettings(), testEnv(f))
	if err != nil {
		t.Fatal(err)
	}
	e := byID(ev)[idOwn]
	if e.Result == resPass || e.Verdict != verdNot {
		t.Errorf("two hats on one folder: %s/%s, detail %v", e.Result, e.Verdict, e.Detail)
	}
}

func TestFaultsInRemoveUninstallAndPurgeFailTheFolderProperty(t *testing.T) {
	for name, set := range map[string]func(*fakeDriver){
		"remove takes the neighbour":    func(f *fakeDriver) { f.removeTakesNeighbour = true },
		"uninstall leaves empty folder": func(f *fakeDriver) { f.uninstallKeepsEmpty = true },
		"uninstall takes data":          func(f *fakeDriver) { f.uninstallTakesData = true },
		"purge takes the foreign file":  func(f *fakeDriver) { f.purgeTakesForeign = true },
	} {
		f := newFake(t)
		set(f)
		ev, err := runScenario(f, testSettings(), testEnv(f))
		if err != nil {
			t.Fatal(err)
		}
		if e := byID(ev)[idOwn]; e.Result != resFail || e.Verdict != verdNot {
			t.Errorf("%s: %s/%s, detail %v", name, e.Result, e.Verdict, e.Detail)
		}
	}
}

func TestThrowawayThatIsNotEmptiedFails(t *testing.T) {
	f := newFake(t)
	f.noPurge = true
	ev, _ := runScenario(f, testSettings(), testEnv(f))
	if e := byID(ev)[idGone]; e.Result != resFail || e.Verdict != verdNot {
		t.Errorf("a throwaway that is not emptied: %s/%s", e.Result, e.Verdict)
	}
}

func TestControlThatDoesNotFailLeavesAPropertyUnproven(t *testing.T) {
	f := newFake(t)
	f.directBlind = true // a browser started directly never sees the data: the broken setups break nothing
	ev, err := runScenario(f, testSettings(), testEnv(f))
	if err != nil {
		t.Fatal(err)
	}
	m := byID(ev)
	for _, id := range []string{idShare, idGone} {
		e := m[id]
		if e.Result != resPass || e.Control.Result != ctlDidNot || e.Verdict != verdNot {
			t.Errorf("%s: result %s, control %s, verdict %s; want pass, did-not-fail, unproven", id, e.Result, e.Control.Result, e.Verdict)
		}
	}
	if e := m[idKept]; e.Verdict != verdProven {
		t.Errorf("the durable property stays proven, its control is an emptied copy: %s/%s", e.Control.Result, e.Verdict)
	}
}

func TestSilentPageIsAnError(t *testing.T) {
	f := newFake(t)
	f.silent = true
	s := testSettings()
	s.Timeout = 150 * time.Millisecond
	ev, err := runScenario(f, s, testEnv(f))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ev {
		if e.Result != resError || e.Verdict != verdNot {
			t.Errorf("%s: a page that never reports gave %s/%s, want error/unproven", e.PropertyID, e.Result, e.Verdict)
		}
		if e.Control.Result == ctlFailed {
			t.Errorf("%s: a control cannot have failed as expected when no page reported", e.PropertyID)
		}
	}
}

func TestJudges(t *testing.T) {
	v := "abc"
	set := Seen{true, v, v}
	empty := Seen{true, "", ""}
	has := Seen{true, v, v}
	silent := Seen{}
	cases := []struct {
		name string
		got  outcome
		want string
	}{
		{"share good", judgeShare(set, empty, has, v), resPass},
		{"share leaked", judgeShare(set, has, has, v), resFail},
		{"share only cookie leaked", judgeShare(set, Seen{true, v, ""}, has, v), resFail},
		{"share own hat lost it", judgeShare(set, empty, empty, v), resFail},
		{"share silent", judgeShare(set, silent, has, v), resError},
		{"share set not stored", judgeShare(Seen{true, "", v}, empty, has, v), resError},
		{"gone good", judgeGone(set, empty, v), resPass},
		{"gone left over", judgeGone(set, Seen{true, "", v}, v), resFail},
		{"gone silent", judgeGone(set, silent, v), resError},
		{"kept good", judgeKept(set, has, v), resPass},
		{"kept lost", judgeKept(set, empty, v), resFail},
		{"kept half", judgeKept(set, Seen{true, v, ""}, v), resFail},
		{"kept silent", judgeKept(set, silent, v), resError},
	}
	for _, c := range cases {
		if c.got.Result != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, c.got.Result, c.got.Note, c.want)
		}
	}
}

func TestFolderJudge(t *testing.T) {
	good := FolderRecord{Found: true, Done: true, Root: "/w/p", A: "/w/p/hat-a", B: "/w/p/hat-b", T: "/w/p/hat-t", AHolds: true, BHolds: true,
		UMade: true, ForeignAfterPurge: true, RemoveDone: true, AGone: true, BAfterRemove: true, ForeignAfterRemove: true,
		UninstallDone: true, UGone: true, BAfterUninstall: true, ForeignAfterUninstall: true}
	cases := []struct {
		name string
		mod  func(*FolderRecord)
		want string
	}{
		{"good", func(r *FolderRecord) {}, resPass},
		{"one folder", func(r *FolderRecord) { r.B = r.A }, resFail},
		{"nested", func(r *FolderRecord) { r.B = r.A + "/inner" }, resFail},
		{"nested the other way", func(r *FolderRecord) { r.A = r.B + "/inner" }, resFail},
		{"outside the root", func(r *FolderRecord) { r.T = "/elsewhere/hat-t" }, resFail},
		{"throwaway on a durable folder", func(r *FolderRecord) { r.T = r.A }, resFail},
		{"a durable folder lost its state", func(r *FolderRecord) { r.BHolds = false }, resFail},
		{"not found", func(r *FolderRecord) { r.Found = false }, resError},
		{"a page did not report", func(r *FolderRecord) { r.Done = false }, resError},
		{"missing folder", func(r *FolderRecord) { r.T = "" }, resError},
		{"purge changed the foreign file", func(r *FolderRecord) { r.ForeignAfterPurge = false }, resFail},
		{"remove did not run", func(r *FolderRecord) { r.RemoveDone = false }, resError},
		{"uninstall did not run", func(r *FolderRecord) { r.UninstallDone = false }, resError},
		{"apply made no folder for the unused hat", func(r *FolderRecord) { r.UMade = false }, resFail},
		{"remove left the folder", func(r *FolderRecord) { r.AGone = false }, resFail},
		{"remove took the neighbour's data", func(r *FolderRecord) { r.BAfterRemove = false }, resFail},
		{"remove took the foreign file", func(r *FolderRecord) { r.ForeignAfterRemove = false }, resFail},
		{"uninstall left apply's empty folder", func(r *FolderRecord) { r.UGone = false }, resFail},
		{"uninstall took the durable data", func(r *FolderRecord) { r.BAfterUninstall = false }, resFail},
		{"uninstall took the foreign file", func(r *FolderRecord) { r.ForeignAfterUninstall = false }, resFail},
	}
	for _, c := range cases {
		r := good
		c.mod(&r)
		if got := judgeFolders(r); got.Result != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, got.Result, got.Note, c.want)
		}
	}
	if inside("/a/b", "/a/bc") {
		t.Error("/a/bc is not inside /a/b")
	}
}

func TestVerdictDerivation(t *testing.T) {
	for _, c := range []struct{ result, control, want string }{
		{resPass, ctlFailed, verdProven},
		{resPass, ctlDidNot, verdNot},
		{resPass, ctlNotRun, verdNot},
		{resPass, "not-applicable", verdNot},
		{resFail, ctlFailed, verdNot},
		{resError, ctlFailed, verdNot},
	} {
		if got := verdictOf(c.result, c.control); got != c.want {
			t.Errorf("verdictOf(%s, %s) = %s, want %s", c.result, c.control, got, c.want)
		}
	}
	if controlResult(outcome{resFail, ""}) != ctlFailed || controlResult(outcome{resPass, ""}) != ctlDidNot || controlResult(outcome{resError, ""}) != ctlNotRun {
		t.Error("controlResult maps the judge's answers wrongly")
	}
}

func TestValidateEvidenceRefusesWhatIsWrong(t *testing.T) {
	f := newFake(t)
	ev, _ := runScenario(f, testSettings(), testEnv(f))
	good := ev[0]
	if err := validateEvidence(good); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Evidence){
		func(e *Evidence) { e.SchemaVersion = 2 },
		func(e *Evidence) { e.Result = "maybe" },
		func(e *Evidence) { e.Verdict = verdNot },
		func(e *Evidence) { e.Control.Result = "unknown" },
		func(e *Evidence) { e.Environment.Runner = "laptop" },
		func(e *Evidence) { e.StartedAt = "yesterday" },
		func(e *Evidence) { e.Detail = []string{"see some/path/file"} },
		func(e *Evidence) { e.Environment.Browser = "" },
		func(e *Evidence) { e.Detail = nil },
	}
	for i, mod := range bad {
		e := good
		mod(&e)
		if validateEvidence(e) == nil {
			t.Errorf("case %d: a wrong evidence file was accepted", i)
		}
	}
}

func TestEvidenceFilesAreWritten(t *testing.T) {
	f := newFake(t)
	ev, _ := runScenario(f, testSettings(), testEnv(f))
	dir := t.TempDir()
	if err := writeEvidence(dir, ev); err != nil {
		t.Fatal(err)
	}
	for _, e := range ev {
		b, err := os.ReadFile(filepath.Join(dir, e.PropertyID+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var back Evidence
		if err := json.Unmarshal(b, &back); err != nil || back.PropertyID != e.PropertyID || back.Verdict != verdProven {
			t.Errorf("%s: written file does not read back: %v", e.PropertyID, err)
		}
	}
	h, _ := filepath.Glob(filepath.Join(dir, "history", "*.json"))
	if len(h) != 4 {
		t.Errorf("want four history files, got %d", len(h))
	}
}

func TestRunRefusesAWorkFolderThatIsNotEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := run([]string{"--blackbird", prog, "--browser", prog, "--out", t.TempDir(), "--workdir", dir}, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "not empty") {
		t.Errorf("exit %d, stderr %q; want 2 and a refusal", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err != nil {
		t.Error("the refused folder's content was touched")
	}
}

func TestRunNeedsOutAndWorkdir(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if code := run([]string{"--runner", "laptop", "--out", "x", "--workdir", "y"}, &out, &errb); code != 2 {
		t.Errorf("exit %d for a bad runner, want 2", code)
	}
}

func TestProcessTableParsing(t *testing.T) {
	ps := ` 101 /Applications/Chrome.app/Contents/MacOS/Chrome --user-data-dir=/w/profiles/hat-a --no-first-run --disable-sync http://x/
 102 /Applications/Chrome.app/Contents/MacOS/Chrome Helper --type=renderer --user-data-dir=/w/profiles/hat-a --lang=en
 103 /usr/bin/other --nothing
 104 /Applications/Chrome.app/Contents/MacOS/Chrome --user-data-dir=/w/profiles/hat-b
junk`
	procs := parsePS(ps)
	if len(procs) != 4 {
		t.Fatalf("want 4 processes, got %d", len(procs))
	}
	if d := userDataDir(procs[0].Cmd); d != "/w/profiles/hat-a" {
		t.Errorf("folder %q", d)
	}
	if d := userDataDir(procs[3].Cmd); d != "/w/profiles/hat-b" {
		t.Errorf("folder at the end of the line %q", d)
	}
	if !isMainProcess(procs[0].Cmd) || isMainProcess(procs[1].Cmd) {
		t.Error("main process and helper not told apart")
	}
	d := &realDriver{workdir: "/w", procs: func() ([]procInfo, error) { return procs, nil }}
	got, _ := d.Running()
	if strings.Join(got, ",") != "/w/profiles/hat-a,/w/profiles/hat-b" {
		t.Errorf("running folders %v", got)
	}
	// the exact folder: a folder that only starts like hat-a does not match
	on, _ := d.onFolder("/w/profiles/hat")
	if len(on) != 0 {
		t.Error("a folder that is only a prefix matched")
	}
	on, _ = d.onFolder("/w/profiles/hat-a")
	if len(on) != 2 {
		t.Errorf("want the main process and its helper, got %d", len(on))
	}
}

func TestNewFolder(t *testing.T) {
	if f, ok := newFolder([]string{"a"}, []string{"a", "b"}); !ok || f != "b" {
		t.Errorf("got %q %v", f, ok)
	}
	if _, ok := newFolder([]string{"a"}, []string{"a"}); ok {
		t.Error("no new folder was accepted")
	}
	if _, ok := newFolder(nil, []string{"a", "b"}); ok {
		t.Error("two new folders were accepted")
	}
}

func TestPagesRefuseAWrongNonce(t *testing.T) {
	p, err := startPages()
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	u := p.add("x", "check", "")
	resp, err := http.Get(strings.Replace(u, "n="+p.nonce, "n=wrong", 1))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a wrong nonce got %d", resp.StatusCode)
	}
	b, _ := json.Marshal(map[string]string{"step": "x", "nonce": "wrong", "cookie": "c", "store": "s"})
	r2, err := http.Post(p.base+"/report", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusForbidden {
		t.Errorf("a report with a wrong nonce got %d", r2.StatusCode)
	}
	if got := p.wait("x", 100*time.Millisecond); got.Reported {
		t.Error("a report with a wrong nonce was taken")
	}
	if !strings.HasPrefix(p.base, "http://127.0.0.1:") {
		t.Errorf("pages are served on %s, not the loopback address", p.base)
	}
}

// The first sentence of the README's "Property proven" section is the property string of the
// folder property, word for word.
func TestOwnPropertyIsTheReadmeSentence(t *testing.T) {
	for _, rel := range []string{"../README.md", "../../README.md"} {
		b, err := os.ReadFile(rel)
		if err != nil {
			continue
		}
		text := string(b)
		i := strings.Index(text, "## Property proven")
		if i < 0 {
			continue
		}
		para := strings.TrimSpace(text[i+len("## Property proven"):])
		first := strings.SplitN(para, "\n", 2)[0]
		if !strings.HasPrefix(first, textOwn) {
			t.Fatalf("the README's first sentence of Property proven is not the property string:\n%s\n%s", first, textOwn)
		}
		return
	}
	t.Fatal("no README with a Property proven section found")
}
