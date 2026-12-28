package hats

// `blackbird hats remove` and Chrome's lock: a lock left by a browser whose process is
// gone does not refuse the removal; a lock naming a running process, a lock that cannot
// be understood, a lock naming another computer and a process table that shows the
// folder all still refuse. And `remove` on a throwaway hat: the data the last session
// left is removed with the checks a durable hat gets, and a folder that holds only its
// marker is reported as nothing to remove. The production lock check runs (no InUse
// stand-in); the process table is a stand-in, so no ps is read and no browser is started.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// goneProcessID returns the id of a process that ran and was reaped, so that no process
// has it (checked; ids are reused only after the whole range wrapped).
func goneProcessID(t *testing.T) int {
	t.Helper()
	for i := 0; i < 5; i++ {
		c := exec.Command("/usr/bin/true")
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
		pid := c.Process.Pid
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return pid
		}
	}
	t.Fatal("no gone process id found")
	return 0
}

func thisHost(t *testing.T) string {
	t.Helper()
	h, err := os.Hostname()
	if err != nil || h == "" {
		t.Skipf("this computer's name cannot be read: %v", err)
	}
	return h
}

// productionCheck drops the InUse stand-in and gives the production check a process
// table, table.
func productionCheck(t *testing.T, e *env, table string) {
	t.Helper()
	e.a.removeOpts.InUse = nil
	restore := browser.SetProcessTable(func() (string, error) { return table, nil })
	t.Cleanup(restore)
}

const quietTable = "  1 /sbin/launchd\n"

func (e *env) tmp() string { return filepath.Join(e.root, "hat-tmp") }

// A crashed browser's lock (this computer, a process that is gone) and no process using
// the folder: the dry run passes and the removal deletes the hat, lock and all.
func TestRemoveLockOfAGoneProcessDoesNotRefuse(t *testing.T) {
	e := removeEnv(t)
	productionCheck(t, e, quietTable)
	lock := filepath.Join(e.keep(), "SingletonLock")
	if err := os.Symlink(thisHost(t)+"-"+strconv.Itoa(goneProcessID(t)), lock); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	if rc, out, er := e.rm("keep", "--dry-run"); rc != 0 || !strings.Contains(out, "dry run") {
		t.Fatalf("dry run: rc=%d out=%q err=%q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Fatal("--dry-run changed the tree")
	}
	if rc, out, er := e.rm("keep", "--yes"); rc != 0 || !strings.Contains(out, `removed the profile data of hat "keep"`) {
		t.Fatalf("remove: rc=%d out=%q err=%q", rc, out, er)
	}
	if exists(e.keep()) {
		t.Error("the hat folder is still there")
	}
	if !exists(e.tmp()) {
		t.Error("the other hat's folder was removed")
	}
}

// Every lock that may belong to a running browser, and a process table that shows the
// folder, still refuse; nothing is changed and the message says why.
func TestRemoveLockAndProcessTableRefusals(t *testing.T) {
	host := thisHost(t)
	gone := strconv.Itoa(goneProcessID(t))
	cases := []struct {
		name, lock, table, want string
	}{
		{"lock names a running process", host + "-" + strconv.Itoa(os.Getpid()), quietTable, "names a running process"},
		{"lock cannot be understood", host + "-not-a-number", quietTable, "could not be read or understood"},
		{"lock has no process id at all", "nodash", quietTable, "could not be read or understood"},
		{"lock names another computer", "other-computer.invalid-" + gone, quietTable, "names another computer"},
		{"process table shows the folder", "", "", "the browser is running"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := removeEnv(t)
			table := c.table
			if table == "" {
				table = quietTable + "  4242 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir=" + e.keep() + " --no-first-run\n"
			}
			productionCheck(t, e, table)
			if c.lock != "" {
				if err := os.Symlink(c.lock, filepath.Join(e.keep(), "SingletonLock")); err != nil {
					t.Fatal(err)
				}
			}
			refused(t, e, c.want, "keep", "--dry-run")
			refused(t, e, c.want, "keep", "--yes")
		})
	}
}

// The control of the case above: the same table without the folder does not refuse.
func TestRemoveProcessTableWithoutTheFolderDoesNotRefuse(t *testing.T) {
	e := removeEnv(t)
	productionCheck(t, e, quietTable+"  4242 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir="+e.keep()+"-other --no-first-run\n")
	if rc, out, er := e.rm("keep", "--yes"); rc != 0 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
}

// A throwaway hat with the last session's data: --dry-run lists it and changes nothing;
// --yes removes the folder and marker and nothing else, and drops them from the record.
func TestRemoveThrowawayHatRemovesTheLastSessionsData(t *testing.T) {
	e := removeEnv(t)
	productionCheck(t, e, quietTable)
	before := treeState(t, e.base())
	rc, out, er := e.rm("tmp", "--dry-run")
	if rc != 0 || !strings.Contains(out, "dry run") || !strings.Contains(out, e.tmp()) || !strings.Contains(out, "last session") {
		t.Fatalf("dry run: rc=%d out=%q err=%q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Fatal("--dry-run changed the tree")
	}
	keepBefore := treeState(t, e.keep())
	foreign := treeState(t, filepath.Join(e.root, "foreign.txt"))
	rc, out, er = e.rm("tmp", "--yes")
	if rc != 0 || !strings.Contains(out, `removed the data the last session left in throwaway hat "tmp"`) || !strings.Contains(out, e.tmp()) {
		t.Fatalf("remove: rc=%d out=%q err=%q", rc, out, er)
	}
	if exists(e.tmp()) {
		t.Error("the throwaway hat's folder is still there")
	}
	if treeState(t, e.keep()) != keepBefore || treeState(t, filepath.Join(e.root, "foreign.txt")) != foreign {
		t.Error("something outside the throwaway hat's folder changed")
	}
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(append([]string{}, rec.Folders...), rec.Markers...) {
		if strings.HasPrefix(p, e.tmp()) {
			t.Errorf("the record still lists %s", p)
		}
	}
	// Removed again: no folder, nothing to do.
	if rc, out, _ := e.rm("tmp", "--yes"); rc != 0 || !strings.Contains(out, "nothing to do") {
		t.Errorf("second remove: rc=%d out=%q", rc, out)
	}
}

// The typed-name question is asked for a throwaway hat as for a durable one.
func TestRemoveThrowawayHatAsksForTheName(t *testing.T) {
	e := removeEnv(t)
	e.a.isTerminal = func() bool { return true }
	e.a.stdin = strings.NewReader("keep\n")
	before := treeState(t, e.base())
	if rc, _, er := e.rm("tmp"); rc == 0 || !strings.Contains(er, "does not match") {
		t.Fatalf("a wrong name: rc=%d err=%q", rc, er)
	}
	if treeState(t, e.base()) != before {
		t.Fatal("a wrong name changed the tree")
	}
	e.a.stdin = strings.NewReader("tmp\n")
	rc, out, er := e.rm("tmp")
	if rc != 0 || !strings.Contains(out, `throwaway hat "tmp"`) || !strings.Contains(out, "type the hat name") {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	if exists(e.tmp()) {
		t.Error("the throwaway hat's folder is still there")
	}
}

// Every refusal a durable hat has holds for a throwaway hat: no marker, another
// installation's or another hat's marker, a running browser (stand-in, a live lock and a
// process table showing the folder), a nested marker.
func TestRemoveThrowawayHatKeepsEveryRefusal(t *testing.T) {
	cases := map[string]func(t *testing.T, e *env) string{
		"no marker": func(t *testing.T, e *env) string {
			if err := os.Remove(filepath.Join(e.tmp(), browser.ProfileMarkerName)); err != nil {
				t.Fatal(err)
			}
			return "no ownership marker"
		},
		"another installation's marker": func(t *testing.T, e *env) string {
			m := filepath.Join(e.tmp(), browser.ProfileMarkerName)
			b, _ := os.ReadFile(m)
			nb := strings.Replace(string(b), testInstallationID, "ffffffffffffffffffffffffffffffff", 1)
			if nb == string(b) {
				t.Fatal("marker holds no installation id")
			}
			if err := os.WriteFile(m, []byte(nb), 0o600); err != nil {
				t.Fatal(err)
			}
			return "nothing was removed"
		},
		"a durable marker": func(t *testing.T, e *env) string {
			m := filepath.Join(e.tmp(), browser.ProfileMarkerName)
			b, _ := os.ReadFile(m)
			nb := strings.Replace(string(b), `"throwaway"`, `"durable"`, 1)
			if nb == string(b) {
				t.Fatal("marker holds no class")
			}
			if err := os.WriteFile(m, []byte(nb), 0o600); err != nil {
				t.Fatal(err)
			}
			return "nothing was removed"
		},
		"running browser (stand-in)": func(t *testing.T, e *env) string {
			e.a.removeOpts.InUse = func(string, *os.Root) bool { return true }
			return "browser is running"
		},
		"lock names a running process": func(t *testing.T, e *env) string {
			productionCheck(t, e, quietTable)
			if err := os.Symlink(thisHost(t)+"-"+strconv.Itoa(os.Getpid()), filepath.Join(e.tmp(), "SingletonLock")); err != nil {
				t.Fatal(err)
			}
			return "names a running process"
		},
		"process table shows the folder": func(t *testing.T, e *env) string {
			productionCheck(t, e, quietTable+"  4242 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir="+e.tmp()+"\n")
			return "browser is running"
		},
		"nested profiles root": func(t *testing.T, e *env) string {
			n := filepath.Join(e.tmp(), "inner", browser.RootMarkerName)
			if err := os.MkdirAll(filepath.Dir(n), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(n, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			return "another profiles root or profile"
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := removeEnv(t)
			want := setup(t, e)
			refused(t, e, want, "tmp", "--dry-run")
			refused(t, e, want, "tmp", "--yes")
		})
	}
}

// A throwaway hat whose folder holds only its marker: nothing to remove, exit 0, the
// folder and marker kept.
func TestRemoveThrowawayHatWithOnlyItsMarkerHasNothingToRemove(t *testing.T) {
	e := removeEnv(t)
	productionCheck(t, e, quietTable)
	ents, err := os.ReadDir(e.tmp())
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range ents {
		if en.Name() != browser.ProfileMarkerName {
			if err := os.RemoveAll(filepath.Join(e.tmp(), en.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := treeState(t, e.base())
	// The message says what was looked at (the hat's folder) and nothing more: Chrome may keep
	// data of the hat elsewhere (its disk cache), which remove does not look at.
	want := "nothing to remove: the folder of throwaway hat \"tmp\" holds only its ownership marker (" + e.tmp() + ")\n"
	for _, args := range [][]string{{"tmp", "--dry-run"}, {"tmp", "--yes"}} {
		rc, out, er := e.rm(args...)
		if rc != 0 || !strings.HasSuffix(out, want) || strings.Contains(out, "removed the") || strings.Contains(out, "on disk") {
			t.Errorf("%v: rc=%d out=%q err=%q, want the output to end with %q", args, rc, out, er, want)
		}
	}
	if treeState(t, e.base()) != before {
		t.Error("the tree changed")
	}
	if !exists(filepath.Join(e.tmp(), browser.ProfileMarkerName)) {
		t.Error("the marker was removed")
	}
}
