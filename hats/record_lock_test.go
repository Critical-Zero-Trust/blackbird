package hats

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// Many `hats add` started at the same moment on an
// installation that has an install record. Each add changes the configuration and then
// does what apply does, which reads the record, adds its folder and marker, and writes
// it again. Without a lock around that whole read-change-write, entries were lost, and
// `hats prove` failed afterwards although every command had exited 0.

// -hats.rounds N sets the number of rounds of the concurrency tests (the test binary
// is run without the environment, so a flag is the way to pass it).
var roundsFlag = flag.Int("hats.rounds", 0, "rounds of the concurrency tests (0: a few)")

// rounds is the number of rounds of a concurrency test: -hats.rounds N when given (the
// runs behind the documentation used 100), else a few, so that the package's ordinary run stays short.
func rounds(def int) int {
	if *roundsFlag > 0 {
		return *roundsFlag
	}
	return def
}

// childCmd is this test binary run again as the real program (see TestMain), a process
// of its own, with the home folder of the test.
func (e *env) childCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], append([]string{"x"}, args...)...)
	cmd.Env = []string{"HOME=" + e.home, childMarkerEnv + "=1", "PATH=/usr/bin:/bin", "TMPDIR=" + filepath.Dir(e.fake)}
	return cmd
}

// processes starts every command line as a process at the same instant and returns
// their exit codes and what they wrote to stderr.
func (e *env) processes(cmds [][]string) (rcs []int, errs []string) {
	rcs, errs, _ = e.timedProcesses(cmds)
	return
}

// timedProcesses is processes that also returns how long each process ran, measured from
// just before it was started until its end was seen; the time a process ran inside is never
// longer than that.
func (e *env) timedProcesses(cmds [][]string) (rcs []int, errs []string, durs []time.Duration) {
	rcs = make([]int, len(cmds))
	errs = make([]string, len(cmds))
	durs = make([]time.Duration, len(cmds))
	procs := make([]*exec.Cmd, len(cmds))
	bufs := make([]*bytes.Buffer, len(cmds))
	for i, c := range cmds {
		procs[i] = e.childCmd(c...)
		bufs[i] = &bytes.Buffer{}
		procs[i].Stderr = bufs[i]
	}
	var wg sync.WaitGroup
	for i := range procs {
		start := time.Now()
		if err := procs[i].Start(); err != nil {
			e.t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := procs[i].Wait()
			durs[i] = time.Since(start)
			var ee *exec.ExitError
			switch {
			case err == nil:
			case errors.As(err, &ee):
				rcs[i] = ee.ExitCode()
			default:
				rcs[i] = -1
			}
			errs[i] = bufs[i].String()
		}()
	}
	wg.Wait()
	return
}

func (e *env) cfgCmd(args ...string) []string {
	return append(append([]string{}, args...), "--config", e.cfgPath)
}

func (e *env) addCmds(n int, prefix string) [][]string {
	var cmds [][]string
	for i := 0; i < n; i++ {
		cmds = append(cmds, e.cfgCmd("add", "--class", "durable", fmt.Sprintf("%s%02d", prefix, i)))
	}
	return cmds
}

// reporter is what the checks of a round report to: the test itself, or, in the control
// that plants a loss, a recorder that keeps what they report.
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
	Fatal(args ...any)
}

// provable runs apply and then prove and reports whether both exit 0.
func (e *env) provable(t reporter, what string) bool {
	t.Helper()
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Errorf("%s: apply rc=%d out=%q err=%q", what, rc, out, er)
		return false
	}
	rc, out, _ := e.run("prove", "--config", e.cfgPath)
	if rc != 0 {
		var bad []string
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "FAIL") {
				bad = append(bad, l)
			}
		}
		t.Errorf("%s: prove rc=%d: %s", what, rc, strings.Join(bad, " | "))
		return false
	}
	return true
}

// allExitZero: every command exits 0, or says that it gave up after its bounded wait for a
// lock (a busy machine serves fewer in the time allowed). At least half must exit 0.
func (e *env) allExitZero(t *testing.T, what string, rcs []int, errs []string) bool {
	t.Helper()
	ok, done := true, 0
	for i, rc := range rcs {
		if rc == 0 {
			done++
		} else if rc == 1 && timedOut(errs[i]) {
			t.Logf("%s: command %d gave up after its bounded wait", what, i)
		} else {
			t.Errorf("%s: command %d exited %d: %s", what, i, rc, strings.TrimSpace(errs[i]))
			ok = false
		}
	}
	if 2*done < len(rcs) {
		t.Errorf("%s: only %d of %d commands exited 0", what, done, len(rcs))
		ok = false
	}
	return ok
}

// addsConfigured: the hat of every add that exited 0 is in the configuration, and at least
// one add exited 0.
func (e *env) addsConfigured(t reporter, what string, cmds [][]string, rcs []int) bool {
	t.Helper()
	b, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	ok, adds := true, 0
	for i, c := range cmds {
		if c[0] != "add" || rcs[i] != 0 {
			continue
		}
		adds++
		if name := c[3]; !strings.Contains(string(b), "name: "+name+"\n") {
			t.Errorf("%s: add of %s exited 0 and the hat is not in the configuration", what, name)
			ok = false
		}
	}
	if adds == 0 {
		t.Errorf("%s: no add exited 0", what)
		ok = false
	}
	return ok
}

// timedOut says whether a command stopped because it waited its full time for a lock
// (the configuration's or the install record's): a clear, bounded refusal, not a loss.
func timedOut(stderr string) bool {
	return strings.Contains(stderr, "another blackbird hats command is changing the install record") ||
		strings.Contains(stderr, "Another program is changing the configuration right now")
}

// giveUps counts the adds of a round that gave up after their bounded wait, by lock.
type giveUps struct{ editor, record int }

// giveUpFloor is the shortest time an add may have run when it says it gave up after its
// bounded wait for a lock. Both locks wait 30 seconds (hatsconfig.InstallRecordLockWait,
// and the editor's lock in hatsedit, which this package cannot read), and the wait runs
// inside the process, so a real give-up ran at least 30 seconds by the parent's clock. The
// margin of a tenth only guards the measurement; an add that gives up without waiting
// (a lock that stops waiting) ends in milliseconds and is far below it.
func giveUpFloor() time.Duration { return hatsconfig.InstallRecordLockWait * 9 / 10 }

// checkAdds judges one round of parallel adds. An add that exits 1, says that it gave up
// after its bounded wait for a lock, and ran at least giveUpFloor is not a failure: how
// many adds a machine serves in the 30 seconds allowed depends on its load, and the add
// said what happened. A give-up that came sooner is a failure: the lock did not wait.
// What is never allowed is a silent loss: every add that exited 0 is in the configuration,
// every other exit is a failure, at least one add exited 0, and one apply afterwards
// leaves an install that proves.
func (e *env) checkAdds(t reporter, what string, cmds [][]string, rcs []int, errs []string, durs []time.Duration, g *giveUps) bool {
	t.Helper()
	ok := e.addsConfigured(t, what, cmds, rcs)
	for i, rc := range rcs {
		switch {
		case rc == 0:
		case rc == 1 && timedOut(errs[i]) && durs[i] < giveUpFloor():
			t.Errorf("%s: command %d gave up after %v, sooner than the bounded wait allows (at least %v): %s", what, i, durs[i].Round(time.Millisecond), giveUpFloor(), strings.TrimSpace(errs[i]))
			ok = false
		case rc == 1 && timedOut(errs[i]):
			if strings.Contains(errs[i], "install record") {
				g.record++ // saved its hat; the folder is made by the apply that follows
			} else {
				g.editor++ // never saved its hat
			}
		default:
			t.Errorf("%s: command %d exited %d: %s", what, i, rc, strings.TrimSpace(errs[i]))
			ok = false
		}
	}
	return e.provable(t, what) && ok
}

// parallelAdds starts width adds at once, n times, and judges each round with checkAdds.
func parallelAdds(t *testing.T, width, n int) {
	bad := 0
	var g giveUps
	for r := 0; r < n; r++ {
		e := proveEnv(t)
		what := fmt.Sprintf("round %d", r)
		cmds := e.addCmds(width, "p")
		rcs, errs, durs := e.timedProcesses(cmds)
		if !e.checkAdds(t, what, cmds, rcs, errs, durs, &g) {
			bad++
		}
	}
	t.Logf("%d rounds of %d parallel adds (processes); rounds that failed: %d; adds that gave up on the editor's lock (hat not saved): %d; on the record lock (hat saved, folder made by the apply after): %d", n, width, bad, g.editor, g.record)
}

// Twenty at once. On a loaded machine (load averages in the hundreds) the last of twenty
// can wait longer than the 30 seconds allowed, and gives up saying so; that is not a loss.
func TestParallelAddsLeaveAProvableInstall(t *testing.T) { parallelAdds(t, 20, rounds(3)) }

// A wider case. Sixty applies in a row take longer than
// the bounded wait on a loaded machine; a command that gives up says so and is not a loss.
func TestParallel60AddsLeaveAProvableInstall(t *testing.T) {
	parallelAdds(t, 60, max(1, rounds(3)/10))
}

// recorder keeps what the checks report, so that the control can see they fail; a fault
// of the test environment itself still stops the test.
type recorder struct {
	t    *testing.T
	errs []string
}

func (r *recorder) Helper()                   { r.t.Helper() }
func (r *recorder) Errorf(f string, a ...any) { r.errs = append(r.errs, fmt.Sprintf(f, a...)) }
func (r *recorder) Fatal(a ...any)            { r.t.Helper(); r.t.Fatal(a...) }
func (r *recorder) failed(substr string) bool {
	for _, m := range r.errs {
		if strings.Contains(m, substr) {
			return true
		}
	}
	return false
}

// The control for checkAdds: it passes a round as it ran, and fails the same round with
// a loss planted in it: a hat whose add exited 0 taken out of the configuration, a hat's
// entries taken out of the install record, an add that exited 1 with another message, an
// add that exited 2 with the give-up message, every add giving up, and an add that gave
// up at once instead of after the bounded wait. A give-up after the full wait passes.
func TestCheckAddsCatchesAPlantedLoss(t *testing.T) {
	var durs []time.Duration
	round := func() (*env, [][]string, []int, []string, int) {
		e := proveEnv(t)
		cmds := e.addCmds(4, "c")
		var rcs []int
		var errs []string
		rcs, errs, durs = e.timedProcesses(cmds)
		for i, rc := range rcs {
			if rc == 0 {
				return e, cmds, rcs, errs, i
			}
		}
		t.Fatalf("no add exited 0: %v %q", rcs, errs)
		return nil, nil, nil, nil, 0
	}
	judge := func(e *env, cmds [][]string, rcs []int, errs []string) *recorder {
		r := &recorder{t: t}
		var g giveUps
		ok := e.checkAdds(r, "control", cmds, rcs, errs, durs, &g)
		if ok != (len(r.errs) == 0) {
			t.Fatalf("checkAdds returned %v and reported %q", ok, r.errs)
		}
		return r
	}

	e, cmds, rcs, errs, i := round()
	if r := judge(e, cmds, rcs, errs); len(r.errs) != 0 {
		t.Fatalf("the round as it ran: %q", r.errs)
	}
	clone := func() ([]int, []string) { return append([]int{}, rcs...), append([]string{}, errs...) }
	measured := durs
	const giveUpText = "blackbird hats add: Another program is changing the configuration right now. Try again in a moment.\n"
	recordText := "blackbird hats add: the hat is in the configuration, but its folder could not be prepared: another blackbird hats command is changing the install record; try again in a moment; nothing was written\n"
	// rcs[i] gave up, on either lock, and ran for d.
	gaveUp := func(text string, d time.Duration) ([]int, []string) {
		rc2, er2 := clone()
		rc2[i], er2[i] = 1, text
		durs = append([]time.Duration{}, measured...)
		durs[i] = d
		return rc2, er2
	}
	for _, text := range []string{giveUpText, recordText} {
		rc2, er2 := gaveUp(text, hatsconfig.InstallRecordLockWait)
		if r := judge(e, cmds, rc2, er2); len(r.errs) != 0 {
			t.Errorf("a give-up after the full wait was a failure: %q", r.errs)
		}
		rc2, er2 = gaveUp(text, 50*time.Millisecond)
		if r := judge(e, cmds, rc2, er2); !r.failed("gave up after 50ms, sooner than the bounded wait allows") {
			t.Errorf("a give-up after 50ms was not a failure: %q", r.errs)
		}
		rc2, er2 = gaveUp(text, giveUpFloor()-time.Millisecond)
		if r := judge(e, cmds, rc2, er2); !r.failed("sooner than the bounded wait allows") {
			t.Errorf("a give-up just under the floor was not a failure: %q", r.errs)
		}
	}
	durs = measured

	rc2, er2 := clone()
	rc2[i], er2[i] = 1, "blackbird hats add: something else went wrong\n"
	if r := judge(e, cmds, rc2, er2); !r.failed("exited 1: blackbird hats add: something else") {
		t.Errorf("an add that exited 1 with another message was not a failure: %q", r.errs)
	}
	rc2, er2 = clone()
	rc2[i], er2[i] = 2, "blackbird hats add: Another program is changing the configuration right now. Try again in a moment.\n"
	if r := judge(e, cmds, rc2, er2); !r.failed("exited 2") {
		t.Errorf("an add that exited 2 with the give-up message was not a failure: %q", r.errs)
	}
	rc2, er2 = clone()
	durs = make([]time.Duration, len(rc2))
	for k := range rc2 {
		rc2[k], er2[k], durs[k] = 1, giveUpText, hatsconfig.InstallRecordLockWait
	}
	if r := judge(e, cmds, rc2, er2); !r.failed("no add exited 0") {
		t.Errorf("a round in which every add gave up was not a failure: %q", r.errs)
	}
	durs = measured

	// A hat whose add exited 0 is not in the configuration.
	e, cmds, rcs, errs, i = round()
	name := cmds[i][3]
	b, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	entry := "  - name: " + name + "\n    class: durable\n"
	if !strings.Contains(string(b), entry) {
		t.Fatalf("the configuration has no entry %q:\n%s", entry, b)
	}
	if err := os.WriteFile(e.cfgPath, []byte(strings.Replace(string(b), entry, "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := judge(e, cmds, rcs, errs); !r.failed("add of " + name + " exited 0 and the hat is not in the configuration") {
		t.Errorf("a hat taken out of the configuration was not a failure: %q", r.errs)
	}

	// A hat's folder and marker are not in the install record.
	e, cmds, rcs, errs, i = round()
	name = cmds[i][3]
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	drop := func(l []string) (out []string) {
		for _, p := range l {
			if !strings.Contains(p, "hat-"+name) {
				out = append(out, p)
			}
		}
		return out
	}
	f, m := drop(rec.Folders), drop(rec.Markers)
	if len(f) == len(rec.Folders) || len(m) == len(rec.Markers) {
		t.Fatalf("the record does not list hat %s: %v %v", name, rec.Folders, rec.Markers)
	}
	rec.Folders, rec.Markers = f, m
	if err := hatsconfig.WriteInstallRecord(e.recPath(), rec); err != nil {
		t.Fatal(err)
	}
	if r := judge(e, cmds, rcs, errs); !r.failed("does not list what is on disk") {
		t.Errorf("a hat taken out of the install record was not a failure: %q", r.errs)
	}
}

// The same with the lock held by a process that is killed in the middle: the adds wait
// for it, none is lost, and the killed holder leaves nothing behind that blocks the rest.
func TestParallelAddsWithAHolderKilledInTheMiddle(t *testing.T) {
	n := rounds(3)
	bad := 0
	for r := 0; r < n; r++ {
		e := proveEnv(t)
		what := fmt.Sprintf("round %d", r)
		holder := exec.Command(os.Args[0])
		holder.Env = []string{holdMarkerEnv + "=" + e.recPath(), "PATH=/usr/bin:/bin"}
		out, err := holder.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := holder.Start(); err != nil {
			t.Fatal(err)
		}
		if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "locked" {
			t.Fatalf("%s: the holder did not take the lock: %q", what, line)
		}
		done := make(chan struct{})
		var rcs []int
		var errs []string
		cmds := e.addCmds(20, "k")
		go func() { rcs, errs = e.processes(cmds); close(done) }()
		time.Sleep(40 * time.Millisecond)
		select {
		case <-done:
			t.Errorf("%s: the adds finished while another process held the record lock", what)
		default:
		}
		holder.Process.Kill() // SIGKILL: no chance to release anything
		holder.Wait()
		<-done
		ok := e.allExitZero(t, what, rcs, errs)
		ok = e.addsConfigured(t, what, cmds, rcs) && ok
		ok = e.provable(t, what) && ok
		if !ok {
			bad++
		}
	}
	t.Logf("%d rounds of 20 parallel adds behind a holder that was killed; rounds that failed: %d", n, bad)
}

// Adds, edits and applies at the same time.
func TestParallelAddsEditsAndAppliesLeaveAProvableInstall(t *testing.T) {
	n := rounds(3)
	bad := 0
	for r := 0; r < n; r++ {
		e := proveEnv(t)
		what := fmt.Sprintf("round %d", r)
		var cmds [][]string
		cmds = append(cmds, e.addCmds(8, "m")...)
		for i := 0; i < 6; i++ {
			cmds = append(cmds, e.cfgCmd("edit", "--label", fmt.Sprintf("Label %d", i), "keep"))
			cmds = append(cmds, e.cfgCmd("apply"))
		}
		rcs, errs := e.processes(cmds)
		ok := e.allExitZero(t, what, rcs, errs)
		ok = e.addsConfigured(t, what, cmds, rcs) && ok
		ok = e.provable(t, what) && ok
		if !ok {
			bad++
		}
	}
	t.Logf("%d rounds of 8 adds, 6 edits and 6 applies at once; rounds that failed: %d", n, bad)
}

// A lock that cannot be had in the time allowed is a refusal with a clear message, and
// nothing is written.
func TestApplyRefusesWhenTheRecordLockCannotBeHad(t *testing.T) {
	e := proveEnv(t)
	hold, err := hatsconfig.LockInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	old := hatsconfig.InstallRecordLockWait
	hatsconfig.InstallRecordLockWait = 150 * time.Millisecond
	defer func() { hatsconfig.InstallRecordLockWait = old }()
	before := treeState(t, e.base())
	rc, _, er := e.run("apply", "--config", e.cfgPath)
	hold()
	if rc != 1 || !strings.Contains(er, "another blackbird hats command is changing the install record") || !strings.Contains(er, "nothing was written") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("the tree changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// The deterministic form of the fault: two applies that have both read the record
// before either writes it, each recording a hat the other does not know. Unlocked, the
// second write loses the first one's entries. Locked, the second apply cannot read until
// the first has written, so nothing is lost.
func TestTwoAppliesThatReadTogetherLoseNothing(t *testing.T) {
	e := proveEnv(t)
	second := filepath.Join(filepath.Dir(e.cfgPath), "second.yaml")
	e.writeConfig("")
	b, _ := os.ReadFile(e.cfgPath)
	if err := os.WriteFile(second, []byte(strings.Replace(string(b), "  - name: tmp\n    class: throwaway\n", "  - name: tmp\n    class: throwaway\n  - name: two\n    class: durable\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), "  - name: tmp\n    class: throwaway\n", "  - name: tmp\n    class: throwaway\n  - name: one\n    class: durable\n", 1))
	if err := os.WriteFile(e.cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	arrived := 0
	gate := make(chan struct{})
	hook := func() {
		mu.Lock()
		arrived++
		if arrived == 2 {
			close(gate)
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-time.After(400 * time.Millisecond): // locked: the other apply waits for us
		}
	}
	var wg sync.WaitGroup
	for _, cfg := range []string{e.cfgPath, second} {
		a := *e.a
		a.afterRecordRead = hook
		wg.Add(1)
		go func() {
			defer wg.Done()
			var o, er bytes.Buffer
			if rc := a.run([]string{"apply", "--config", cfg}, &o, &er); rc != 0 {
				t.Errorf("apply %s: rc=%d %q", filepath.Base(cfg), rc, er.String())
			}
		}()
	}
	wg.Wait()
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	listed := strings.Join(append(append([]string{}, rec.Folders...), rec.Markers...), "\n")
	for _, h := range []string{"one", "two"} {
		if !strings.Contains(listed, "hat-"+h) {
			t.Errorf("the record lost hat %q:\n%s", h, listed)
		}
	}
}
