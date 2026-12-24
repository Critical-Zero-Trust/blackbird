package browser

// With no logger set the package emits nothing, and every event name starts with the
// configured prefix. The neutral default is "hats."; a program that uses this package
// sets its own through Config.Names.EventPrefix. Events observed here cover launch,
// the throwaway purge, the pre-flight failure and reap, on real files in temporary
// folders.

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func coexistEventRun(t *testing.T, prefix string, log Logger) (launchErr error) {
	t.Helper()
	stubLaunchSeams(t)
	noProcesses(t)
	tempHome(t)
	w2RequireTempHome(t)
	root := newIDFixture(t, "throwaway",
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", "throwaway"))
	cfg := root.cfg(testInstallationID, false)
	cfg.Names.EventPrefix = prefix
	// launch on a throwaway profile that holds data: events "launch.purge" and "launch".
	if err := Launch(context.Background(), cfg, Deps{Log: log}, "tmp", ""); err != nil {
		t.Fatalf("launch: %v", err)
	}
	// reap of a throwaway profile that holds data: "reap.purged".
	plantFile(t, root.victim)
	ReapThrowaway(cfg, Deps{Log: log}, func(string) bool { return false })
	if _, err := os.Stat(root.victim); err == nil {
		t.Fatal("reap did not delete the throwaway profile's data: the fixture exercised nothing")
	}
	// pre-flight failure: "launch.preflight_fail" (the real PreFlight, with a binary
	// path that does not exist and no fallback).
	bad := cfg
	bad.BinaryPath = root.root + "/no-such-browser"
	bad.StrictBinaryPath = true
	hat, _ := bad.Hat("tmp")
	return PreFlight(context.Background(), bad, hat, Deps{Log: log})
}

func TestCoexist_EventNamesCarryOwnPrefixAndNilLoggerIsSilent(t *testing.T) {
	for _, tc := range []struct{ configured, want string }{
		{"", "hats."},                          // the neutral default
		{"example.deploy.", "example.deploy."}, // a configured prefix reaches every event
	} {
		rec := &nameRec{}
		errWith := coexistEventRun(t, tc.configured, rec)
		if len(rec.events) < 3 {
			t.Fatalf("prefix %q: with a logger set the events must arrive, got %v", tc.configured, rec.events)
		}
		seen := map[string]bool{}
		for _, e := range rec.events {
			seen[strings.TrimPrefix(e, tc.want)] = true
			if !strings.HasPrefix(e, tc.want) {
				t.Errorf("prefix %q: event %q does not start with %q", tc.configured, e, tc.want)
			}
		}
		for _, name := range []string{"launch", "launch.preflight_fail", "reap.purged"} {
			if !seen[name] {
				t.Errorf("prefix %q: no %q event among %v: the run did not reach that path", tc.configured, name, rec.events)
			}
		}
		// no logger: same outcome, no panic, and nothing written to standard output,
		// standard error or the log package's sink.
		var errNil error
		w2Silent(t, func() { errNil = coexistEventRun(t, tc.configured, nil) })
		if (errNil == nil) != (errWith == nil) {
			t.Errorf("prefix %q: the outcome differs with no logger: %v vs %v", tc.configured, errNil, errWith)
		}
	}
}

// With no logger the package's own substitute is the no-op logger, so nothing can be
// delivered whatever the call sites do.
func TestCoexist_NilLoggerBecomesTheNoOpLogger(t *testing.T) {
	if _, ok := safeLogger(nil).(NopLogger); !ok {
		t.Errorf("safeLogger(nil) is %T, want NopLogger", safeLogger(nil))
	}
	w2Silent(t, func() {
		l := safeLogger(nil)
		l.Info("x", nil)
		l.Warn("x", nil)
		l.Error("x", nil)
	})
}

// Control: the capture sees what a printing logger writes, so a silent result above is
// not a capture that sees nothing.
func TestCoexist_SilenceCaptureSeesOutput(t *testing.T) {
	for name, fn := range map[string]func(){
		"stdout": func() { os.Stdout.WriteString("x") },
		"stderr": func() { os.Stderr.WriteString("x") },
		"log":    func() { log.Print("x") },
	} {
		if got := w2Capture(t, fn); got == "" {
			t.Errorf("%s: the capture saw nothing", name)
		}
	}
}

// w2HomeInside reports whether home is inside root (a path-element prefix, not a string
// prefix), both resolved. The guard below calls it with the test's own temporary folder.
func w2HomeInside(home, root string) bool {
	h, err1 := filepath.EvalSymlinks(home)
	r, err2 := filepath.EvalSymlinks(root)
	if err1 != nil || err2 != nil || h == "" || r == "" {
		return false
	}
	rel, err := filepath.Rel(r, h)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// w2RequireTempHome fails the test when HOME is not a folder inside this test's own
// temporary folder, so a test that forgot to set a temporary home cannot touch the real
// one even on a plain `go test`.
func w2RequireTempHome(t *testing.T) {
	t.Helper()
	if !w2HomeInside(os.Getenv("HOME"), filepath.Dir(t.TempDir())) {
		t.Fatalf("HOME is not inside this test's temporary folder: refusing to run (it could be the real home)")
	}
}

// The guard itself: a made-up real-looking home, the temporary root itself, a sibling
// that only shares a string prefix, and an empty value are all refused; a folder inside
// the root is accepted.
func TestCoexist_HomeGuardRefusesAnythingOutsideTheTestTempFolder(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "home")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if !w2HomeInside(inside, root) {
		t.Error("a folder inside the temporary root was refused")
	}
	for name, h := range map[string]string{
		"real-looking home": "/home/example-user",
		"the root itself":   root,
		"string-prefix kin": root + "-other",
		"empty":             "",
		"parent":            filepath.Dir(root),
	} {
		if w2HomeInside(h, root) {
			t.Errorf("%s: %q was accepted as inside %q", name, h, root)
		}
	}
	t.Setenv("HOME", "/home/example-user")
	if w2HomeInside(os.Getenv("HOME"), filepath.Dir(t.TempDir())) {
		t.Error("a HOME set to a made-up real home passed the check the guard uses")
	}
}

// w2Silent runs fn and fails the test if anything reaches standard output, standard
// error or the default log package's sink while it runs.
func w2Silent(t *testing.T, fn func()) {
	t.Helper()
	if got := w2Capture(t, fn); got != "" {
		t.Errorf("expected silence, got output: %q", got)
	}
}

// w2Capture returns everything written to standard output, standard error and the
// default log package's sink while fn runs.
func w2Capture(t *testing.T, fn func()) string {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr, oldLog := os.Stdout, os.Stderr, log.Writer()
	os.Stdout, os.Stderr = pw, pw
	log.SetOutput(pw)
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(pr)
		done <- string(b)
	}()
	func() {
		defer func() {
			os.Stdout, os.Stderr = oldOut, oldErr
			log.SetOutput(oldLog)
			pw.Close()
		}()
		fn()
	}()
	out := <-done
	pr.Close()
	return out
}
