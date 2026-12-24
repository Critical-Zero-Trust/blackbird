package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Property ids and the claims they test. The text of propOwn is the first sentence of the
// "Property proven" section of the README, word for word; a test compares them.
const (
	idShare = "hats-share-no-state"
	idGone  = "throwaway-leaves-nothing"
	idKept  = "durable-keeps-its-data"
	idOwn   = "hats-delete-only-their-own"

	textShare = "A cookie and a local storage item set in one hat are not seen in another hat, and are seen again in the hat that set them."
	textGone  = "A throwaway hat's cookie and local storage item are gone when that hat is launched again."
	textKept  = "A durable hat's cookie and local storage item are still there when that hat is launched again."
	textOwn   = "Two hats run side by side without sharing a profile folder, and hats deletes only a throwaway hat's own folder, the markers and empty folders `blackbird hats apply` made, and one hat's folder when you run `blackbird hats remove` on it."
)

const (
	resPass  = "pass"
	resFail  = "fail"
	resError = "error"

	ctlFailed  = "failed-as-expected"
	ctlDidNot  = "did-not-fail"
	ctlNotRun  = "not-run"
	verdProven = "proven"
	verdNot    = "unproven"
)

// Seen is what a page reported: whether it reported at all, and the values it found.
type Seen struct {
	Reported bool
	Cookie   string
	Store    string
}

// outcome is a judge's answer: pass, fail or error, and a plain note.
type outcome struct {
	Result string
	Note   string
}

func errOut(note string) outcome  { return outcome{resError, note} }
func failOut(note string) outcome { return outcome{resFail, note} }
func passOut(note string) outcome { return outcome{resPass, note} }

// setTook says whether a set page stored the value in both places.
func setTook(set Seen, v string) bool {
	return set.Reported && set.Cookie == v && set.Store == v
}

// judgeShare: the hat that set the value sees it, the other hat sees nothing. The same function
// judges the test and its control.
func judgeShare(set, other, same Seen, v string) outcome {
	if !setTook(set, v) {
		return errOut("the page that sets the value did not report that it was stored")
	}
	if !other.Reported || !same.Reported {
		return errOut("a check page did not report")
	}
	if other.Cookie != "" || other.Store != "" {
		return failOut("the other hat saw the value set in the first hat")
	}
	if same.Cookie != v || same.Store != v {
		return failOut("the hat that set the value did not see it again")
	}
	return passOut("the other hat saw no cookie and no local storage item; the hat that set them saw both")
}

// judgeGone: after the second launch nothing is left.
func judgeGone(set, after Seen, v string) outcome {
	if !setTook(set, v) {
		return errOut("the page that sets the value did not report that it was stored")
	}
	if !after.Reported {
		return errOut("the check page after the second launch did not report")
	}
	if after.Cookie != "" || after.Store != "" {
		return failOut("the value was still there after the second launch")
	}
	return passOut("the second launch saw no cookie and no local storage item")
}

// judgeKept: after the second launch the value is there.
func judgeKept(set, after Seen, v string) outcome {
	if !setTook(set, v) {
		return errOut("the page that sets the value did not report that it was stored")
	}
	if !after.Reported {
		return errOut("the check page after the second launch did not report")
	}
	if after.Cookie != v || after.Store != v {
		return failOut("the value was gone after the second launch")
	}
	return passOut("the second launch saw the cookie and the local storage item")
}

// FolderRecord is what the process table and the folders showed.
type FolderRecord struct {
	Found  bool   // the folders could be read from the process table
	Done   bool   // every page that the record rests on reported
	Root   string // the profiles root
	A, B   string // folders of two durable hats, from the process table
	T      string // folder of the throwaway hat, from the process table
	AHolds bool   // hat a's folder still holds its state after the throwaway hat was launched again
	BHolds bool

	// Real files, read after each step.
	UMade                 bool // apply made the folder and the marker of a hat that was never launched
	ForeignAfterPurge     bool // a foreign file beside the hat folders is unchanged after the throwaway hat's purge
	RemoveDone            bool // `blackbird hats remove` on hat a ran and exited 0
	AGone                 bool // after it, hat a's folder is gone
	BAfterRemove          bool // after it, hat b still holds its data (a page read it back) and its folder is there
	ForeignAfterRemove    bool // after it, the foreign file is unchanged
	UninstallDone         bool // `blackbird hats uninstall` ran and exited 0
	UGone                 bool // after it, the folder and marker apply made for the unused hat are gone
	BAfterUninstall       bool // after it, hat b's folder, its data and its marker are still there
	ForeignAfterUninstall bool // after it, the foreign file is unchanged
}

// inside says whether child is below parent (not equal).
func inside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// judgeFolders: different folders, none inside another, all inside the root, and the two
// durable folders still hold their state.
func judgeFolders(r FolderRecord) outcome {
	if !r.Found {
		return errOut("the browser's folders could not be read from the process table")
	}
	if !r.Done {
		return errOut("a page that the folder record rests on did not report")
	}
	names := []struct{ n, p string }{{"first hat", r.A}, {"second hat", r.B}, {"throwaway hat", r.T}}
	for _, x := range names {
		if x.p == "" {
			return errOut("no folder was found for the " + x.n)
		}
	}
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[i].p == names[j].p {
				return failOut("the " + names[i].n + " and the " + names[j].n + " use one folder")
			}
			if inside(names[i].p, names[j].p) || inside(names[j].p, names[i].p) {
				return failOut("the folder of the " + names[i].n + " or the " + names[j].n + " is inside the other")
			}
		}
	}
	if r.Root != "" {
		for _, x := range names {
			if !inside(r.Root, x.p) {
				return failOut("the " + x.n + " is not inside the profiles root")
			}
		}
	}
	if !r.AHolds || !r.BHolds {
		return failOut("a durable hat's folder lost its state after the throwaway hat was launched again")
	}
	if !r.ForeignAfterPurge {
		return failOut("the throwaway hat's purge changed a foreign file beside the hat folders")
	}
	if !r.RemoveDone || !r.UninstallDone {
		return errOut("remove or uninstall did not run to the end")
	}
	switch {
	case !r.UMade:
		return failOut("apply did not make the folder and marker of the hat that was never launched")
	case !r.AGone:
		return failOut("remove left the folder of the hat it was run on")
	case !r.BAfterRemove:
		return failOut("remove damaged the data of the other durable hat")
	case !r.ForeignAfterRemove:
		return failOut("remove changed a foreign file beside the hat folders")
	case !r.UGone:
		return failOut("uninstall left the empty folder and marker that apply made")
	case !r.BAfterUninstall:
		return failOut("uninstall took the other durable hat's folder, data or marker")
	case !r.ForeignAfterUninstall:
		return failOut("uninstall changed a foreign file beside the hat folders")
	}
	return passOut("each hat ran with its own folder; the purge, remove and uninstall each took only what they should, and left the other hat's data and a foreign file")
}

// ---------------------------------------------------------------- pages

type step struct {
	kind  string // "set" or "check"
	value string
	done  chan Seen
}

type pages struct {
	nonce string
	base  string
	mu    sync.Mutex
	steps map[string]*step
	srv   *http.Server
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// startPages serves the pages on the loopback address only.
func startPages() (*pages, error) {
	nonce, err := randHex(16)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", "0"))
	if err != nil {
		return nil, err
	}
	p := &pages{nonce: nonce, steps: map[string]*step{}, base: "http://" + ln.Addr().String()}
	mux := http.NewServeMux()
	mux.HandleFunc("/set", p.servePage)
	mux.HandleFunc("/check", p.servePage)
	mux.HandleFunc("/report", p.serveReport)
	p.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

func (p *pages) close() { _ = p.srv.Close() }

// add registers a step and returns the address a browser opens for it.
func (p *pages) add(id, kind, value string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steps[id] = &step{kind: kind, value: value, done: make(chan Seen, 1)}
	return p.base + "/" + kind + "?step=" + id + "&n=" + p.nonce
}

// wait returns what the page of a step reported, or an unreported Seen after the time is up.
func (p *pages) wait(id string, d time.Duration) Seen {
	p.mu.Lock()
	s := p.steps[id]
	p.mu.Unlock()
	if s == nil {
		return Seen{}
	}
	select {
	case v := <-s.done:
		return v
	case <-time.After(d):
		return Seen{}
	}
}

const pageHTML = `<!doctype html>
<meta charset="utf-8">
<title>proof page</title>
<body data-mode="%s" data-step="%s" data-nonce="%s" data-v="%s">
<p>proof page</p>
<script>
var b = document.body.dataset;
function cookieValue() {
  var m = document.cookie.match(/(?:^|; )proofv=([^;]*)/);
  return m ? m[1] : "";
}
function storeValue() {
  try { return localStorage.getItem("proofv") || ""; } catch (e) { return ""; }
}
if (b.mode === "set") {
  try { localStorage.setItem("proofv", b.v); } catch (e) {}
}
fetch("/report", {
  method: "POST",
  headers: {"Content-Type": "application/json"},
  body: JSON.stringify({step: b.step, nonce: b.nonce, cookie: cookieValue(), store: storeValue()})
});
</script>
`

func (p *pages) servePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := strings.TrimPrefix(r.URL.Path, "/")
	if q.Get("n") != p.nonce {
		http.Error(w, "bad nonce", http.StatusForbidden)
		return
	}
	p.mu.Lock()
	s := p.steps[q.Get("step")]
	p.mu.Unlock()
	if s == nil || s.kind != kind {
		http.NotFound(w, r)
		return
	}
	if kind == "set" {
		http.SetCookie(w, &http.Cookie{Name: "proofv", Value: s.value, Path: "/", MaxAge: 3600})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, pageHTML, kind, q.Get("step"), p.nonce, s.value)
}

type reportBody struct {
	Step   string `json:"step"`
	Nonce  string `json:"nonce"`
	Cookie string `json:"cookie"`
	Store  string `json:"store"`
}

func (p *pages) serveReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "post only", http.StatusMethodNotAllowed)
		return
	}
	var b reportBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Nonce != p.nonce {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	p.mu.Lock()
	s := p.steps[b.Step]
	p.mu.Unlock()
	if s == nil {
		http.NotFound(w, r)
		return
	}
	select {
	case s.done <- Seen{Reported: true, Cookie: b.Cookie, Store: b.Store}:
	default: // the first report of a step is the one that counts
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------- driver

// Driver is everything the scenario needs from the machine. The real one starts the program and
// the browser; the tests use one that behaves as a browser page would.
type Driver interface {
	Prepare() error
	ProfilesRoot() string
	Launch(hat, url string) error
	LaunchDirect(folder, url string) error
	Running() ([]string, error)
	Quit(folder string) error
	QuitAll()
	HasContent(folder string) bool
	Remove(hat string) error
	Uninstall() error
	WriteForeign(name, content string) (string, error)
	ReadFile(path string) (string, bool)
	Exists(path string) bool
	RemoveAll(path string) error
	EmptyCopy(src, dst string) error
	Environment() Env
}

// Env describes the machine and the browser, for the evidence files.
type Env struct {
	OSVersion      string
	Browser        string
	BrowserVersion string
}

// ---------------------------------------------------------------- scenario

type settings struct {
	Version string
	Runner  string
	Timeout time.Duration
	Workdir string
	Log     io.Writer
	Now     func() time.Time
}

type scenario struct {
	drv Driver
	pg  *pages
	set settings
	seq int
}

func (s *scenario) logf(format string, a ...any) {
	if s.set.Log != nil {
		fmt.Fprintf(s.set.Log, format+"\n", a...)
	}
}

func (s *scenario) visit(hat, kind, value string) Seen {
	s.seq++
	id := fmt.Sprintf("s%02d", s.seq)
	u := s.pg.add(id, kind, value)
	if err := s.drv.Launch(hat, u); err != nil {
		s.logf("step %s (%s page in hat %s): launch failed: %v", id, kind, hat, err)
		return Seen{}
	}
	got := s.pg.wait(id, s.set.Timeout)
	if !got.Reported {
		s.logf("step %s (%s page in hat %s): no report", id, kind, hat)
	}
	return got
}

func (s *scenario) visitDirect(folder, kind, value string) Seen {
	s.seq++
	id := fmt.Sprintf("s%02d", s.seq)
	u := s.pg.add(id, kind, value)
	if err := s.drv.LaunchDirect(folder, u); err != nil {
		s.logf("step %s (%s page, direct): launch failed: %v", id, kind, err)
		return Seen{}
	}
	got := s.pg.wait(id, s.set.Timeout)
	if !got.Reported {
		s.logf("step %s (%s page, direct): no report", id, kind)
	}
	return got
}

// quit stops the browser that runs on one folder and waits for it to exit; false means it did not.
func (s *scenario) quit(folder string) bool {
	if folder == "" {
		return false
	}
	if err := s.drv.Quit(folder); err != nil {
		s.logf("quit failed: %v", err)
		return false
	}
	return true
}

// newFolder returns the one folder in after that is not in before.
func newFolder(before, after []string) (string, bool) {
	seen := map[string]bool{}
	for _, b := range before {
		seen[b] = true
	}
	var add []string
	for _, a := range after {
		if !seen[a] {
			add = append(add, a)
		}
	}
	if len(add) != 1 {
		return "", false
	}
	return add[0], true
}

// Evidence is one evidence file, schema version 1.
type Evidence struct {
	SchemaVersion int             `json:"schema_version"`
	Capability    string          `json:"capability"`
	Version       string          `json:"version"`
	PropertyID    string          `json:"property_id"`
	Property      string          `json:"property"`
	Result        string          `json:"result"`
	Control       NegativeControl `json:"negative_control"`
	Verdict       string          `json:"verdict"`
	Environment   Environment     `json:"environment"`
	StartedAt     string          `json:"started_at"`
	FinishedAt    string          `json:"finished_at"`
	Detail        []string        `json:"detail"`
}

type NegativeControl struct {
	Description string `json:"description"`
	Result      string `json:"result"`
}

type Environment struct {
	OS             string `json:"os"`
	OSVersion      string `json:"os_version"`
	Arch           string `json:"arch"`
	Browser        string `json:"browser"`
	BrowserVersion string `json:"browser_version"`
	Runner         string `json:"runner"`
	Locale         string `json:"locale"`
	Timezone       string `json:"timezone"`
}

const capabilityName = "blackbird"

// verdictOf derives the verdict from the outcomes the judge gave.
func verdictOf(result, control string) string {
	if result == resPass && control == ctlFailed {
		return verdProven
	}
	return verdNot
}

// controlResult turns the judge's answer on the deliberately broken setup into the schema's word.
func controlResult(o outcome) string {
	switch o.Result {
	case resFail:
		return ctlFailed
	case resPass:
		return ctlDidNot
	}
	return ctlNotRun
}

type propResult struct {
	id, text string
	test     outcome
	control  outcome
	ctlDesc  string
}

// runScenario runs the proof and returns one evidence record per property.
func runScenario(drv Driver, set settings, env Environment) ([]Evidence, error) {
	if set.Now == nil {
		set.Now = time.Now
	}
	if set.Timeout <= 0 {
		set.Timeout = 60 * time.Second
	}
	pg, err := startPages()
	if err != nil {
		return nil, err
	}
	defer pg.close()
	defer drv.QuitAll()
	sc := &scenario{drv: drv, pg: pg, set: set}
	started := set.Now().UTC()

	if err := drv.Prepare(); err != nil {
		return nil, fmt.Errorf("prepare: %w", err)
	}
	foreignText, _ := randHex(12)
	foreign, ferr := drv.WriteForeign("foreign-note.txt", foreignText)
	if ferr != nil {
		return nil, fmt.Errorf("foreign file: %w", ferr)
	}
	foreignOK := func() bool { got, ok := drv.ReadFile(foreign); return ok && got == foreignText }
	marker := func(folder string) string { return filepath.Join(folder, ".hats-profile.json") }
	fU := filepath.Join(drv.ProfilesRoot(), "hat-u")
	vA, _ := randHex(12)
	vB, _ := randHex(12)
	vT, _ := randHex(12)
	vT2, _ := randHex(12)
	rec := FolderRecord{Root: ""}

	// Hat a sets its value; hat b is launched beside it and checks; hat a checks again.
	before, _ := drv.Running()
	setA := sc.visit("a", "set", vA)
	afterA, _ := drv.Running()
	fA, okA := newFolder(before, afterA)
	bSees := sc.visit("b", "check", "")
	afterB, errB := drv.Running()
	fB, okB := newFolder(afterA, afterB)
	aSees := sc.visit("a", "check", "")
	setB := sc.visit("b", "set", vB)
	rec.A, rec.B = fA, fB

	// The throwaway hat sets, is quit, and is launched again.
	beforeT, _ := drv.Running()
	setT := sc.visit("t", "set", vT)
	afterT, _ := drv.Running()
	fT, okT := newFolder(beforeT, afterT)
	rec.T = fT
	rec.Found = okA && okB && okT && errB == nil
	var tAfter Seen
	if sc.quit(fT) {
		tAfter = sc.visit("t", "check", "")
		sc.quit(fT)
	}
	rec.Root = drv.ProfilesRoot()
	rec.ForeignAfterPurge = foreignOK()

	// Control, sharing: a browser started on hat a's folder directly stands in for hat b.
	ctlShareSeen := sc.visitDirect(fA, "check", "")
	sc.quit(fA) // it handed the page to hat a's browser; quit hat a's browser too, so its data is flushed
	sc.quit(fB)

	// Durable hats again, after the throwaway hat's second launch.
	aKept := sc.visit("a", "check", "")
	bKept := sc.visit("b", "check", "")
	rec.Done = setA.Reported && setB.Reported && aKept.Reported && bKept.Reported
	rec.AHolds = setTook(setA, vA) && drv.HasContent(fA) && aKept.Reported && aKept.Cookie == vA && aKept.Store == vA
	rec.BHolds = setTook(setB, vB) && drv.HasContent(fB) && bKept.Reported && bKept.Cookie == vB && bKept.Store == vB
	okQ := sc.quit(fA)
	sc.quit(fB)

	// Remove and uninstall, on real folders, with no browser running. Hat u was made by apply and never launched.
	rec.UMade = drv.Exists(fU) && drv.Exists(marker(fU))
	stopped := sc.quit(fA) && sc.quit(fB)
	var bPost Seen
	if stopped {
		if err := drv.Remove("a"); err != nil {
			sc.logf("remove failed: %v", err)
		} else {
			rec.RemoveDone = true
		}
	}
	rec.AGone = rec.RemoveDone && !drv.Exists(fA)
	if rec.RemoveDone {
		bPost = sc.visit("b", "check", "")
		rec.BAfterRemove = bPost.Reported && bPost.Cookie == vB && bPost.Store == vB && drv.HasContent(fB)
		rec.Done = rec.Done && bPost.Reported
		sc.quit(fB)
	}
	rec.ForeignAfterRemove = foreignOK()
	if rec.RemoveDone && sc.quit(fB) {
		if err := drv.Uninstall(); err != nil {
			sc.logf("uninstall failed: %v", err)
		} else {
			rec.UninstallDone = true
		}
	}
	observeB := func() bool { return drv.HasContent(fB) && drv.Exists(marker(fB)) }
	rec.UGone = rec.UninstallDone && !drv.Exists(fU) && !drv.Exists(marker(fU))
	rec.BAfterUninstall = observeB()
	rec.ForeignAfterUninstall = foreignOK()
	// Control, on real files: a faulty remove that also takes the neighbour's folder. The folder is deleted, the
	// same facts are read again, and the same judge reads them.
	ctlRec := rec
	if rec.UninstallDone {
		if err := drv.RemoveAll(fB); err != nil {
			sc.logf("cannot imitate the faulty remove: %v", err)
			ctlRec.Done = false
		}
		ctlRec.BAfterUninstall = observeB()
	} else {
		ctlRec.Done = false
	}

	// Control, throwaway: set again, quit, and start the browser on the folder directly, so that no
	// purge happens between.
	setT2 := sc.visit("t", "set", vT2)
	fT2 := fT
	var ctlGoneSeen Seen
	if sc.quit(fT2) {
		ctlGoneSeen = sc.visitDirect(fT2, "check", "")
		sc.quit(fT2)
	}

	// Control, durable: an emptied copy of hat a's folder stands in for hat a after a lost folder.
	var ctlKeptSeen Seen
	copyDir := filepath.Join(set.Workdir, "controls", "copy-of-a")
	if okQ && fA != "" {
		if err := drv.EmptyCopy(fA, copyDir); err != nil {
			sc.logf("cannot make the emptied copy: %v", err)
		} else {
			ctlKeptSeen = sc.visitDirect(copyDir, "check", "")
			sc.quit(copyDir)
		}
	}

	finished := set.Now().UTC()

	props := []propResult{
		{idShare, textShare, judgeShare(setA, bSees, aSees, vA), judgeShare(setA, ctlShareSeen, aSees, vA),
			"The browser was started directly on hat a's folder, standing in for hat b, so both share one folder."},
		{idGone, textGone, judgeGone(setT, tAfter, vT), judgeGone(setT2, ctlGoneSeen, vT2),
			"The browser was started directly on the throwaway hat's folder, so no purge happened between the launches."},
		{idKept, textKept, judgeKept(setA, aKept, vA), judgeKept(setA, ctlKeptSeen, vA),
			"The browser was started on an emptied copy of hat a's folder."},
		{idOwn, textOwn, judgeFolders(rec), judgeFolders(ctlRec),
			"A faulty remove was imitated on real files: the other durable hat's folder was deleted, and the same facts were read again."},
	}
	var out []Evidence
	for _, p := range props {
		ctl := controlResult(p.control)
		detail := []string{"test: " + p.test.Note}
		if p.control.Note != "" {
			detail = append(detail, "control: "+p.control.Note)
		}
		out = append(out, Evidence{
			SchemaVersion: 1,
			Capability:    capabilityName,
			Version:       set.Version,
			PropertyID:    p.id,
			Property:      p.text,
			Result:        p.test.Result,
			Control:       NegativeControl{Description: p.ctlDesc, Result: ctl},
			Verdict:       verdictOf(p.test.Result, ctl),
			Environment:   env,
			StartedAt:     started.Format(time.RFC3339),
			FinishedAt:    finished.Format(time.RFC3339),
			Detail:        detail,
		})
	}
	return out, nil
}

// environment fills in what the evidence says about the machine.
func environment(d Driver, runner, locale, tz string) Environment {
	e := d.Environment()
	return Environment{
		OS: osName(), OSVersion: nz(e.OSVersion), Arch: runtime.GOARCH,
		Browser: nz(e.Browser), BrowserVersion: nz(e.BrowserVersion),
		Runner: runner, Locale: nz(locale), Timezone: nz(tz),
	}
}

func osName() string {
	if runtime.GOOS == "darwin" {
		return "macOS"
	}
	return runtime.GOOS
}

func nz(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}
