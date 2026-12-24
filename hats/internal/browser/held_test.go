package browser

// The one guard (profileHeld) for every emptying and deletion
// path. The text rule is tested directly (so a broken rule cannot hide behind the
// identity check) and through ReapThrowaway and Launch; Chrome's lock is tested live,
// dead, unparsable, absent. Temp folders only; the process table is replaced.
//
// profileInUse (the text rule alone) still answers as pinned in hat_flush_round3_test.go,
// except that a longer same-prefix name is no longer the folder. Launch and reap ask
// profileHeld, so besides the prefix case they answer "held" for more spellings (quoted,
// case variants, links, dot segments, non-ASCII escapes, a live lock); never "not held"
// where the text rule said held, except the longer-name case.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fl(v string) string { return "/x/Chrome --user-data-dir=" + v + " --no-first-run" }

// The text rule alone, no identity check, no lock.
func TestTextRule_Table(t *testing.T) {
	const d = "/b/scratch"
	held := map[string]string{
		"two flags, longer first":   fl("/b/scratch2") + "\n" + fl(d),
		"two flags, longer last":    fl(d) + "\n" + fl("/b/scratch2"),
		"two flags on one line":     "c --user-data-dir=/b/scratch2 --user-data-dir=" + d,
		"two flags, same line, rev": "c --user-data-dir=" + d + " --user-data-dir=/b/scratch2",
		"double quote value":        `c --user-data-dir="` + d + `" --x`,
		"single quote value":        `c --user-data-dir='` + d + `' --x`,
		"double quote then longer":  `c --user-data-dir="/b/scratch2" --user-data-dir="` + d + `"`,
		"case":                      fl("/B/SCRATCH"),
		"slash":                     fl(d + "/"),
		"slash dot":                 fl(d + "/."),
		"dot segment":               fl("/b/./scratch"),
		"dotdot segment":            fl("/b/scratch-old/../scratch"),
		"dotdot in the middle":      fl("/b/other/../scratch/"),
		"doubled slash":             fl("/b//scratch"),
		"space then number":         fl(d + " 2"),
		"end of line":               "c --user-data-dir=" + d,
		"single dash flag":          "c -user-data-dir=" + d + " --x",
		"punctuation":               "sh -c 'c --user-data-dir=" + d + ";true'",
		"cut off":                   "c --user-data-dir=/b/scra",
		"relative with dots":        fl("../scratch"),
		"dotdot after longer names": fl("/b/scratch2") + " " + fl("/b/x/../scratch"),
	}
	for name, tb := range held {
		if !profileTextHeld(tb+"\n", d) {
			t.Errorf("%s: not held: %q", name, tb)
		}
	}
	notHeld := map[string]string{
		"longer name":           fl("/b/scratch2"),
		"longer dash":           fl("/b/scratch-2"),
		"longer dot":            fl("/b/scratch.bak"),
		"longer name, 2 flags":  fl("/b/scratch2") + "\n" + fl("/b/scratch3"),
		"longer, quoted":        `c --user-data-dir="/b/scratch2" --x`,
		"other folder":          fl("/b/other"),
		"dotdot elsewhere":      fl("/b/scratch2/../other"),
		"relative plain":        fl("hat-g"),
		"empty":                 "",
		"unrelated":             "/bin/zsh -l",
		"longer name with dots": fl("/b/scratch2/./x"),
	}
	for name, tb := range notHeld {
		if profileTextHeld(tb+"\n", d) {
			t.Errorf("%s: held although only another folder is named: %q", name, tb)
		}
	}
}

// A byte that ps uses to print control bytes, or that a shell may put after a path,
// does not prove a longer name.
func TestTextRule_PunctuationAfterNameIsHeld(t *testing.T) {
	for _, c := range []string{`\`, "^", "=", ":", "&", "|", "%", "#", "~", ",", ";", "(", ")", "`", "$", "!", "*", "?", "<", ">"} {
		if !profileTextHeld(fl("/b/scratch"+c+"x")+"\n", "/b/scratch") {
			t.Errorf("%q after the name was taken as proof of a longer name", c)
		}
	}
}

// A configured folder with a trailing slash, or with doubled slashes, is cleaned.
func TestTextRule_ConfiguredSpelling(t *testing.T) {
	if !profileTextHeld(fl("/b/scratch/.")+"\n", "/b/scratch/") {
		t.Error("trailing slash in the configured folder hid a match")
	}
	if !profileTextHeld(fl("/b/scratch")+"\n", "/b//scratch/") {
		t.Error("doubled slash in the configured folder hid a match")
	}
	if profileTextHeld(fl("/b/scratch2")+"\n", "/b/scratch/") {
		t.Error("longer name matched a folder spelled with a trailing slash")
	}
}

// ps prints bytes it cannot show as escapes; the spelling is unknown, so a value that
// starts like the folder up to the first such byte is held.
func TestTextRule_UnknownSpelling(t *testing.T) {
	cases := []struct{ dir, table string }{
		{"/b/Données/hat", fl("/b/DonnM-CM-)es/hat")},
		{"/b/Données/hat", fl("/b/Donn\\303\\251es/hat")},
		{"/b/a\\b", fl("/b/a\\\\b")},
		{"/b/a^b", fl("/b/a^^b")},
		{"/b/s\x7fx", fl("/b/s^?x")},
		{"/b/‍x", fl("/b/M-bM-^@M-^M")},
	}
	for _, c := range cases {
		if !profileTextHeld(c.table+"\n", c.dir) {
			t.Errorf("%q: not held for %q", c.dir, c.table)
		}
	}
	if profileTextHeld(fl("/z/other")+"\n", "/b/Données/hat") {
		t.Error("an unrelated value was held")
	}
	if !profileTextHeld("", "/b/a\x01b") || !profileTextHeld("", "") {
		t.Error("a folder that cannot be shown whole, or an empty one, was not held")
	}
}

func reapOne(t *testing.T, table string, psErr error, mutate func(dir string)) (kept bool) {
	t.Helper()
	tempHome(t)
	dir := filepath.Join(t.TempDir(), "legacy-browser", "scratch")
	if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "MARK"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(dir)
	}
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	tb := table
	psCommandLines = func() (string, error) { return tb, psErr }
	cfg := Config{Names: testNames, Hats: []Hat{{Name: "scratch", Durability: "throwaway", ProfileDir: dir}}}
	ReapThrowaway(cfg, Deps{}, nil)
	_, err := os.Stat(filepath.Join(dir, "MARK"))
	return err == nil
}

// The text rule through reap (which has no Launch-style retry): a table with the
// longer hat first and the hat itself later keeps it; the longer hat alone does not.
func TestReap_TextRuleThroughDefault(t *testing.T) {
	if reapOne(t, fl("/b/scratch2")+"\n", nil, nil) {
		t.Error("reap kept an idle hat because a longer-named hat is open")
	}
	for name, mk := range map[string]func(d string) string{
		"longer first": func(d string) string { return fl(filepath.Join(filepath.Dir(d), "scratch2")) + "\n" + fl(d) + "\n" },
		"longer last":  func(d string) string { return fl(d) + "\n" + fl(filepath.Join(filepath.Dir(d), "scratch2")) + "\n" },
		"quoted":       func(d string) string { return `c --user-data-dir="` + d + `" --x` + "\n" },
		"trailing dot": func(d string) string { return fl(d+"/.") + "\n" },
		"dotdot": func(d string) string {
			return fl(filepath.Join(filepath.Dir(d), "scratch-old", "..", "scratch")) + "\n"
		},
		"case": func(d string) string { return fl(strings.ToUpper(d)) + "\n" },
	} {
		var dirSeen string
		tempHome(t)
		dir := filepath.Join(t.TempDir(), "legacy-browser", "scratch")
		dirSeen = dir
		if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "MARK"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := psCommandLines
		tb := mk(dirSeen)
		psCommandLines = func() (string, error) { return tb, nil }
		cfg := Config{Names: testNames, Hats: []Hat{{Name: "scratch", Durability: "throwaway", ProfileDir: dir}}}
		ReapThrowaway(cfg, Deps{}, nil)
		psCommandLines = old
		if _, err := os.Stat(filepath.Join(dir, "MARK")); err != nil {
			t.Errorf("%s: reap deleted a held folder", name)
		}
	}
}

// Reap with the text rule alone: the configured folder is a link, another process holds
// the target; a case-variant spelling; an unreadable table.
func TestReap_ConfiguredLinkAndUnreadable(t *testing.T) {
	if !reapOne(t, "", errTable, nil) {
		t.Error("reap deleted although the process table could not be read")
	}
}

func lockAt(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.Symlink(text, filepath.Join(dir, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
}

func deadPid(t *testing.T) int {
	t.Helper()
	c := exec.Command("/usr/bin/true")
	if err := c.Run(); err != nil {
		t.Skipf("cannot run a helper process: %v", err)
	}
	return c.Process.Pid
}

// Chrome's SingletonLock link, through reap with an EMPTY process table.
func TestReap_SingletonLock(t *testing.T) {
	self := "host-" + strconv.Itoa(os.Getpid())
	dead := "host-" + strconv.Itoa(deadPid(t))
	cases := []struct {
		name     string
		mutate   func(dir string)
		wantKept bool
	}{
		{"live pid", func(d string) { lockAt(t, d, self) }, true},
		{"dead pid", func(d string) { lockAt(t, d, dead) }, false},
		{"unparsable text", func(d string) { lockAt(t, d, "garbage") }, true},
		{"no pid digits", func(d string) { lockAt(t, d, "host-abc") }, true},
		{"zero pid", func(d string) { lockAt(t, d, "host-0") }, true},
		{"process of another user (EPERM)", func(d string) { lockAt(t, d, "host-1") }, true},
		{"absent", nil, false},
		{"plain file, not a link", func(d string) {
			if err := os.WriteFile(filepath.Join(d, "SingletonLock"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		if got := reapOne(t, "\n", nil, c.mutate); got != c.wantKept {
			t.Errorf("%s: kept=%v want %v", c.name, got, c.wantKept)
		}
	}
}

// The same lock through Launch, with the reason in the notice.
func TestLaunch_SingletonLockLiveKeepsAndSays(t *testing.T) {
	dir, _ := scratchDirs(t)
	_ = os.Remove(filepath.Join(dir, "SingletonLock"))
	lockAt(t, dir, "host-"+strconv.Itoa(os.Getpid()))
	emptied, notes := launchWithTable(t, dir, "\n", nil)
	if emptied || len(notes) != 1 {
		t.Fatalf("emptied=%v notes=%q", emptied, notes)
	}
}

func TestLaunch_SingletonLockDeadEmpties(t *testing.T) {
	dir, _ := scratchDirs(t)
	_ = os.Remove(filepath.Join(dir, "SingletonLock"))
	lockAt(t, dir, "host-"+strconv.Itoa(deadPid(t)))
	emptied, _ := launchWithTable(t, dir, "\n", nil)
	if !emptied {
		t.Fatal("a lock of a process that is gone kept the data")
	}
}

// The notice names the reason of the read that decided, in three distinct wordings.
func TestLaunch_NoticeReasons(t *testing.T) {
	dir, base := scratchDirs(t)
	_ = base
	_, n := launchWithTable(t, dir, fl(dir)+"\n", nil)
	if len(n) != 1 || n[0] != "hat \"scratch\" was not emptied before launch: "+heldRunning+"; it opens with the data of the previous session" {
		t.Errorf("running: %q", n)
	}
	d2, _ := scratchDirs(t)
	_, n = launchWithTable(t, d2, fl(d2+" 2")+"\n", nil)
	if len(n) != 1 || !contains(n[0], heldUnclear) {
		t.Errorf("unclear: %q", n)
	}
	d3, _ := scratchDirs(t)
	_, n = launchWithTable(t, d3, "", errTable)
	if len(n) != 1 || !contains(n[0], heldUnreadable) {
		t.Errorf("unreadable: %q", n)
	}
}

// The table is read once per decision: a first read that fails and a second that
// succeeds must not produce a "running" notice.
func TestLaunch_OneReadPerDecision(t *testing.T) {
	dir, _ := scratchDirs(t)
	fakeChromeSetup(t)
	reads := 0
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	psCommandLines = func() (string, error) {
		reads++
		if reads == 1 {
			return "", errTable
		}
		return fl(dir) + "\n", nil
	}
	var notes []string
	runLaunchWith(t, dir, Deps{Notice: func(m string) { notes = append(notes, m) }})
	if len(notes) != 1 || !contains(notes[0], heldUnreadable) {
		t.Errorf("notice %q did not come from the read that decided", notes)
	}
	if reads != 1 {
		t.Errorf("%d reads for one decision", reads)
	}
}
