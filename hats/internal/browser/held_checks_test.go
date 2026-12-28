package browser

// Letters whose lower case is ASCII, remove's two checks tested
// apart, the check after the folder is set aside (launch and reap), a lock that cannot
// be looked at, long command lines, and /bin/ps. Temp folders only; ps is replaced.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Letters whose lower case is plain ASCII: U+0130 and U+212A. ps without a locale prints
// the bytes escaped (the text below is what the real ps printed for them).
func TestTextRule_LettersThatLowerCaseToAscii(t *testing.T) {
	for _, c := range []struct{ name, dirPart, psPart string }{
		{"dotted capital I", "İstanbul", "M-DM-0stanbul"},
		{"kelvin sign", "Kelvin", "M-bM-^DM-*elvin"},
	} {
		dir := "/b/" + c.dirPart + "/hat-tmp"
		if !profileTextHeld(fl("/b/"+c.psPart+"/hat-tmp")+"\n", dir) {
			t.Errorf("%s: escaped spelling not held", c.name)
		}
		if profileTextHeld(fl("/z/other")+"\n", dir) {
			t.Errorf("%s: unrelated value held", c.name)
		}
	}
}

// The same letters through Launch and ReapThrowaway, with no lock in the folder.
func TestLettersThatLowerCaseToAscii_LaunchAndReap(t *testing.T) {
	for _, c := range []struct{ name, dirPart, psPart string }{
		{"dotted capital I", "İstanbul", "M-DM-0stanbul"},
		{"kelvin sign", "Kelvin", "M-bM-^DM-*elvin"},
	} {
		base := filepath.Join(t.TempDir(), c.dirPart, "Application Support", fullTestNames().LegacyFolder)
		dir := filepath.Join(base, "scratch")
		if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range sessionMarkers {
			_ = os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
		}
		_ = os.Remove(filepath.Join(dir, "SingletonLock"))
		table := fl(strings.Replace(dir, c.dirPart, c.psPart, 1)) + "\n"
		if emptied, _ := launchWithTable(t, dir, table, nil); emptied {
			t.Errorf("%s: launch emptied a folder that may be open", c.name)
		}
		if reapAt(t, dir, table, nil) == false {
			t.Errorf("%s: reap deleted a folder that may be open", c.name)
		}
	}
}

// reapAt reaps the one throwaway hat whose folder is dir (legacy layout) and reports
// whether its MARK file survived. The folder must hold a MARK file or none is made.
func reapAt(t *testing.T, dir, table string, psErr error) (kept bool) {
	t.Helper()
	tempHome(t)
	if err := os.WriteFile(filepath.Join(dir, "MARK"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	psCommandLines = func() (string, error) { return table, psErr }
	cfg := Config{Names: testNames, Hats: []Hat{{Name: "scratch", Durability: "throwaway", ProfileDir: dir}}}
	ReapThrowaway(cfg, Deps{}, nil)
	_, err := os.Stat(filepath.Join(dir, "MARK"))
	return err == nil
}

// remove, with no InUse stand-in: only the process table shows the hat is open.
func TestRemoveHat_OnlyTheProcessTableShowsIt(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	psCommandLines = func() (string, error) { return fl(f.dir) + "\n", nil }
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{}); err == nil {
		t.Fatal("removed a hat that the process table shows open")
	}
	survives(t, f.victim, "table only")
	// control: an empty table and no lock removes it
	psCommandLines = func() (string, error) { return "\n", nil }
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{}); err != nil {
		t.Fatalf("control: %v", err)
	}
}

// remove, with no InUse stand-in: only a lock shows it. A dead process's lock counts
// too (remove refuses any lock); the readable, empty table says nothing.
func TestRemoveHat_OnlyTheLockShowsIt(t *testing.T) {
	for name, text := range map[string]string{
		"live":       "host-" + strconv.Itoa(os.Getpid()),
		"dead":       "host-" + strconv.Itoa(deadPid(t)),
		"unparsable": "garbage",
	} {
		f, cfg := removeFixture(t, "durable")
		old := psCommandLines
		psCommandLines = func() (string, error) { return "\n", nil }
		lockAt(t, f.dir, text)
		if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{}); err == nil {
			t.Errorf("%s lock: removed a hat that holds a lock", name)
		}
		survives(t, f.victim, name)
		psCommandLines = old
	}
}

// A lock that cannot be looked at counts as held (marker flush and remove), not as absent.
func TestLockHeld_UnreadableFolderCountsAsHeld(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if lockHeld(root) {
		t.Fatal("control: no lock was reported as held")
	}
	if err := os.Chmod(dir, 0o600); err != nil { // no search permission
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if os.Geteuid() == 0 {
		t.Skip("root can look anywhere")
	}
	if !lockHeld(root) {
		t.Error("a lock that cannot be looked at counted as absent")
	}
	if h, why := lockHeldAt(dir); !h || why != heldLockOdd {
		t.Errorf("lockHeldAt = %v %q", h, why)
	}
}

func TestLockReasons_SayWhatWasSeen(t *testing.T) {
	d := t.TempDir()
	lockAt(t, d, "host-"+strconv.Itoa(os.Getpid()))
	h, why := lockHeldAt(d)
	if !h || !strings.Contains(why, "names a running process") || !strings.Contains(why, strconv.Itoa(os.Getpid())) {
		t.Errorf("live: %v %q", h, why)
	}
	d2 := t.TempDir()
	lockAt(t, d2, "garbage")
	if h, why := lockHeldAt(d2); !h || why != heldLockOdd || !strings.Contains(why, "could not be read or understood") || strings.Contains(why, "is running") {
		t.Errorf("odd: %v %q", h, why)
	}
}

// The check after the rename: a browser that starts between the first check and the
// rename shows in the folder that was set aside. Managed root, through Launch and reap.
func TestAfterRename_ManagedRoot(t *testing.T) {
	for _, via := range []string{"lock", "table"} {
		for _, entry := range []string{"launch", "reap"} {
			f := newIDFixture(t, "throwaway", markerBody(2, testInstallationID, "root", ""), markerBody(2, testInstallationID, "profile", "throwaway"))
			cfg := f.cfg(testInstallationID, false)
			stubLaunchSeams(t)
			o := removeSeamAfterRename
			t.Cleanup(func() { removeSeamAfterRename = o })
			started := false
			removeSeamAfterRename = func(tomb string) {
				if via == "lock" {
					lockAt(t, filepath.Join(f.root, tomb), "host-"+strconv.Itoa(os.Getpid()))
				} else {
					started = true
					launchProfileInUse = func(string) (bool, string) { return true, heldRunning }
				}
			}
			var notes []string
			var err error
			if entry == "launch" {
				err = Launch(context.Background(), cfg, Deps{Notice: func(m string) { notes = append(notes, m) }}, "tmp", "")
			} else {
				ReapThrowaway(cfg, Deps{}, func(string) bool { return started })
			}
			removeSeamAfterRename = o
			if err != nil {
				t.Errorf("%s/%s: %v", via, entry, err)
			}
			survives(t, f.victim, via+"/"+entry)
			if entry == "launch" && (len(notes) != 1 || !strings.Contains(notes[0], "started while it was being emptied")) {
				t.Errorf("%s: notes %q", via, notes)
			}
		}
	}
}

// When the old name is taken again the folder cannot be put back: nothing is deleted,
// it stays set aside, and launch fails with a notice naming it.
func TestAfterRename_NameTakenKeepsSetAsideFolder(t *testing.T) {
	f := newIDFixture(t, "throwaway", markerBody(2, testInstallationID, "root", ""), markerBody(2, testInstallationID, "profile", "throwaway"))
	cfg := f.cfg(testInstallationID, false)
	stubLaunchSeams(t)
	o := removeSeamAfterRename
	t.Cleanup(func() { removeSeamAfterRename = o })
	var tombName string
	removeSeamAfterRename = func(tomb string) {
		tombName = tomb
		lockAt(t, filepath.Join(f.root, tomb), "host-"+strconv.Itoa(os.Getpid()))
		if err := os.Mkdir(f.dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var notes []string
	err := Launch(context.Background(), cfg, Deps{Notice: func(m string) { notes = append(notes, m) }}, "tmp", "")
	if err == nil || !strings.Contains(err.Error(), tombName) {
		t.Fatalf("err = %v, want one naming %q", err, tombName)
	}
	if _, serr := os.Stat(filepath.Join(f.root, tombName, "victim")); serr != nil {
		t.Errorf("the set-aside folder lost data: %v", serr)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], tombName) {
		t.Errorf("notes %q", notes)
	}
}

// Legacy layout, through Launch and reap.
func TestAfterRename_LegacyFolder(t *testing.T) {
	for _, via := range []string{"lock", "table"} {
		dir, _ := scratchDirs(t)
		_ = os.Remove(filepath.Join(dir, "SingletonLock"))
		o := removeSeamAfterRename
		t.Cleanup(func() { removeSeamAfterRename = o })
		removeSeamAfterRename = func(tomb string) {
			if via == "lock" {
				lockAt(t, filepath.Join(filepath.Dir(dir), tomb), "host-"+strconv.Itoa(os.Getpid()))
			} else {
				psCommandLines = func() (string, error) { return fl(dir) + "\n", nil }
			}
		}
		emptied, notes := launchWithTable(t, dir, "\n", nil)
		removeSeamAfterRename = o
		if emptied || len(notes) != 1 {
			t.Errorf("%s: emptied=%v notes=%q", via, emptied, notes)
		}
		if _, err := os.Stat(filepath.Join(dir, "Default")); err != nil {
			t.Errorf("%s: folder not back: %v", via, err)
		}
	}
}

// A very long command line is judged quickly and counts as held.
func TestTextRule_VeryLongLineIsHeldQuickly(t *testing.T) {
	line := "c --user-data-dir=/z/other " + strings.Repeat("--user-data-dir=/q/ ", 20000) + strings.Repeat("a ", 100000)
	start := time.Now()
	if !profileTextHeld(line+"\n", "/b/scratch") {
		t.Error("an unjudgeable line was not held")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("took %v", d)
	}
	long := "c --user-data-dir=/z/other " + strings.Repeat("x ", 200000)
	fi, _ := os.Stat(t.TempDir())
	start = time.Now()
	if !aliasHeldIn(long, fi) {
		t.Error("alias: an unjudgeable line was not held")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("alias took %v", d)
	}
}

func TestTextRule_DotValueWithShellTail(t *testing.T) {
	for _, tail := range []string{";true", "\t--x", ")", "\"'"} {
		if !profileTextHeld(fl("/b/scratch-old/../scratch"+tail)+"\n", "/b/scratch") {
			t.Errorf("tail %q: not held", tail)
		}
	}
	if profileTextHeld(fl("/b/scratch-old/../scratch2")+"\n", "/b/scratch") {
		t.Error("a longer name reached through dot segments was held")
	}
}

func TestPsIsCalledByFullPath(t *testing.T) {
	b, err := os.ReadFile("reap.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `exec.Command("/bin/ps"`) || strings.Contains(string(b), `exec.Command("ps"`) {
		t.Error("ps is not called by its full path")
	}
}
