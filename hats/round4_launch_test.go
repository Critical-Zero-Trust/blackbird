package hats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

// A launch whose client has gone, or whose turn did not come within the page's
// limit counted from its arrival, is not started; one that has begun is finished.

func r4Backend(t *testing.T, nHats int) (*pageBackend, *env, *atomic.Int32, chan struct{}) {
	t.Helper()
	e := proveEnv(t)
	var extra strings.Builder
	for i := 1; i <= nHats; i++ {
		fmt.Fprintf(&extra, "  - name: h%d\n    class: throwaway\n", i)
	}
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "  - name: tmp\n", extra.String()+"  - name: tmp\n", 1)
	})
	var started atomic.Int32
	hold := make(chan struct{})
	e.a.launchFn = func(ctx context.Context, _ browser.Config, _ browser.Deps, hat, _ string) error {
		started.Add(1)
		if hat == "keep" {
			<-hold
		} else {
			time.Sleep(40 * time.Millisecond)
		}
		return nil
	}
	return newPageBackend(e.a, e.cfgPath), e, &started, hold
}

// 200 launches queue behind one that is running; every client leaves; the running one
// ends; none of the 200 is started afterwards.
func TestR4_LaunchesOfClientsThatLeftAreNotStarted(t *testing.T) {
	b, _, started, hold := r4Backend(t, 0)
	first := make(chan error, 1)
	go func() { _, err := b.Launch(context.Background(), "keep"); first <- err }()
	for started.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	ctx, gone := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); b.Launch(ctx, "tmp") }()
	}
	time.Sleep(300 * time.Millisecond)
	gone()
	left := make(chan struct{})
	go func() { wg.Wait(); close(left) }()
	select {
	case <-left:
	case <-time.After(3 * time.Second):
		t.Error("launches whose client had gone are still waiting for their turn")
	}
	close(hold)
	<-left
	if err := <-first; err != nil {
		t.Errorf("the launch that had begun: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	if n := started.Load(); n != 1 {
		t.Errorf("%d launches started; only the one that had begun should have", n)
	}
}

// A launch that does not get its turn within the limit from its arrival answers busy and
// is not started afterwards.
func TestR4_LaunchThatDoesNotGetItsTurnAnswersBusyAndIsNeverStarted(t *testing.T) {
	old := pageLockBudget
	pageLockBudget = 400 * time.Millisecond
	defer func() { pageLockBudget = old }()
	b, _, started, hold := r4Backend(t, 0)
	first := make(chan error, 1)
	go func() { _, err := b.Launch(context.Background(), "keep"); first <- err }()
	for started.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	errs := make(chan error, 6)
	t0 := time.Now()
	for i := 0; i < 6; i++ {
		go func() { _, err := b.Launch(context.Background(), "tmp"); errs <- err }()
		time.Sleep(100 * time.Millisecond) // arrivals spread over 0.6 s
	}
	for i := 0; i < 6; i++ {
		select {
		case err := <-errs:
			if !errors.Is(err, errLaunchBusy) {
				t.Errorf("answer %d: %v", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a queued launch got no answer")
		}
	}
	if d := time.Since(t0); d > 1500*time.Millisecond {
		t.Errorf("the answers took %s; each is due 400ms after its own arrival", d)
	}
	close(hold)
	<-first
	time.Sleep(500 * time.Millisecond)
	if n := started.Load(); n != 1 {
		t.Errorf("%d launches started", n)
	}
}

// Behind the page: nine launch requests of different hats that arrive together are taken in turn and
// all open when each gets its turn in time. (The page itself opens one hat at a time and drops a press
// made while another hat is opening; that is the page's own rule, in app.js, not this server's.)
func TestR4_NineHatsPressedQuicklyAllOpen(t *testing.T) {
	b, _, started, _ := r4Backend(t, 9)
	var wg sync.WaitGroup
	errs := make(chan error, 9)
	for i := 1; i <= 9; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := b.Launch(context.Background(), fmt.Sprintf("h%d", i))
			errs <- err
		}(i)
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("launch: %v", err)
		}
	}
	if n := started.Load(); n != 9 {
		t.Errorf("%d of 9 opened", n)
	}
}

// The limit from arrival for the default hat and for the start page: held behind an
// earlier change, each answers busy at its own deadline and is not written afterwards.
func TestR4_SetDefaultAndSetStartPageAnswerBusyFromArrivalAndAreNotWrittenLater(t *testing.T) {
	old := pageLockBudget
	pageLockBudget = 400 * time.Millisecond
	defer func() { pageLockBudget = old }()
	e := proveEnv(t)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "  - name: tmp\n", "  - name: fresh\n    class: durable\n  - name: tmp\n", 1)
	})
	b := newPageBackend(e.a, e.cfgPath)
	st, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	rel, ok := b.takeTurn(time.Now().Add(time.Minute)) // an earlier change that is taking long
	if !ok {
		t.Fatal("no turn")
	}
	type ans struct {
		what string
		err  error
		d    time.Duration
	}
	out := make(chan ans, 2)
	for _, w := range []string{"default", "startpage"} {
		go func() {
			t0 := time.Now()
			var err error
			if w == "default" {
				_, err = b.SetDefault(st.Revision, "fresh")
			} else {
				_, err = b.SetStartPage(st.Revision, "hats")
			}
			out <- ans{w, err, time.Since(t0)}
		}()
		time.Sleep(100 * time.Millisecond)
	}
	for i := 0; i < 2; i++ {
		var a ans
		select {
		case a = <-out:
		case <-time.After(5 * time.Second):
			t.Fatal("a change queued behind an earlier one got no answer")
		}
		if !errors.Is(a.err, errBusy) || a.d > 1200*time.Millisecond {
			t.Errorf("%s: err=%v after %s", a.what, a.err, a.d)
		}
	}
	// The earlier change ends well after both deadlines: nothing of theirs may be written.
	time.Sleep(300 * time.Millisecond)
	rel()
	time.Sleep(500 * time.Millisecond)
	cfg, _ := os.ReadFile(e.cfgPath)
	if strings.Contains(string(cfg), "default_hat: fresh") || strings.Contains(string(cfg), "start_page: hats") {
		t.Errorf("a change answered busy was written later:\n%s", cfg)
	}
}

// The turn comes at the moment the client leaves: the launch is not started. The seam
// cancels the request just after the turn was given.
func TestR4_TurnThatComesAsTheClientLeavesStartsNothing(t *testing.T) {
	b, _, started, hold := r4Backend(t, 0)
	close(hold)
	ctx, gone := context.WithCancel(context.Background())
	afterLaunchTurn = gone
	defer func() { afterLaunchTurn = nil }()
	if _, err := b.Launch(ctx, "tmp"); err == nil {
		t.Error("the launch answered as if it had run")
	}
	if n := started.Load(); n != 0 {
		t.Errorf("%d launches started although their client had gone when the turn came", n)
	}
	// and the turn was given back
	afterLaunchTurn = nil
	if _, err := b.Launch(context.Background(), "tmp"); err != nil {
		t.Errorf("the next launch: %v", err)
	}
}
