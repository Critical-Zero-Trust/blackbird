package hats

// The install record: the re-read of the record before each write has two checks, and
// each has a test in which only it decides.

import (
	"os"
	"strings"
	"testing"
)

func midRunRecord(t *testing.T, raw string) (rc int, er string, after, written string) {
	t.Helper()
	e := applyEnv(t)
	n := 0
	e.a.beforeRecord = func(f, m []string) {
		n++
		if n == 2 { // another program replaces the record between this run's writes
			written = strings.ReplaceAll(raw, "@ROOT@", e.root)
			os.WriteFile(e.recPath(), []byte(written), 0o600)
		}
	}
	rc, _, er = e.run("apply", "--config", e.cfgPath)
	b, _ := os.ReadFile(e.recPath())
	return rc, er, string(b), written
}

// The re-read record must match this installation and root (the Matches check).
func TestRound3_RereadRecordOfAnotherInstallationIsRefused(t *testing.T) {
	raw := `{"version":1,"installation_id":"another-installation","profiles_root":"@ROOT@","folders":[],"markers":[]}`
	rc, er, after, written := midRunRecord(t, raw)
	if rc != 1 || !strings.Contains(er, "cannot be used") {
		t.Fatalf("rc=%d err=%q", rc, er)
	}
	if after != written {
		t.Errorf("the record was overwritten: %q", after)
	}
}

// A record that cannot be read on the re-read (the load error) stops the run and is
// not overwritten.
func TestRound3_RereadRecordThatCannotBeReadIsNotOverwritten(t *testing.T) {
	raw := `{this is not json`
	rc, er, after, written := midRunRecord(t, raw)
	if rc != 1 || er == "" {
		t.Fatalf("rc=%d err=%q", rc, er)
	}
	if after != written {
		t.Errorf("the record was overwritten: %q", after)
	}
}

// The behaviour page states the two accepted residuals with their figures and the rule for
// what is recorded.
func TestRound3_ReadmeStatesResidualsWithFigures(t *testing.T) {
	b, err := readDoc("docs/reference/behaviour.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2 to 78 of 300", "7 to 57 of 150", "1 to 11 of 300", "9 to 18 of 300", "depending on host load", "a marker this run did not write", "candidates, not proof", "verify each entry itself", "is NOT recorded"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/reference/behaviour.md lacks %q", want)
		}
	}
}
