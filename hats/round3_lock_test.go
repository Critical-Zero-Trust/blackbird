package hats

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// More cases of the record lock.

// The page's deadline starts when a request arrives. Six changes (four saves,
// two adds) queue behind a held folder lock; each gets an answer well inside the 30 s
// write timeout, and what the configuration holds afterwards is exactly what was
// answered as saved (here: nothing, the lock is held until after every answer).
func TestR3_QueuedChangesAllAnswerAndNoneIsWrittenAfterBusy(t *testing.T) {
	pe, c := appliedPage(t)
	rev := c.rev()
	un := lockFolder(t, filepath.Dir(pe.cfgPath))
	defer un()
	type ans struct {
		what string
		code int
		body string
		err  error
		d    time.Duration
	}
	var mu sync.Mutex
	var got []ans
	var wg sync.WaitGroup
	send := func(what, path string, body any) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, b, err, d := post(c, path, body)
			mu.Lock()
			got = append(got, ans{what, code, b, err, d})
			mu.Unlock()
		}()
		time.Sleep(200 * time.Millisecond)
	}
	for i := 1; i <= 4; i++ {
		send(fmt.Sprintf("save%d", i), "/api/hats/edit", map[string]any{"revision": rev, "hat": "keep", "label": fmt.Sprintf("SAVED%d", i)})
	}
	for i := 1; i <= 2; i++ {
		send(fmt.Sprintf("add%d", i), "/api/hats", map[string]any{"revision": rev, "name": fmt.Sprintf("queued%d", i), "label": "Q", "color": "#112233", "class": "durable"})
	}
	wg.Wait()
	// Only now is the folder let go; whatever was going to be written late would be now.
	un()
	time.Sleep(3 * time.Second)
	cfg, _ := os.ReadFile(pe.cfgPath)
	saved := map[string]bool{}
	for _, a := range got {
		if a.err != nil || a.code == 0 {
			t.Errorf("%s: no answer after %s: %v", a.what, a.d, a.err)
		}
		if a.d > 20*time.Second {
			t.Errorf("%s answered after %s; the write timeout is 30s", a.what, a.d)
		}
		if a.code == 200 {
			saved[a.what] = true
		}
	}
	for i := 1; i <= 4; i++ {
		w := fmt.Sprintf("save%d", i)
		if has := strings.Contains(string(cfg), fmt.Sprintf("SAVED%d", i)); has != saved[w] {
			t.Errorf("%s: answered saved=%v but the configuration holds it=%v", w, saved[w], has)
		}
	}
	for i := 1; i <= 2; i++ {
		w := fmt.Sprintf("add%d", i)
		if has := strings.Contains(string(cfg), fmt.Sprintf("name: queued%d", i)); has != saved[w] {
			t.Errorf("%s: answered saved=%v but the configuration holds it=%v", w, saved[w], has)
		}
	}
	for _, a := range got {
		if a.code != 409 || !(strings.Contains(a.body, "Another program is changing the configuration") || strings.Contains(a.body, "still saving an earlier change")) {
			t.Errorf("%s: code=%d body=%q, want a plain busy answer", a.what, a.code, a.body)
		}
	}
}

// A change whose turn does not come before its deadline answers busy and writes nothing.
func TestR3_TakeTurnGivesUpAtTheDeadline(t *testing.T) {
	b := newPageBackend(newEnv(t).a, "/nonexistent/config.yaml")
	rel, ok := b.takeTurn(time.Now().Add(time.Minute))
	if !ok {
		t.Fatal("the first change did not get its turn")
	}
	s := time.Now()
	if _, ok2 := b.takeTurn(time.Now().Add(150 * time.Millisecond)); ok2 || time.Since(s) > 2*time.Second {
		t.Errorf("second change: ok=%v after %s", ok2, time.Since(s))
	}
	rel()
}

// Every path that can make a hat folder passes the wait. `home` and `launch` with
// start_page: hats open a browser through startPage -> launchBrowser; the page's Launch
// goes through launchBrowser; the plain launch calls settleBeforeLaunch itself.
func r3LaunchDuringApply(t *testing.T, extra string, args ...string) (lrc int, prc int, out string) {
	t.Helper()
	pe := newPageEnv(t)
	e := pe.env
	e.a.euid = func() int { return 501 }
	e.a.goos = "darwin"
	e.writeConfig(extra)
	os.MkdirAll(filepath.Dir(e.root), 0o700)
	fakeProcessTable(t)
	var once sync.Once
	var wg sync.WaitGroup
	var o, er bytes.Buffer
	lrc = -1
	e.a.beforeRecord = func(f, m []string) {
		once.Do(func() {
			a := *e.a
			a.beforeRecord = nil
			wg.Add(1)
			go func() { defer wg.Done(); lrc = a.run(append(args, "--config", e.cfgPath), &o, &er) }()
			time.Sleep(2500 * time.Millisecond) // an apply that takes 2.5 s
		})
	}
	rc, _, aer := e.run("apply", "--config", e.cfgPath)
	wg.Wait()
	prc, pout, _ := e.run("prove", "--config", e.cfgPath)
	if rc != 0 {
		t.Errorf("apply rc=%d %s", rc, aer)
	}
	return lrc, prc, o.String() + er.String() + pout
}

func TestR3_LaunchWithStartPageHatsWaitsForARunningApply(t *testing.T) {
	lrc, prc, out := r3LaunchDuringApply(t, "start_page: hats\n", "launch", "keep")
	if lrc != 0 || prc != 0 {
		t.Errorf("launch rc=%d prove rc=%d\n%s", lrc, prc, out)
	}
}

func TestR3_HomeWaitsForARunningApply(t *testing.T) {
	lrc, prc, out := r3LaunchDuringApply(t, "", "home")
	if lrc != 0 || prc != 0 {
		t.Errorf("home rc=%d prove rc=%d\n%s", lrc, prc, out)
	}
}

// The page's own launch waits for the lock when the hat's folder is missing.
func TestR3_PageLaunchOfAMissingFolderWaitsForTheRecordLock(t *testing.T) {
	e := proveEnv(t)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "  - name: tmp\n", "  - name: fresh\n    class: durable\n  - name: tmp\n", 1)
	})
	e.a.launchFn = func(context.Context, browser.Config, browser.Deps, string, string) error { return nil }
	old := launchSettleWait
	launchSettleWait = 10 * time.Second
	defer func() { launchSettleWait = old }()
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	b := newPageBackend(e.a, e.cfgPath)
	done := make(chan error, 1)
	go func() { _, err := b.Launch(context.Background(), "fresh"); done <- err }()
	select {
	case <-done:
		t.Fatal("the page's launch of a missing folder did not wait for the record lock")
	case <-time.After(600 * time.Millisecond):
	}
	un()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("launch: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("launch did not go on after the lock was let go")
	}
}

// Uninstall re-reads the configuration under the lock and
// refuses when its installation_id changed, whatever else would have stopped it. The
// record is changed to the new id as well, so that the record header check does not
// refuse first; the folders and markers carry the old id. Exit 1, the exact message,
// nothing removed, and the message does not blame the profiles root.
func TestR3_UninstallRefusesUnderTheLockWhenOnlyTheInstallationIDChanged(t *testing.T) {
	const newID = "fedcba9876543210fedcba9876543210"
	e := removeEnv(t)
	recPath := hatsconfig.InstallRecordPath(e.cfgPath)
	before := treeState(t, filepath.Dir(e.root))
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	type res struct {
		rc  int
		out string
		er  string
	}
	ch := make(chan res, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		rc := a.run([]string{"uninstall", "--config", e.cfgPath}, &o, &er)
		ch <- res{rc, o.String(), er.String()}
	}()
	time.Sleep(400 * time.Millisecond)
	e.rewrite(e.cfgPath, func(s string) string { return strings.Replace(s, testInstallationID, newID, 1) })
	e.rewrite(recPath, func(s string) string { return strings.Replace(s, testInstallationID, newID, 1) })
	changed := treeState(t, filepath.Dir(e.root))
	un()
	r := <-ch
	if r.rc != 1 {
		t.Errorf("rc=%d out=%q err=%q", r.rc, r.out, r.er)
	}
	if !strings.Contains(r.er, "its installation_id is not the one it had; nothing was removed") || strings.Contains(r.er, "profiles_root was") {
		t.Errorf("message: %q", r.er)
	}
	if after := treeState(t, filepath.Dir(e.root)); after != changed {
		t.Errorf("the tree changed:\n%s\n--\n%s", changed, after)
	}
	_ = before
}
