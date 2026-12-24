package browser

// A throwaway hat is emptied at launch when only a hat with a longer name
// that starts the same is open, and never when the hat itself is open under any
// spelling. The tests drive Launch itself with the process-table seam
// (psCommandLines). See held_test.go for the spellings that answer "held".

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// launchWithTable runs Launch for a throwaway hat named name (folder dir) with ps
// returning table (or err), and reports whether the seeded session files are gone
// (emptied) and the notices Launch raised.
var errTable = errors.New("ps failed")

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// fakeChromeSetup replaces pre-flight and spawn; restored at the end of the test.
func fakeChromeSetup(t *testing.T) {
	t.Helper()
	o1, o2 := launchPreFlight, launchExec
	t.Cleanup(func() { launchPreFlight, launchExec = o1, o2 })
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchExec = func(context.Context, string, ...string) error { return nil }
}

// runLaunchWith launches the throwaway hat "scratch" in dir with d (ps already replaced).
func runLaunchWith(t *testing.T, dir string, d Deps) {
	t.Helper()
	fakeChrome := filepath.Join(t.TempDir(), "Google Chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.BinaryPath = fakeChrome
	cfg.DefaultHat = "scratch"
	cfg.Hats = []Hat{{Name: "scratch", ProfileDir: dir, Durability: "throwaway"}}
	if err := Launch(context.Background(), cfg, d, "scratch", "https://example.test/"); err != nil {
		t.Fatalf("Launch: %v", err)
	}
}

func launchWithTable(t *testing.T, dir, table string, psErr error) (emptied bool, notices []string) {
	t.Helper()
	fakeChromeSetup(t)
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	psCommandLines = func() (string, error) { return table, psErr }
	runLaunchWith(t, dir, Deps{Notice: func(m string) { notices = append(notices, m) }})
	emptied = true
	for _, f := range sessionMarkers {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			emptied = false
		}
	}
	return emptied, notices
}

func scratchDirs(t *testing.T) (dir, base string) {
	t.Helper()
	base = filepath.Join(t.TempDir(), "Application Support", fullTestNames().LegacyFolder)
	dir = filepath.Join(base, "scratch")
	if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range sessionMarkers {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, base
}

func chromeLine(arg string) string { return "/x/Chrome --user-data-dir=" + arg + " --no-first-run" }

func TestLaunchThrowaway_LongerNamedHatOpenStillEmpties(t *testing.T) {
	dir, base := scratchDirs(t)
	emptied, notices := launchWithTable(t, dir, chromeLine(filepath.Join(base, "scratch2"))+"\n", nil)
	if !emptied {
		t.Error("scratch was not emptied while only scratch2 is open")
	}
	if len(notices) != 0 {
		t.Errorf("notice raised although the launch emptied the hat: %v", notices)
	}
}

func TestLaunchThrowaway_OwnFolderOpenKeptAndWarned(t *testing.T) {
	dir, base := scratchDirs(t)
	emptied, notices := launchWithTable(t, dir, chromeLine(dir)+"\n"+chromeLine(filepath.Join(base, "scratch2"))+"\n", nil)
	if emptied {
		t.Fatal("scratch was emptied while it is open")
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "a browser is running") || !strings.Contains(notices[0], "not emptied") {
		t.Errorf("notice = %q", notices)
	}
}

func TestLaunchThrowaway_TableUnreadableKeptAndWarnedWithReason(t *testing.T) {
	dir, _ := scratchDirs(t)
	emptied, notices := launchWithTable(t, dir, "", errors.New("ps failed"))
	if emptied {
		t.Fatal("emptied although the process table could not be read")
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "process table could not be read") {
		t.Errorf("notice = %q", notices)
	}
}

// Every way the end of the value can be unclear keeps the folder.
func TestLaunchThrowaway_AmbiguityKeeps(t *testing.T) {
	cases := map[string]func(dir, link, other string) string{
		"end of line":          func(d, l, o string) string { return "/x/Chrome --user-data-dir=" + d },
		"url follows":          func(d, l, o string) string { return chromeLine(d) + " https://example.test/" },
		"longer name w/ space": func(d, l, o string) string { return "/x/Chrome --user-data-dir=" + d + " 2 --no-first-run" },
		"trailing slash":       func(d, l, o string) string { return chromeLine(d + "/") },
		"trailing dot slash":   func(d, l, o string) string { return chromeLine(d + "/.") },
		"flag quoted":          func(d, l, o string) string { return `/x/Chrome "--user-data-dir=` + d + `" --x` },
		"value double quoted":  func(d, l, o string) string { return `/x/Chrome --user-data-dir="` + d + `" --x` },
		"value single quoted":  func(d, l, o string) string { return `/x/Chrome --user-data-dir='` + d + `' --x` },
		"case variant":         func(d, l, o string) string { return chromeLine(strings.ToUpper(d)) },
		"symlink spelling":     func(d, l, o string) string { return chromeLine(l) },
		"helper process": func(d, l, o string) string {
			return "/x/Chrome Helper (Renderer) --type=renderer --user-data-dir=" + d + " --lang=en"
		},
		"after other hat":   func(d, l, o string) string { return chromeLine(o) + "\n" + chromeLine(d) },
		"shell punctuation": func(d, l, o string) string { return "sh -c '/x/Chrome --user-data-dir=" + d + ";true'" },
		"truncated line":    func(d, l, o string) string { return "/x/Chrome --user-data-dir=" + d[:len(d)-3] },
		"tab follows":       func(d, l, o string) string { return "/x/Chrome --user-data-dir=" + d + "\t--x" },
	}
	for name, mk := range cases {
		fresh, base := scratchDirs(t)
		link := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(fresh, link); err != nil {
			t.Fatal(err)
		}
		tbl := mk(fresh, link, filepath.Join(base, "scratch2"))
		if emptied, _ := launchWithTable(t, fresh, tbl+"\n", nil); emptied {
			t.Errorf("%s: emptied a folder that may be open: %q", name, tbl)
		}
	}
}

// A byte that proves a longer name in the same component lets the launch go on.
func TestProfileTextHeld_LongerNames(t *testing.T) {
	const dir = "/b/scratch"
	for _, longer := range []string{"2", "-2", "_x", ".bak", "A", "+", "é"} {
		if profileTextHeld("c --user-data-dir="+dir+longer+" --x\n", dir) {
			t.Errorf("%q treated as the folder", dir+longer)
		}
	}
	for _, same := range []string{"", " 2", "/", "/.", "\"", "'", ";", ")", "\t", "\x01"} {
		if !profileTextHeld("c --user-data-dir="+dir+same, dir) {
			t.Errorf("%q not treated as the folder", dir+same)
		}
	}
	if profileTextHeld("c --user-data-dir=/b/other\n", dir) || profileTextHeld("", dir) {
		t.Error("unrelated table matched")
	}
	if !profileTextHeld("nothing", "/b/new\nline") || !profileTextHeld("nothing", "") {
		t.Error("a folder name that cannot be judged was not held")
	}
}

// profileInUse keeps its older answers for the inputs the older line answered; only the
// prefix case changed.
func TestProfileInUse_UnchangedAnswers(t *testing.T) {
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	const dir = "/b/hat-g"
	cases := []struct {
		table string
		want  bool
	}{
		{"/x/Chrome --user-data-dir=/b/hat-g --no-first-run", true},
		{"/x/Chrome --user-data-dir=/b/hat-g", true},
		{"/x/Chrome --user-data-dir=/b/hat-h --no-first-run", false},
		{"/bin/zsh", false},
		{"/x/Chrome --user-data-dir=/b/hat-g2 --no-first-run", false}, // the prefix case: was true
	}
	for _, c := range cases {
		psCommandLines = func() (string, error) { return c.table, nil }
		if got := profileInUse(dir); got != c.want {
			t.Errorf("%q: got %v want %v", c.table, got, c.want)
		}
	}
	psCommandLines = func() (string, error) { return "", errors.New("x") }
	if !profileInUse(dir) {
		t.Error("table error must mean in use")
	}
}
