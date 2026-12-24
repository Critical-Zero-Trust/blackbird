package browser

// The sweep keeps a folder that may hold a running browser; a
// table that proves nothing means "cannot tell" in the product; reap's own check after
// the rename; the real ps call. Temp folders only; ps is replaced except where noted.

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func sweepFixtureTomb(t *testing.T, name string) (root, tomb string) {
	t.Helper()
	f := newTombFixture(t)
	tomb = filepath.Join(f.root, tombstonePrefix+strings.Repeat(name, 32))
	if err := os.Rename(f.g, tomb); err != nil { // carries its throwaway marker and data
		t.Fatal(err)
	}
	return f.root, tomb
}

func sweepOnce(t *testing.T, root string) (removed, skipped []string) {
	t.Helper()
	rh, err := openManagedRoot(root, managedHomes(), false, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	removed, skipped, _ = sweepTombstones(rh)
	return
}

func TestSweep_KeepsAFolderThatMayHoldARunningBrowser(t *testing.T) {
	old := psCommandLines
	t.Cleanup(func() { psCommandLines = old })
	cases := []struct {
		name  string
		setup func(tomb string)
		table func(tomb string) (string, error)
		swept bool
	}{
		{"dead leftover", nil, func(string) (string, error) { return "/sbin/launchd\n", nil }, true},
		{"dead lock", func(d string) { lockAt(t, d, "host-"+strconv.Itoa(deadPid(t))) }, func(string) (string, error) { return "/sbin/launchd\n", nil }, true},
		{"live lock", func(d string) { lockAt(t, d, "host-"+strconv.Itoa(os.Getpid())) }, func(string) (string, error) { return "/sbin/launchd\n", nil }, false},
		{"unparsable lock", func(d string) { lockAt(t, d, "garbage") }, func(string) (string, error) { return "/sbin/launchd\n", nil }, false},
		{"named in the table", nil, func(d string) (string, error) { return fl(d) + "\n", nil }, false},
		{"table cannot be read", nil, func(string) (string, error) { return "", errors.New("ps failed") }, false},
	}
	for i, c := range cases {
		root, tomb := sweepFixtureTomb(t, string(rune('a'+i)))
		if c.setup != nil {
			c.setup(tomb)
		}
		psCommandLines = func() (string, error) { return c.table(tomb) }
		removed, skipped := sweepOnce(t, root)
		_, statErr := os.Stat(tomb)
		gone := os.IsNotExist(statErr)
		if gone != c.swept || (c.swept && len(removed) != 1) || (!c.swept && len(skipped) != 1) {
			t.Errorf("%s: gone=%v removed=%v skipped=%v, want swept=%v", c.name, gone, removed, skipped, c.swept)
		}
	}
}

// The raw listing is judged before anyone trusts it: a failed call, nothing at all, and
// program names only all mean "cannot tell", so reap and launch delete nothing.
func TestCheckedTable_CannotTell(t *testing.T) {
	self := strings.Join(os.Args, " ")
	if _, err := checkedTable("", errors.New("exit 1")); err == nil {
		t.Error("a failed call was taken for a table")
	}
	if _, err := checkedTable("", nil); err == nil {
		t.Error("an empty listing was taken for 'nobody runs'")
	}
	if _, err := checkedTable("\n  \n", nil); err == nil {
		t.Error("a blank listing was taken for 'nobody runs'")
	}
	names := "/sbin/launchd\n/bin/zsh\n" + filepath.Base(os.Args[0]) + "\n"
	if len(os.Args) > 1 {
		if _, err := checkedTable(names, nil); err == nil {
			t.Error("names only was taken for a table")
		}
	}
	if out, err := checkedTable("/sbin/launchd\n/x/"+self+"\n", nil); err != nil || out == "" {
		t.Errorf("a listing that shows this process was refused: %v", err)
	}
}

// With arguments ps would escape the own-process check is off; an empty listing is still
// "cannot tell" on its own.
func TestCheckedTable_EmptyIsRefusedWithoutTheOwnProcessCheck(t *testing.T) {
	old := os.Args
	os.Args = []string{"/x/pr\u00e9"}
	defer func() { os.Args = old }()
	if _, err := checkedTable("", nil); err == nil {
		t.Error("an empty listing was taken for 'nobody runs'")
	}
	if _, err := checkedTable("/sbin/launchd\n", nil); err != nil {
		t.Errorf("a real listing was refused: %v", err)
	}
}

func TestProductionTable_EveryUnusableListingKeepsTheHat(t *testing.T) {
	for name, raw := range map[string]struct {
		out string
		err error
	}{
		"call fails":   {"", errors.New("ps failed")},
		"returns none": {"", nil},
		"names only":   {"/sbin/launchd\n/bin/zsh\n", nil},
	} {
		if name == "names only" && len(os.Args) < 2 {
			continue
		}
		old, oldExec := psCommandLines, psExec
		// the production function, over a replaced raw listing
		psExec = func() (string, error) { return raw.out, raw.err }
		psCommandLines = func() (string, error) { out, err := psExec(); return checkedTable(out, err) }
		dir, _ := scratchDirs(t)
		_ = os.Remove(filepath.Join(dir, "SingletonLock"))
		tempHome(t)
		psCommandLines = func() (string, error) { out, err := psExec(); return checkedTable(out, err) }
		cfg := Config{Names: testNames, Hats: []Hat{{Name: "scratch", Durability: "throwaway", ProfileDir: dir}}}
		_ = os.WriteFile(filepath.Join(dir, "MARK"), []byte("x"), 0o600)
		ReapThrowaway(cfg, Deps{}, nil)
		if _, err := os.Stat(filepath.Join(dir, "MARK")); err != nil {
			t.Errorf("%s: reap deleted on a table that proves nothing", name)
		}
		psCommandLines, psExec = old, oldExec
	}
}

// The real call, in a process that may run ps. Skipped where the sandbox forbids ps.
func TestRealPs_ShowsThisProcessWithItsArguments(t *testing.T) {
	out, err := psExec()
	if err != nil {
		t.Skipf("skipped: the real /bin/ps cannot run here (the test sandbox forbids it): %v", err)
	}
	table, err := checkedTable(out, nil)
	if err != nil {
		t.Fatalf("the real listing was refused: %v", err)
	}
	if !strings.Contains(table, strings.Join(os.Args, " ")) {
		t.Error("the real listing does not show this process with its arguments")
	}
}

func TestPsIsCalledWithTheFullArgumentList(t *testing.T) {
	b, err := os.ReadFile("reap.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `exec.Command("/bin/ps", "awwx", "-o", "command=")`) {
		t.Error("the ps command line changed: it must be /bin/ps awwx -o command=")
	}
}

// Reap's own guard after the rename, with the production guard (no inUse given): a
// browser that appears in the table between the first look and the rename keeps the
// data, managed folder and legacy folder.
func TestReapDefaultGuard_AfterRename(t *testing.T) {
	t.Run("managed", func(t *testing.T) {
		f := newIDFixture(t, "throwaway", markerBody(2, testInstallationID, "root", ""), markerBody(2, testInstallationID, "profile", "throwaway"))
		cfg := f.cfg(testInstallationID, false)
		old, o := psCommandLines, removeSeamAfterRename
		t.Cleanup(func() { psCommandLines, removeSeamAfterRename = old, o })
		psCommandLines = func() (string, error) { return "/sbin/launchd\n", nil }
		removeSeamAfterRename = func(string) { psCommandLines = func() (string, error) { return fl(f.dir) + "\n", nil } }
		ReapThrowaway(cfg, Deps{}, nil)
		survives(t, f.victim, "managed reap")
	})
	t.Run("legacy", func(t *testing.T) {
		dir, _ := scratchDirs(t)
		_ = os.Remove(filepath.Join(dir, "SingletonLock"))
		old, o := psCommandLines, removeSeamAfterRename
		t.Cleanup(func() { psCommandLines, removeSeamAfterRename = old, o })
		psCommandLines = func() (string, error) { return "/sbin/launchd\n", nil }
		removeSeamAfterRename = func(string) { psCommandLines = func() (string, error) { return fl(dir) + "\n", nil } }
		_ = os.WriteFile(filepath.Join(dir, "MARK"), []byte("x"), 0o600)
		tempHome(t)
		cfg := Config{Names: testNames, Hats: []Hat{{Name: "scratch", Durability: "throwaway", ProfileDir: dir}}}
		ReapThrowaway(cfg, Deps{}, nil)
		if _, err := os.Stat(filepath.Join(dir, "MARK")); err != nil {
			t.Error("legacy reap deleted a folder a browser took after the first look")
		}
	})
}
