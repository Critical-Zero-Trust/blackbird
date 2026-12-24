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
	rcs = make([]int, len(cmds))
	errs = make([]string, len(cmds))
	procs := make([]*exec.Cmd, len(cmds))
	bufs := make([]*bytes.Buffer, len(cmds))
	for i, c := range cmds {
		procs[i] = e.childCmd(c...)
		bufs[i] = &bytes.Buffer{}
		procs[i].Stderr = bufs[i]
	}
	var wg sync.WaitGroup
	for i := range procs {
		if err := procs[i].Start(); err != nil {
			e.t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := procs[i].Wait()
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

// provable runs apply and then prove and reports whether both exit 0.
func (e *env) provable(t *testing.T, what string) bool {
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
func (e *env) addsConfigured(t *testing.T, what string, cmds [][]string, rcs []int) bool {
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

// parallelAdds starts width adds at once, n times. With tolerate set, an add that gave
// up after its bounded wait (it says so) is not a failure: the width is larger than the
// machine serves in the time allowed. What is never allowed is a silent loss: every add
// that exited 0 is recorded, and one apply afterwards leaves an install that proves.
func parallelAdds(t *testing.T, width, n int, tolerate bool) {
	bad, gaveEditor, gaveRecord := 0, 0, 0
	for r := 0; r < n; r++ {
		e := proveEnv(t)
		what := fmt.Sprintf("round %d", r)
		cmds := e.addCmds(width, "p")
		rcs, errs := e.processes(cmds)
		ok := e.addsConfigured(t, what, cmds, rcs)
		for i, rc := range rcs {
			switch {
			case rc == 0:
			case tolerate && timedOut(errs[i]):
				if strings.Contains(errs[i], "install record") {
					gaveRecord++ // saved its hat; the folder is made by the apply that follows
				} else {
					gaveEditor++ // never saved its hat
				}
			default:
				t.Errorf("%s: command %d exited %d: %s", what, i, rc, strings.TrimSpace(errs[i]))
				ok = false
			}
		}
		ok = e.provable(t, what) && ok
		if !ok {
			bad++
		}
	}
	t.Logf("%d rounds of %d parallel adds (processes); rounds that failed: %d; adds that gave up on the editor's lock (hat not saved): %d; on the record lock (hat saved, folder made by the apply after): %d", n, width, bad, gaveEditor, gaveRecord)
}

func TestParallelAddsLeaveAProvableInstall(t *testing.T) { parallelAdds(t, 20, rounds(3), false) }

// A wider case. Sixty applies in a row take longer than
// the bounded wait on a loaded machine; a command that gives up says so and is not a loss.
func TestParallel60AddsLeaveAProvableInstall(t *testing.T) {
	parallelAdds(t, 60, max(1, rounds(3)/10), true)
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
