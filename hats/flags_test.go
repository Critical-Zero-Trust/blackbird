package hats

// A launch flag repeated by name is not refused (a 0.1 file that repeats one keeps
// working): plan, prove and launch name each flag that is dropped and where it was.
// Which flag counts is unchanged: the first, the general list before a hat's own.

import (
	"strings"
	"testing"
)

func repeatedFlagsEnv(t *testing.T, general, keep string) *env {
	t.Helper()
	e := newEnv(t)
	e.writeConfig("  launch_flags: " + general + "\n")
	if keep != "" {
		e.rewrite(e.cfgPath, func(s string) string {
			return strings.Replace(s, "  - name: keep\n    class: durable\n", "  - name: keep\n    class: durable\n    launch_flags: "+keep+"\n", 1)
		})
	}
	return e
}

var droppedLines = []string{
	`warning: browser.launch_flags: "--lang=de" is not passed: a flag named --lang comes earlier in browser.launch_flags, and the first one counts`,
	`warning: browser.launch_flags: "--no-first-run" is not passed: hats always passes --no-first-run itself`,
	`warning: hat "keep" launch_flags: "--lang=fr" is not passed: browser.launch_flags already has a flag named --lang, and the general one counts`,
	`warning: hat "keep" launch_flags: "--proxy-server=b" is not passed: a flag named --proxy-server comes earlier in this hat's launch_flags, and the first one counts`,
}

func TestRepeatedLaunchFlagsAreNamed(t *testing.T) {
	e := repeatedFlagsEnv(t, `["--lang=en", "--lang=de", "--no-first-run"]`, `["--lang=fr", "--proxy-server=a", "--proxy-server=b"]`)
	for _, cmd := range []string{"plan", "prove", "launch"} {
		_, _, errs := e.run(cmd, "--config", e.cfgPath)
		for _, l := range droppedLines {
			want := "blackbird hats " + cmd + ": " + l + "\n"
			if n := strings.Count(errs, want); n != 1 {
				t.Errorf("%s: the line %q is there %d times, want once; stderr:\n%s", cmd, want, n, errs)
			}
		}
		if n := strings.Count(errs, "warning:"); n != len(droppedLines) {
			t.Errorf("%s: %d warnings, want %d; stderr:\n%s", cmd, n, len(droppedLines), errs)
		}
	}
	// Which flag counts is unchanged: the first of each name, the general list first.
	args := strings.Join(readArgs(t, e), "\n") + "\n"
	for _, f := range []string{"--lang=en", "--proxy-server=a"} {
		if !strings.Contains(args, f+"\n") {
			t.Errorf("the kept flag %s is not passed: %q", f, args)
		}
	}
	for _, f := range []string{"--lang=de", "--lang=fr", "--proxy-server=b"} {
		if strings.Contains(args, f+"\n") {
			t.Errorf("the dropped flag %s is passed: %q", f, args)
		}
	}
	if n := strings.Count(args, "--no-first-run\n"); n != 1 {
		t.Errorf("--no-first-run passed %d times", n)
	}
}

// launch of another hat names only the general list's dropped flags.
func TestRepeatedLaunchFlagsLaunchNamesOnlyItsHat(t *testing.T) {
	e := repeatedFlagsEnv(t, `["--lang=en", "--lang=de", "--no-first-run"]`, `["--lang=fr", "--proxy-server=a", "--proxy-server=b"]`)
	rc, _, errs := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("launch tmp: rc=%d %s", rc, errs)
	}
	if n := strings.Count(errs, "warning:"); n != 2 || strings.Contains(errs, `hat "keep"`) {
		t.Errorf("launch tmp: want the two general warnings only; stderr:\n%s", errs)
	}
}

// Control: each flag once, in either list, gives no warning; so the checks above can fail.
func TestLaunchFlagsOnceGiveNoWarning(t *testing.T) {
	e := repeatedFlagsEnv(t, `["--lang=en"]`, `["--proxy-server=a"]`)
	for _, cmd := range []string{"plan", "prove", "launch"} {
		_, _, errs := e.run(cmd, "--config", e.cfgPath)
		if strings.Contains(errs, "warning") {
			t.Errorf("%s with no repeated flag warned:\n%s", cmd, errs)
		}
	}
	args := strings.Join(readArgs(t, e), "\n") + "\n"
	if !strings.Contains(args, "--lang=en\n") || !strings.Contains(args, "--proxy-server=a\n") {
		t.Errorf("flags not passed: %q", args)
	}
}
