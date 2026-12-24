package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences the proof program prints, read from the real functions.

func TestRunUsageSentences(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"nothing given", nil, "proof: --out and --workdir are required\n"},
		{"only out", []string{"--out", "x"}, "proof: --out and --workdir are required\n"},
		{"bad runner", []string{"--runner", "laptop", "--out", "x", "--workdir", "y"}, "proof: --runner must be github-hosted, clean-machine or user\n"},
		{"no such program", []string{"--blackbird", filepath.Join(t.TempDir(), "absent"), "--out", "x", "--workdir", "y"}, " is not a program file\n"},
		{"a folder is not a program", []string{"--blackbird", t.TempDir(), "--out", "x", "--workdir", "y"}, " is not a program file\n"},
	} {
		var out, errb bytes.Buffer
		code := run(c.args, &out, &errb)
		if code != 2 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q, want it to hold %q", c.name, code, errb.String(), c.want)
		}
	}
	// control: a valid runner passes the runner check (the run then stops later, on the program)
	var out, errb bytes.Buffer
	run([]string{"--runner", "user", "--blackbird", filepath.Join(t.TempDir(), "absent"), "--out", "x", "--workdir", "y"}, &out, &errb)
	if strings.Contains(errb.String(), "--runner must be") {
		t.Errorf("control: %q", errb.String())
	}
}

func TestValidateEvidenceSentences(t *testing.T) {
	f := newFake(t)
	ev, _ := runScenario(f, testSettings(), testEnv(f))
	good := ev[0]
	id := good.PropertyID
	for _, c := range []struct {
		name string
		mod  func(*Evidence)
		want string
	}{
		{"schema", func(e *Evidence) { e.SchemaVersion = 2 }, id + ": schema_version must be 1"},
		{"empty field", func(e *Evidence) { e.Environment.Browser = "" }, id + ": field browser is empty"},
		{"result", func(e *Evidence) { e.Result = "maybe" }, id + ": unknown result \"maybe\""},
		{"control", func(e *Evidence) { e.Control.Result = "unknown" }, id + ": unknown negative_control result \"unknown\""},
		{"verdict", func(e *Evidence) { e.Verdict = verdNot }, id + ": verdict \"" + verdNot + "\" disagrees with the derivation"},
		{"runner", func(e *Evidence) { e.Environment.Runner = "laptop" }, id + ": unknown runner \"laptop\""},
		{"time", func(e *Evidence) { e.StartedAt = "yesterday" }, id + ": started_at and finished_at must be UTC RFC 3339"},
		{"detail", func(e *Evidence) { e.Detail = nil }, id + ": detail must be an array"},
		{"path", func(e *Evidence) { e.Detail = []string{"see some/path/file"} }, id + ": a field holds a path separator, so it may name a path: \"see some/path/file\""},
	} {
		e := good
		c.mod(&e)
		err := validateEvidence(e)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	if err := validateEvidence(good); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestQuitNeverGoingNamesTheFolderStateSentence(t *testing.T) {
	w, d, _ := newQuitWorld(t)
	err := d.Quit(w.folder)
	if err == nil || !strings.Contains(err.Error(), "the browser on one folder did not exit within 300ms after a normal quit and SIGTERM") {
		t.Fatalf("got %v", err)
	}
}

// With no ps program on the search path the process table cannot be read.
func TestListProcsWithoutPsSaysSo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := listProcs()
	if err == nil || !strings.HasPrefix(err.Error(), "cannot read the process table: ") {
		t.Fatalf("got %v", err)
	}
}

// A process id that no running program has: the normal quit is refused and the sentence says
// which process and that the script failed. The id is far above any id the system hands out.
func TestOsTerminateOfAProcessThatDoesNotExistSaysSo(t *testing.T) {
	err := osTerminate(2000000000)
	if err == nil || !strings.Contains(err.Error(), "normal quit of process 2000000000") || !strings.Contains(err.Error(), "no application with that process id") {
		t.Fatalf("got %v", err)
	}
}
