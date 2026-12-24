package hats

// `blackbird hats prove`: prove never opens a path that is not a regular
// file (a named pipe would block it), a folder or marker that cannot be read in the
// walk over undeclared folders is "not checked", a case twin of a folder is not
// passed, the record lookup error is reached with a long path, and two messages are true.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// proveWithDeadline runs prove in the background and waits at most five seconds. If
// prove is blocked opening a named pipe, the test releases it by opening the pipe
// itself (read-write, which never blocks), waits for prove to end, and then fails: no
// goroutine outlives the test and nothing hangs.
func proveWithDeadline(t *testing.T, e *env, fifos ...string) (int, string) {
	t.Helper()
	type res struct {
		rc  int
		out string
	}
	ch := make(chan res, 1)
	go func() {
		rc, out, _ := e.run("prove", "--config", e.cfgPath)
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
		t.Fatalf("prove did not return within 5 seconds: it opened a named pipe")
		return 0, ""
	}
}

func mkfifo(t *testing.T, p string) {
	t.Helper()
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("cannot make a named pipe here: %v", err)
	}
}

// A named pipe at any path prove looks at is a finding or "not checked", never a wait.
func TestProveNeverOpensANonRegularFile(t *testing.T) {
	type tc struct {
		name  string
		place func(t *testing.T, e *env) string // returns the path now holding a pipe
		check string
		want  string // "" accepts anything but pass; "any" accepts any result (not a hang, not a write)
	}
	replace := func(p string) string { os.Remove(p); return p }
	for _, c := range []tc{
		{"the configuration file", func(t *testing.T, e *env) string { return replace(e.cfgPath) }, "config", "FAIL"},
		{"a link to a pipe as the configuration file", func(t *testing.T, e *env) string {
			target := filepath.Join(e.base(), "the-pipe")
			os.Remove(e.cfgPath)
			if err := os.Symlink(target, e.cfgPath); err != nil {
				t.Fatal(err)
			}
			return target
		}, "config", "FAIL"},
		{"the install record", func(t *testing.T, e *env) string { return replace(e.recPath()) }, "install-record", "FAIL"},
		{"the root's marker", func(t *testing.T, e *env) string { return replace(e.markerPath("")) }, "root-marker", ""},
		{"a hat's marker", func(t *testing.T, e *env) string { return replace(e.markerPath("keep")) }, "hat-markers", ""},
		{"the proxy file", func(t *testing.T, e *env) string {
			return replace(filepath.Join(filepath.Dir(e.cfgPath), hatsconfig.ProxyFileName))
		}, "proxy-file", "FAIL"},
		{"a stray marker in an undeclared folder", func(t *testing.T, e *env) string {
			d := filepath.Join(e.root, "hat-stray")
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(d, browser.ProfileMarkerName)
		}, "install-record", "any"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := proveEnv(t)
			p := c.place(t, e)
			mkfifo(t, p)
			rc, out := proveWithDeadline(t, e, p)
			if c.want == "any" {
				// A pipe is not a marker, so the folder is nobody's; the finding is that prove returned.
				return
			}
			if rc == 0 {
				t.Errorf("exit 0 with a pipe at %s\n%s", c.name, out)
			}
			l := lineOf(out, c.check)
			if l == "" || strings.HasPrefix(l, "pass ") {
				t.Errorf("%s: %q is not a finding or 'not checked':\n%s", c.name, l, out)
			}
			if c.want != "" && !strings.HasPrefix(l, c.want+" ") {
				t.Errorf("%s: %q, want %s\n%s", c.name, l, c.want, out)
			}
		})
	}
	t.Run("the configuration check names what was found", func(t *testing.T) {
		e := proveEnv(t)
		os.Remove(e.cfgPath)
		mkfifo(t, e.cfgPath)
		rc, out := proveWithDeadline(t, e, e.cfgPath)
		if rc == 0 || !strings.Contains(lineOf(out, "config"), "named pipe") || !strings.Contains(out, e.cfgPath) {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
}

// In the walk over folders the configuration does not declare, a folder or a
// marker that cannot be read is not known to be someone else's.
func TestProveUndeclaredFolderThatCannotBeRead(t *testing.T) {
	for _, c := range []struct {
		name string
		path func(e *env) string
		dir  bool
	}{
		{"the folder", func(e *env) string { return filepath.Join(e.root, "hat-stray") }, true},
		{"the marker", func(e *env) string { return filepath.Join(e.root, "hat-stray", browser.ProfileMarkerName) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := proveEnv(t)
			addStray(t, e, false)
			p := c.path(e)
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(p, 0o700) })
			skipIfCanReadDespiteMode(t, p, c.dir)
			rc, out, got := proveLoose(t, e)
			l := lineOf(out, "install-record")
			if rc == 0 || got["install-record"] != "not checked" || len(failing(got)) != 0 || !strings.Contains(l, "hat-stray") {
				t.Errorf("rc=%d\n%s", rc, out)
			}
			// Restored, the same folder verifies as this installation's and is a finding.
			os.Chmod(p, 0o700)
			rc, out, got = proveLoose(t, e)
			if rc == 0 || got["install-record"] != "FAIL" {
				t.Errorf("after the mode is restored: rc=%d\n%s", rc, out)
			}
		})
	}
}

// A folder named like another folder of this installation except for case.
func TestProveCaseTwin(t *testing.T) {
	t.Run("hat-X carrying hat x's marker, nothing declared or recorded as x", func(t *testing.T) {
		e := proveEnv(t)
		d := filepath.Join(e.root, "hat-X")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(e.markerPath("keep"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, browser.ProfileMarkerName), []byte(strings.Replace(string(b), `"hat":"keep"`, `"hat":"x"`, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveLoose(t, e)
		if _, err := os.Lstat(filepath.Join(e.root, "hat-x")); err != nil {
			// A volume that distinguishes case: hat-X is a folder of its own, which is not
			// hat x's, so it is not this installation's.
			t.Skip("the volume distinguishes letters' case")
		}
		onlyFailing(t, rc, out, got, "install-record")
		if !strings.Contains(lineOf(out, "install-record"), "hat-X") {
			t.Errorf("the folder is not named:\n%s", out)
		}
	})
	t.Run("a folder named like a recorded one except for case", func(t *testing.T) {
		e := proveEnv(t)
		rec := filepath.Join(e.root, "hat-foo")
		e.writeRecord(func(r *hatsconfig.InstallRecord) {
			r.Add([]string{rec}, []string{filepath.Join(rec, browser.ProfileMarkerName)})
		})
		if err := os.MkdirAll(filepath.Join(e.root, "hat-FOO"), 0o700); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveLoose(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if l := lineOf(out, "install-record"); !strings.Contains(l, "hat-FOO") || !strings.Contains(l, "hat-foo") {
			t.Errorf("the folders are not named:\n%s", out)
		}
	})
	t.Run("a folder named like a declared hat's except for case", func(t *testing.T) {
		e := proveEnv(t)
		twin := filepath.Join(e.root, "hat-KEEP")
		if _, err := os.Lstat(twin); err == nil {
			t.Skip("the volume ignores letters' case: hat-KEEP is hat-keep")
		}
		if err := os.MkdirAll(twin, 0o700); err != nil {
			t.Fatal(err)
		}
		rc, out, got := proveLoose(t, e)
		onlyFailing(t, rc, out, got, "install-record")
		if !strings.Contains(lineOf(out, "install-record"), "hat-KEEP") {
			t.Errorf("the folder is not named:\n%s", out)
		}
	})
}

// The record lookup fails for a reason other than "absent". The configuration is
// at a path of about 1,020 characters; the record's name is 19 characters longer than
// "c", which puts its path past the operating system's limit while Load still works.
func TestProveRecordLookupError(t *testing.T) {
	e := proveEnv(t)
	cfg, err := os.ReadFile(e.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dir := e.base()
	for len(dir)+1+200 < 1018 {
		dir = filepath.Join(dir, strings.Repeat("d", 200))
	}
	dir = filepath.Join(dir, strings.Repeat("e", 1018-len(dir)-1))
	long := filepath.Join(dir, "c")
	if len(long) != 1020 {
		t.Fatalf("path length %d", len(long))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Skipf("cannot make a path this long here: %v", err)
	}
	if err := os.WriteFile(long, cfg, 0o600); err != nil {
		t.Skipf("cannot write a path this long here: %v", err)
	}
	if _, lerr := os.Lstat(hatsconfig.InstallRecordPath(long)); !errors.Is(lerr, syscall.ENAMETOOLONG) {
		t.Skipf("the record's path is not too long on this system (%v)", lerr)
	}
	rc, out, _ := e.run("prove", "--config", long)
	l := lineOf(out, "install-record")
	if rc == 0 || !strings.HasPrefix(l, "not checked ") || !strings.Contains(l, "cannot look at") {
		t.Errorf("rc=%d\n%s", rc, out)
	}
}

// Two messages say what is true.
func TestProveMessagesAreTrue(t *testing.T) {
	t.Run("a proxy section and no proxy file", func(t *testing.T) {
		e := proveEnv(t)
		e.rewrite(e.cfgPath, func(s string) string { return s + roundProxyBlock })
		rc, out, got := proveLoose(t, e)
		l := lineOf(out, "proxy-file")
		if rc != 0 || got["proxy-file"] != "pass" || !strings.Contains(l, "no command writes the file in this version") || strings.Contains(l, "none is required") {
			t.Errorf("rc=%d\n%s", rc, out)
		}
	})
	t.Run("no proxy section and no proxy file", func(t *testing.T) {
		e := proveEnv(t)
		_, out, _ := proveLoose(t, e)
		if l := lineOf(out, "proxy-file"); !strings.Contains(l, "none is required") || strings.Contains(l, "no command writes") {
			t.Errorf("%s", out)
		}
	})
	t.Run("a policy file that is a link, a folder or too large is not called a read failure", func(t *testing.T) {
		e := proveEnv(t)
		e.a.policyState = func() browser.PolicyInfo {
			return browser.PolicyInfo{Exists: true, Err: errors.New("/p.plist is not a regular file")}
		}
		_, out, got := proveLoose(t, e)
		l := lineOf(out, "policy")
		if got["policy"] != "FAIL" || strings.Contains(l, "could not be read") || !strings.Contains(l, "not a usable policy file") {
			t.Errorf("%s", out)
		}
	})
}
