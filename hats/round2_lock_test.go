package hats

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// The record lock: each test names the case it covers and fails without the change that
// answers it.

// lockFolder holds the configuration folder's lock (the editor's and the record's are
// the same lock) until the returned function is called.
func lockFolder(t *testing.T, dir string) func() {
	t.Helper()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	return func() { once.Do(func() { syscall.Flock(int(d.Fd()), syscall.LOCK_UN); d.Close() }) }
}

func post(c *pageClient, path string, body any) (int, string, error, time.Duration) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", c.origin+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.origin)
	req.Header.Set("X-Blackbird-Session", c.key)
	s := time.Now()
	hc := *c.hc
	hc.Timeout = 60 * time.Second
	resp, err := hc.Do(req)
	if err != nil {
		return 0, "", err, time.Since(s)
	}
	defer resp.Body.Close()
	var x bytes.Buffer
	_, err = x.ReadFrom(resp.Body)
	return resp.StatusCode, x.String(), err, time.Since(s)
}

func appliedPage(t *testing.T) (*pageEnv, *pageClient) {
	t.Helper()
	pe := newPageEnv(t)
	e := pe.env
	e.writeConfig("")
	os.MkdirAll(filepath.Dir(e.root), 0o700)
	e.a.euid = func() int { return 501 }
	if rc, o, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatal(o, er)
	}
	if rc, o, er := e.run("home", "--config", e.cfgPath); rc != 0 {
		t.Fatal(o, er)
	}
	c, ticket, _ := newPageClient(t, pe.openers[0])
	_, s := c.do("POST", "/api/session", map[string]string{"ticket": ticket})
	c.key, _ = s["key"].(string)
	return pe, c
}

// the page's waits fit inside the server's 30 second write timeout.
func TestH2_PageBudgetIsWellInsideTheWriteTimeout(t *testing.T) {
	if pageLockBudget > 10*time.Second {
		t.Errorf("pageLockBudget is %s; at most 10s for both locks together", pageLockBudget)
	}
}

// an edit that cannot get the folder's lock gets an answer, not a closed connection.
func TestH2_PageEditWhileLockedGetsAnAnswer(t *testing.T) {
	pe, c := appliedPage(t)
	rev := c.rev()
	un := lockFolder(t, filepath.Dir(pe.cfgPath))
	defer un()
	code, body, err, d := post(c, "/api/hats/edit", map[string]any{"revision": rev, "hat": "keep", "label": "X"})
	if err != nil || code != http.StatusConflict || !strings.Contains(body, "Another program is changing the configuration") {
		t.Errorf("after %s: code=%d body=%q err=%v", d, code, body, err)
	}
	if d > 12*time.Second {
		t.Errorf("took %s; the page's server gives up at 30s", d)
	}
}

// an add that was saved, whose apply cannot get the lock, answers plainly with the
// command to run, inside one deadline for both locks.
func TestH2_PageAddSavedButFolderNotMadeSaysSoAndNamesTheCommand(t *testing.T) {
	pe, c := appliedPage(t)
	rev := c.rev()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			b, _ := os.ReadFile(pe.cfgPath)
			if strings.Contains(string(b), "name: newhat") {
				break
			}
			time.Sleep(50 * time.Microsecond)
		}
		un := lockFolder(t, filepath.Dir(pe.cfgPath))
		time.Sleep(15 * time.Second)
		un()
	}()
	code, body, err, d := post(c, "/api/hats", map[string]any{"revision": rev, "name": "newhat", "label": "N", "color": "#112233", "class": "durable"})
	<-done
	if err != nil || code != 200 {
		t.Fatalf("after %s: code=%d err=%v body=%q", d, code, err, body)
	}
	if !strings.Contains(body, "The hat was added, but its folder could not be made") || !strings.Contains(body, "apply") {
		t.Errorf("the answer does not say plainly what happened and what to run: %s", body)
	}
	if d > 12*time.Second {
		t.Errorf("one deadline of 10s covers both locks; the request took %s", d)
	}
}

// listing the hats does not wait behind an edit that waits for the lock.
func TestH2_ListingDoesNotBlockBehindAWaitingEdit(t *testing.T) {
	pe, c := appliedPage(t)
	rev := c.rev()
	un := lockFolder(t, filepath.Dir(pe.cfgPath))
	defer un()
	edited := make(chan struct{})
	go func() {
		post(c, "/api/hats/edit", map[string]any{"revision": rev, "hat": "keep", "label": "X"})
		close(edited)
	}()
	time.Sleep(300 * time.Millisecond)
	s := time.Now()
	code, _ := c.do("GET", "/api/state", nil)
	if d := time.Since(s); code != 200 || d > time.Second {
		t.Errorf("listing took %s (code %d) while an edit was waiting", d, code)
	}
	<-edited
}

// an apply that runs for add (or the page) does nothing when the record is gone once
// the lock is held.
func TestM1_AddsApplyDoesNotPutTheInstallationBackAfterUninstall(t *testing.T) {
	e := proveEnv(t)
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	var msg, next string
	done := make(chan struct{})
	go func() {
		msg, next = e.a.applyIfRecorded(e.cfgPath) // what add does after its edit
		close(done)
	}()
	time.Sleep(200 * time.Millisecond) // it has seen the record and now waits
	// uninstall's effect, done by hand under the lock
	os.Remove(e.recPath())
	os.RemoveAll(e.root)
	un()
	<-done
	if msg != "" || exists(e.root) || exists(e.recPath()) {
		t.Errorf("msg=%q next=%q root exists=%v record exists=%v", msg, next, exists(e.root), exists(e.recPath()))
	}
}

// apply decides from the configuration it reads under the lock.
func TestM2_ApplyUsesTheConfigurationReadUnderTheLock(t *testing.T) {
	e := proveEnv(t)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "  - name: tmp\n", "  - name: extra\n    class: durable\n  - name: tmp\n", 1)
	})
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	done := make(chan struct{})
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		a.run([]string{"apply", "--config", e.cfgPath}, &o, &er)
		close(done)
	}()
	time.Sleep(400 * time.Millisecond)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "name: extra\n    class: durable", "name: extra\n    class: throwaway", 1)
	})
	un()
	<-done
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Errorf("the next apply: rc=%d %s %s", rc, out, er)
	}
}

// remove refuses, and deletes nothing, when the profiles root changed while it waited.
func TestM2_RemoveRefusesWhenTheRootChangedWhileItWaited(t *testing.T) {
	e := removeEnv(t)
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	type r struct {
		rc  int
		err string
	}
	ch := make(chan r, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		rc := a.run([]string{"remove", "--config", e.cfgPath, "keep", "--yes"}, &o, &er)
		ch <- r{rc, er.String()}
	}()
	time.Sleep(400 * time.Millisecond)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "profiles_root: "+e.root, "profiles_root: "+e.root+"-new", 1)
	})
	un()
	x := <-ch
	if x.rc != 1 || !strings.Contains(x.err, "profiles_root was") || !strings.Contains(x.err, "nothing was removed") {
		t.Errorf("rc=%d err=%q", x.rc, x.err)
	}
	if !exists(filepath.Join(e.keep(), "Local State")) {
		t.Errorf("data deleted under the root the configuration no longer names")
	}
}

// remove refuses when the hat changed class or left the configuration while it waited.
func TestM2_RemoveRefusesWhenTheHatChangedWhileItWaited(t *testing.T) {
	for name, change := range map[string]func(string) string{
		"class": func(s string) string {
			return strings.Replace(s, "name: keep\n    class: durable", "name: keep\n    class: throwaway", 1)
		},
		"removed": func(s string) string {
			s = strings.Replace(s, "default_hat: keep", "default_hat: other", 1)
			return strings.Replace(s, "  - name: keep\n    class: durable\n", "  - name: other\n    class: durable\n", 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := removeEnv(t)
			un := lockFolder(t, filepath.Dir(e.cfgPath))
			ch := make(chan string, 1)
			go func() {
				a := *e.a
				var o, er bytes.Buffer
				rc := a.run([]string{"remove", "--config", e.cfgPath, "keep", "--yes"}, &o, &er)
				ch <- strings.TrimSpace(er.String()) + "|" + map[bool]string{true: "ok", false: "rc!=0"}[rc == 0]
			}()
			time.Sleep(400 * time.Millisecond)
			e.rewrite(e.cfgPath, change)
			un()
			got := <-ch
			if !strings.Contains(got, "changed while this command waited") || !strings.HasSuffix(got, "rc!=0") {
				t.Errorf("got %q", got)
			}
			if !exists(filepath.Join(e.keep(), "Local State")) {
				t.Errorf("data deleted")
			}
		})
	}
}

// two removes of one hat: one removes, the other says nothing was left and exits 1.
func TestM2_SecondRemoveSaysNothingWasLeft(t *testing.T) {
	e := removeEnv(t)
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	type r struct {
		rc    int
		o, er string
	}
	ch := make(chan r, 2)
	for i := 0; i < 2; i++ {
		go func() {
			a := *e.a
			var o, er bytes.Buffer
			rc := a.run([]string{"remove", "--config", e.cfgPath, "keep", "--yes"}, &o, &er)
			ch <- r{rc, o.String(), er.String()}
		}()
	}
	time.Sleep(500 * time.Millisecond)
	un()
	removed, refused := 0, 0
	for i := 0; i < 2; i++ {
		x := <-ch
		switch {
		case x.rc == 0 && strings.Contains(x.o, "removed the profile data"):
			removed++
		case x.rc == 1 && strings.Contains(x.er, "has no profile folder any more"):
			refused++
		default:
			t.Errorf("unexpected: rc=%d out=%q err=%q", x.rc, x.o, x.er)
		}
	}
	if removed != 1 || refused != 1 {
		t.Errorf("removed=%d refused=%d", removed, refused)
	}
}

// uninstall refuses when the profiles root changed while it waited.
func TestM2_UninstallRefusesWhenTheRootChangedWhileItWaited(t *testing.T) {
	e := proveEnv(t)
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	ch := make(chan [2]string, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		rc := a.run([]string{"uninstall", "--config", e.cfgPath}, &o, &er)
		ch <- [2]string{map[bool]string{true: "ok", false: "rc!=0"}[rc == 0], er.String()}
	}()
	time.Sleep(400 * time.Millisecond)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "profiles_root: "+e.root, "profiles_root: "+e.root+"-new", 1)
	})
	un()
	x := <-ch
	if x[0] != "rc!=0" || !strings.Contains(x[1], "configuration changed while this command waited") {
		t.Errorf("got %v", x)
	}
	if !exists(e.root) || !exists(e.recPath()) {
		t.Errorf("something was removed")
	}
}

// each lock, taken out, makes one of these fail.
func TestM3_UninstallTakesTheRecordLock(t *testing.T) {
	e := proveEnv(t)
	old := hatsconfig.InstallRecordLockWait
	hatsconfig.InstallRecordLockWait = 200 * time.Millisecond
	defer func() { hatsconfig.InstallRecordLockWait = old }()
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	before := treeState(t, e.base())
	rc, _, er := e.run("uninstall", "--config", e.cfgPath)
	un()
	if rc != 1 || !strings.Contains(er, "changing the install record") || !strings.Contains(er, "nothing was removed") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("the tree changed")
	}
}

func TestM3_RemoveTakesTheRecordLock(t *testing.T) {
	e := removeEnv(t)
	old := hatsconfig.InstallRecordLockWait
	hatsconfig.InstallRecordLockWait = 200 * time.Millisecond
	defer func() { hatsconfig.InstallRecordLockWait = old }()
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	rc, _, er := e.run("remove", "--config", e.cfgPath, "keep", "--yes")
	un()
	if rc != 1 || !strings.Contains(er, "changing the install record") || !strings.Contains(er, "nothing was removed") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
	if !exists(filepath.Join(e.keep(), "Local State")) {
		t.Errorf("data deleted without the lock")
	}
}

// a holder that is killed. While it holds the lock a command that needs it waits (it
// does not finish); after the kill it finishes. With no lock it finishes at once.
func TestM3_ApplyWaitsForAHolderAndProceedsWhenItIsKilled(t *testing.T) {
	e := proveEnv(t)
	holder := exec.Command(os.Args[0])
	holder.Env = []string{holdMarkerEnv + "=" + e.recPath(), "PATH=/usr/bin:/bin"}
	out, _ := holder.StdoutPipe()
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 7)
	if _, err := out.Read(buf); err != nil || string(buf) != "locked\n" {
		t.Fatalf("holder: %q %v", buf, err)
	}
	done := make(chan int, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		done <- a.run([]string{"apply", "--config", e.cfgPath}, &o, &er)
	}()
	select {
	case rc := <-done:
		t.Fatalf("apply finished (rc %d) while another process held the lock", rc)
	case <-time.After(800 * time.Millisecond):
	}
	holder.Process.Kill()
	holder.Wait()
	select {
	case rc := <-done:
		if rc != 0 {
			t.Errorf("apply after the holder was killed: rc=%d", rc)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("apply did not proceed after the holder was killed")
	}
}

// a launch that would make a missing hat folder waits for a running apply, then
// finds what apply made.
func TestM5_LaunchOfAMissingFolderWaitsForTheRecordLock(t *testing.T) {
	e := proveEnv(t)
	fakeProcessTable(t)
	e.rewrite(e.cfgPath, func(s string) string {
		return strings.Replace(s, "  - name: tmp\n", "  - name: fresh\n    class: durable\n  - name: tmp\n", 1)
	})
	old := launchSettleWait
	launchSettleWait = 10 * time.Second
	defer func() { launchSettleWait = old }()
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	done := make(chan int, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		done <- a.run([]string{"launch", "fresh", "--config", e.cfgPath}, &o, &er)
	}()
	select {
	case <-done:
		t.Fatal("launch of a missing folder did not wait for the record lock")
	case <-time.After(600 * time.Millisecond):
	}
	un()
	select {
	case rc := <-done:
		if rc != 0 {
			t.Errorf("launch rc=%d", rc)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("launch did not go on after the lock was let go")
	}
}

// a launch of a hat whose folder exists does not wait at all.
func TestM5_LaunchOfAnExistingFolderDoesNotWait(t *testing.T) {
	e := proveEnv(t)
	fakeProcessTable(t)
	un := lockFolder(t, filepath.Dir(e.cfgPath))
	defer un()
	done := make(chan int, 1)
	go func() {
		a := *e.a
		var o, er bytes.Buffer
		done <- a.run([]string{"launch", "keep", "--config", e.cfgPath}, &o, &er)
	}()
	select {
	case rc := <-done:
		if rc != 0 {
			t.Errorf("launch rc=%d", rc)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("launch waited for a lock it does not need")
	}
}

// A configuration folder that can be written but not listed: a clear message.
func TestL2_UnlistableConfigFolderGivesAClearMessage(t *testing.T) {
	e := proveEnv(t)
	dir := filepath.Dir(e.cfgPath)
	os.Chmod(dir, 0o300)
	defer os.Chmod(dir, 0o700)
	rc, _, er := e.run("apply", "--config", e.cfgPath)
	if rc != 0 && !strings.Contains(er, "cannot be opened for locking") {
		t.Errorf("rc=%d err=%q", rc, er)
	}
}
