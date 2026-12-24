package browser

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// flagSet is one change of file flags made through a descriptor: the file it acted on
// and the flags it set.
type flagSet struct {
	fi    os.FileInfo
	flags uint32
}

var (
	flagSets   []flagSet
	flagSetErr error
)

// setOn counts the flag changes made on the file fi, with the immutable bit set or clear.
func setOn(fi os.FileInfo, immutable bool) (n int) {
	for _, c := range flagSets {
		if os.SameFile(fi, c.fi) && (c.flags&ufImmutable != 0) == immutable {
			n++
		}
	}
	return n
}

// policySeams points the install seams at a temporary path and records the flag
// commands. euid is the effective user the code sees.
func policySeams(t *testing.T, euid int) (path string, ran *[]string) {
	t.Helper()
	flagSets = nil
	oldFch := policyFchflags
	t.Cleanup(func() { policyFchflags = oldFch })
	policyFchflags = func(f *os.File, flags uint32) error {
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		flagSets = append(flagSets, flagSet{fi, flags})
		return flagSetErr
	}
	flagSetErr = nil
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldEuid, oldChown, oldPath, oldRun := installGeteuid, installChown, installedPolicyPath, installRun
	t.Cleanup(func() {
		installGeteuid, installChown, installedPolicyPath, installRun = oldEuid, oldChown, oldPath, oldRun
	})
	installGeteuid = func() int { return euid }
	installChown = func(*os.File, int, int) error { return nil }
	installedPolicyPath = filepath.Join(dir, "Managed Preferences", "com.google.Chrome.plist")
	ran = &[]string{}
	installRun = func(name string, args ...string) error {
		*ran = append(*ran, name+" "+strings.Join(args, " "))
		return nil
	}
	return installedPolicyPath, ran
}

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

const bodyPlist = "<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>\n    <key>A</key>\n    <true/>\n</dict>\n</plist>\n"

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The replacing writer (ReplaceOwned) replaces an unmarked file and another owner's file,
// writes the owner marker and sets the flag through the descriptor, never by path. The
// summary text gives the byte count of the marked bytes.
func TestPolicyOwner_ReplaceOwnedKeepsReplacingWhatInstallReplaced(t *testing.T) {
	for name, existing := range map[string]string{
		"unmarked":      "legacy file",
		"other-owner":   "<dict>\n    <!-- policy-owner: other -->\n</dict>\n",
		"absent":        "",
		"unreadable-id": "<!-- policy-owner: -->\n<!-- policy-owner: a -->\n",
	} {
		path, ran := policySeams(t, 0)
		if existing != "" {
			put(t, path, []byte(existing))
		}
		sum, err := ReplaceOwned(Config{}, []byte(bodyPlist), "c:abc", nil)
		if err != nil {
			t.Fatalf("%s: ReplaceOwned: %v", name, err)
		}
		marked, _ := MarkedPolicy([]byte(bodyPlist), "c:abc")
		if got := read(t, path); string(got) != string(marked) {
			t.Errorf("%s: ReplaceOwned wrote %q, want the plist with the owner marker", name, got)
		}
		if len(*ran) != 0 {
			t.Errorf("%s: a by-path flag command ran: %v", name, *ran)
		}
		wantSum := "installed " + path + " (root:wheel 0644, uchg/immutable, " + strconv.Itoa(len(marked)) + " bytes)\n  Fully quit + reopen Chrome; verify at chrome://policy."
		if sum != wantSum {
			t.Errorf("%s: summary = %q", name, sum)
		}
	}
}

func TestPolicyOwner_InstallOwnedThenRemoveRestores(t *testing.T) {
	path, ran := policySeams(t, 0)
	sum, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sum, "owner hats:abc") {
		t.Errorf("summary %q lacks the owner", sum)
	}
	got := read(t, path)
	if o, ok, bad := PolicyOwner(got); !ok || bad || o != "hats:abc" {
		t.Fatalf("PolicyOwner = %q %v %v", o, ok, bad)
	}
	// the marker is the only difference
	if strings.Replace(string(got), "    <!-- policy-owner: hats:abc -->\n", "", 1) != bodyPlist {
		t.Errorf("installed file differs from the plist by more than the marker:\n%s", got)
	}
	fi, _ := os.Lstat(path)
	if len(*ran) != 0 || setOn(fi, true) != 1 {
		t.Errorf("by-path flag commands = %v, descriptor sets on the installed file = %d; want none and one", *ran, setOn(fi, true))
	}
	// owner reinstall over its own file is allowed
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Fatalf("reinstall by the same owner: %v", err)
	}
	if _, err := Remove("hats:abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("file still there after Remove: %v", err)
	}
	if _, err := Remove("hats:abc"); err != nil {
		t.Errorf("Remove of an absent file: %v", err)
	}
}

// Negative controls: InstallOwned and Remove refuse every file they do not own and
// leave it byte for byte unchanged.
func TestPolicyOwner_RefusesWhatItDoesNotOwn(t *testing.T) {
	cases := map[string]string{
		"unmarked":        "legacy file from another tool\n",
		"foreign":         "<dict>\n    <!-- policy-owner: other-tool -->\n</dict>\n",
		"prefix-of-ours":  "<dict>\n    <!-- policy-owner: hats:ab -->\n</dict>\n",
		"two-markers":     "<!-- policy-owner: hats:abc -->\n<!-- policy-owner: hats:abc -->\n",
		"malformed":       "<!-- policy-owner: hats:abc \n",
		"marker-in-value": "<key>x</key><string>policy-owner: hats:abc</string>\n",
	}
	for name, content := range cases {
		path, ran := policySeams(t, 0)
		put(t, path, []byte(content))
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Errorf("%s: InstallOwned overwrote a file it does not own", name)
		}
		if _, err := Remove("hats:abc"); err == nil {
			t.Errorf("%s: Remove removed a file it does not own", name)
		}
		if got := read(t, path); !bytes.Equal(got, []byte(content)) {
			t.Errorf("%s: file changed: %q", name, got)
		}
		if len(*ran) != 0 {
			t.Errorf("%s: a flag command ran on a refused file: %v", name, *ran)
		}
	}
}

func TestPolicyOwner_NonRootRefused(t *testing.T) {
	path, _ := policySeams(t, 501)
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil || !strings.Contains(err.Error(), "requires root") {
		t.Errorf("InstallOwned as non-root: %v", err)
	}
	if _, err := Remove("hats:abc"); err == nil || !strings.Contains(err.Error(), "requires root") {
		t.Errorf("Remove as non-root: %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("a refused install left %s", path)
	}
}

func TestPolicyOwner_BadInputsRefused(t *testing.T) {
	path, _ := policySeams(t, 0)
	for _, owner := range []string{"", "has space", "a-->b", strings.Repeat("x", 129)} {
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), owner); err == nil {
			t.Errorf("owner %q accepted", owner)
		}
		if _, err := Remove(owner); err == nil {
			t.Errorf("Remove accepted owner %q", owner)
		}
	}
	if _, err := InstallOwned(Config{}, []byte("<!-- policy-owner: x -->\n<dict>\n"), "hats:abc"); err == nil {
		t.Error("a plist that carries a marker was accepted")
	}
	if _, err := InstallOwned(Config{}, []byte("no dict here"), "hats:abc"); err == nil {
		t.Error("a plist with no <dict> line was accepted")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("a refused install left a file")
	}
}

// A symbolic link at the policy path is refused, not followed.
func TestPolicyOwner_SymlinkRefused(t *testing.T) {
	path, _ := policySeams(t, 0)
	target := filepath.Join(filepath.Dir(path), "target")
	put(t, target, []byte("victim"))
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
		t.Error("InstallOwned followed a link")
	}
	if _, err := Remove("hats:abc"); err == nil {
		t.Error("Remove followed a link")
	}
	if string(read(t, target)) != "victim" {
		t.Error("the link target changed")
	}
}

// A stale temp file that is a symbolic link is replaced, not written through.
func TestPolicyOwner_TempLinkNotFollowed(t *testing.T) {
	path, _ := policySeams(t, 0)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	put(t, victim, []byte("keep"))
	if err := os.Symlink(victim, filepath.Join(dir, ".com.google.Chrome.plist.tmp")); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Fatal(err)
	}
	if string(read(t, victim)) != "keep" {
		t.Error("InstallOwned wrote through a planted link")
	}
}

// Plan and Status print an owner line only when a marker is present.
func TestPolicyOwner_PlanStatusLine(t *testing.T) {
	path, _ := policySeams(t, 0)
	put(t, path, []byte(bodyPlist))
	if _, ok, exists := InstalledPolicyOwner(); ok || !exists {
		t.Fatalf("unmarked file: ok=%v exists=%v", ok, exists)
	}
	unmarked := planStatusText(t, true, nil)
	if strings.Contains(unmarked, "Policy owner") {
		t.Error("an owner line is printed for an unmarked file")
	}
	oldPath, oldDefaults := installedPolicyPath, defaultsRead
	defer func() { installedPolicyPath, defaultsRead = oldPath, oldDefaults }()
	dir := t.TempDir()
	installedPolicyPath = filepath.Join(dir, "p.plist")
	put(t, installedPolicyPath, []byte("<dict>\n    <!-- policy-owner: hats:abc -->\n</dict>\n"))
	defaultsRead = func(string) (string, error) { return "", os.ErrNotExist }
	cfg := Config{Configured: true, BinaryPath: filepath.Join(dir, "none")}
	plan, err := Plan(cfg, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(PrintPlanResult(plan), "Policy owner: hats:abc") {
		t.Errorf("plan lacks the owner line:\n%s", PrintPlanResult(plan))
	}
	if !strings.Contains(PrintStatus(Status(cfg, Deps{})), "hats:abc") {
		t.Error("status lacks the owner")
	}
}

// A failure after the flag was cleared puts the flag back on the old file.
func TestPolicyOwner_FailureRestoresFlag(t *testing.T) {
	path, ran := policySeams(t, 0)
	put(t, path, []byte("<dict>\n    <!-- policy-owner: hats:abc -->\n</dict>\n"))
	installChown = func(*os.File, int, int) error { return os.ErrPermission }
	policyImmutable = func(os.FileInfo) bool { return true }
	t.Cleanup(func() { policyImmutable = fileImmutable })
	old, _ := os.Lstat(path)
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
		t.Fatal("want the chown failure")
	}
	if len(flagSets) != 2 || setOn(old, false) != 1 || setOn(old, true) != 1 || len(*ran) != 0 {
		t.Errorf("flag changes = %v, commands = %v; want one clear and one restore on the old file", flagSets, *ran)
	}
}

const ownedFile = "<dict>\n    <!-- policy-owner: hats:abc -->\n</dict>\n"

// A file that another writer puts in place after the check is never replaced or
// removed, whichever way it got there.
func TestPolicyOwner_SwapAfterCheckRefused(t *testing.T) {
	const foreign = "foreign tool's file, longer than ours\n"
	swap := func(path string) {
		_ = os.Remove(path)
		_ = os.WriteFile(path, []byte(foreign), 0o644)
	}
	t.Run("install over our file", func(t *testing.T) {
		path, _ := policySeams(t, 0)
		put(t, path, []byte(ownedFile))
		base := policyFchflags
		policyFchflags = func(f *os.File, fl uint32) error { swap(path); return base(f, fl) }
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Error("InstallOwned replaced a file that appeared after the check")
		}
		if string(read(t, path)) != foreign {
			t.Error("the foreign file was changed")
		}
	})
	t.Run("install when absent", func(t *testing.T) {
		path, _ := policySeams(t, 0)
		installChown = func(*os.File, int, int) error { swap(path); return nil }
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Error("InstallOwned replaced a file that appeared after the check")
		}
		if string(read(t, path)) != foreign {
			t.Error("the foreign file was changed")
		}
	})
	t.Run("remove", func(t *testing.T) {
		path, _ := policySeams(t, 0)
		put(t, path, []byte(ownedFile))
		base := policyFchflags
		policyFchflags = func(f *os.File, fl uint32) error { swap(path); return base(f, fl) }
		if _, err := Remove("hats:abc"); err == nil {
			t.Error("Remove deleted a file that appeared after the check")
		}
		if string(read(t, path)) != foreign {
			t.Error("the foreign file was changed")
		}
		if fi, err := os.Lstat(path); err != nil || setOn(fi, true)+setOn(fi, false) != 0 {
			t.Errorf("a flag was changed on the foreign file: %v", flagSets)
		}
	})
}

// One valid marker plus another mention is malformed, not owned.
func TestPolicyOwner_StrayMentionIsMalformed(t *testing.T) {
	_, ok, bad := PolicyOwner([]byte("<!-- policy-owner: hats:abc -->\npolicy-owner: x\n"))
	if ok || !bad {
		t.Errorf("ok=%v malformed=%v", ok, bad)
	}
}

// A link to a marked file, a file over the limit and a failing flag clear are each
// refused, and the file is left as found.
func TestPolicyOwner_UnreadableOrUnsafeFileRefused(t *testing.T) {
	t.Run("link to a marked file", func(t *testing.T) {
		path, ran := policySeams(t, 0)
		target := filepath.Join(filepath.Dir(path), "target")
		put(t, target, []byte(ownedFile))
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if p := InstalledPolicy(); p.Err == nil || p.RefusalFor("hats:abc") == "" {
			t.Errorf("state of a link: %+v", p)
		}
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Error("InstallOwned followed a link to a marked file")
		}
		if _, err := Remove("hats:abc"); err == nil {
			t.Error("Remove followed a link to a marked file")
		}
		if len(*ran) != 0 {
			t.Errorf("flag commands ran: %v", *ran)
		}
	})
	t.Run("over the size limit", func(t *testing.T) {
		path, _ := policySeams(t, 0)
		big := ownedFile + strings.Repeat("x", maxPolicyFile)
		put(t, path, []byte(big))
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Error("InstallOwned read a file over the limit")
		}
		if _, err := Remove("hats:abc"); err == nil {
			t.Error("Remove read a file over the limit")
		}
		if len(read(t, path)) != len(big) {
			t.Error("the file changed")
		}
	})
	t.Run("flag clear fails", func(t *testing.T) {
		path, _ := policySeams(t, 0)
		put(t, path, []byte(ownedFile))
		flagSetErr = errors.New("flag refused")
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
			t.Error("InstallOwned went on after the flag clear failed")
		}
		if _, err := Remove("hats:abc"); err == nil {
			t.Error("Remove went on after the flag clear failed")
		}
		if string(read(t, path)) != ownedFile {
			t.Error("the file changed")
		}
	})
}

// A failed removal puts the flag back on the file that is still there.
func TestPolicyOwner_RemoveFailureRestoresFlag(t *testing.T) {
	path, _ := policySeams(t, 0)
	put(t, path, []byte(ownedFile))
	policyUnlink = func(string) error { return os.ErrPermission }
	policyImmutable = func(os.FileInfo) bool { return true }
	t.Cleanup(func() { policyUnlink = os.Remove; policyImmutable = fileImmutable })
	old, _ := os.Lstat(path)
	if _, err := Remove("hats:abc"); err == nil {
		t.Fatal("want the removal failure")
	}
	if len(flagSets) != 2 || setOn(old, false) != 1 || setOn(old, true) != 1 {
		t.Errorf("flag changes = %v; want one clear and one restore on the file", flagSets)
	}
}

func TestPolicyOwner_RefusalFor(t *testing.T) {
	for name, c := range map[string]struct {
		p    PolicyInfo
		want bool
	}{
		"absent":     {PolicyInfo{}, false},
		"ours":       {PolicyInfo{Exists: true, Marked: true, Owner: "hats:abc"}, false},
		"other":      {PolicyInfo{Exists: true, Marked: true, Owner: "x"}, true},
		"unmarked":   {PolicyInfo{Exists: true}, true},
		"malformed":  {PolicyInfo{Exists: true, Malformed: true}, true},
		"unreadable": {PolicyInfo{Exists: true, Err: errors.New("denied")}, true},
	} {
		if got := c.p.RefusalFor("hats:abc") != ""; got != c.want {
			t.Errorf("%s: refused=%v", name, got)
		}
	}
}

// The flag is restored only when the old file had it.
func TestPolicyOwner_FailureKeepsOriginalFlagState(t *testing.T) {
	for _, immutable := range []bool{true, false} {
		t.Run(fmt.Sprintf("immutable=%v", immutable), func(t *testing.T) {
			path, _ := policySeams(t, 0)
			put(t, path, []byte(ownedFile))
			old, _ := os.Lstat(path)
			policyImmutable = func(os.FileInfo) bool { return immutable }
			t.Cleanup(func() { policyImmutable = fileImmutable })
			installChown = func(*os.File, int, int) error { return os.ErrPermission }
			if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
				t.Fatal("want the chown failure")
			}
			if restored := setOn(old, true) == 1; restored != immutable {
				t.Errorf("install: flag restored = %v with immutable = %v: %v", restored, immutable, flagSets)
			}
			flagSets = nil
			policyUnlink = func(string) error { return os.ErrPermission }
			t.Cleanup(func() { policyUnlink = os.Remove })
			if _, err := Remove("hats:abc"); err == nil {
				t.Fatal("want the removal failure")
			}
			if restored := setOn(old, true) == 1; restored != immutable {
				t.Errorf("remove: flag restored = %v with immutable = %v: %v", restored, immutable, flagSets)
			}
		})
	}
}

// Another writer replaces the file after it was read and before its identity would
// have been taken: the marker judged is not the file's, so nothing is changed.
func TestPolicyOwner_SwapBetweenReadAndJudgeRefused(t *testing.T) {
	const foreign = "foreign tool's file, longer than ours\n"
	swap := func(path string) {
		_ = os.Remove(path)
		_ = os.WriteFile(path, []byte(foreign), 0o644)
	}
	for _, op := range []string{"install", "remove"} {
		t.Run(op, func(t *testing.T) {
			path, ran := policySeams(t, 0)
			put(t, path, []byte(ownedFile))
			policyAfterRead = func() { swap(path) }
			t.Cleanup(func() { policyAfterRead = func() {} })
			var err error
			if op == "install" {
				_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
			} else {
				_, err = Remove("hats:abc")
			}
			if err == nil {
				t.Error("the foreign file that replaced the checked one was accepted")
			}
			if string(read(t, path)) != foreign {
				t.Error("the foreign file was changed")
			}
			if len(*ran) != 0 {
				t.Errorf("flag commands ran on the foreign file: %v", *ran)
			}
		})
	}
}

// Two installers overlapping cannot interleave: the one that arrives while another
// holds the policy folder's lock is refused with the file unchanged, and the first is
// never reported as having written bytes another installer wrote (one lock).
func TestPolicyOwner_OverlappingInstallsKeepTheirOwnBytes(t *testing.T) {
	path, _ := policySeams(t, 0)
	nested := false
	var nestedErr error
	installChown = func(*os.File, int, int) error {
		if nested {
			return nil
		}
		nested = true
		_, nestedErr = InstallOwned(Config{}, []byte(bodyPlist), "hats:other")
		return nil
	}
	_, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err != nil {
		t.Fatalf("the first install: %v", err)
	}
	if nestedErr == nil || !strings.Contains(nestedErr.Error(), "another policy install or remove is running") {
		t.Errorf("the overlapping install was not refused by the lock: %v", nestedErr)
	}
	got := string(read(t, path))
	if !strings.Contains(got, "policy-owner: hats:abc") || strings.Contains(got, "hats:other") {
		t.Errorf("the file is not the first installer's:\n%s", got)
	}
}

// On an absent destination the temporary name is gone before uchg is set: a file
// that is immutable with a second name cannot be cleaned up on macOS.
func TestPolicyOwner_TempNameGoneBeforeFlag(t *testing.T) {
	path, _ := policySeams(t, 0)
	names := -1
	policyFchflags = func(f *os.File, flags uint32) error {
		if flags&ufImmutable != 0 {
			e, err := os.ReadDir(filepath.Dir(path))
			names = len(e)
			return err
		}
		return nil
	}
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Fatal(err)
	}
	if names != 1 {
		t.Errorf("the folder had %d names when uchg was set; want 1", names)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("leftover files next to the policy: %v", entries)
	}
}

func policyOps() map[string]func() error {
	return map[string]func() error{
		"install": func() error { _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); return err },
		"remove":  func() error { _, err := Remove("hats:abc"); return err },
	}
}

func flagCommands(ran []string, flag string) (n int) {
	for _, c := range ran {
		if strings.HasSuffix(c, flag+" ") || strings.Contains(c, " "+flag+" ") {
			n++
		}
	}
	return n
}

// A file that arrives after the check and before the flag command is cleared is not
// touched at all: no flag is changed, whichever way the new file differs.
func TestPolicyOwner_SwapBeforeFlagClearTouchesNoFlag(t *testing.T) {
	old := []byte(ownedFile)
	swaps := map[string]func(path string, mtime time.Time){
		"new file": func(path string, _ time.Time) {
			_ = os.Remove(path)
			_ = os.WriteFile(path, []byte("foreign tool's file, longer than ours\n"), 0o644)
		},
		"same size and mtime": func(path string, mt time.Time) {
			_ = os.Remove(path)
			_ = os.WriteFile(path, bytes.Repeat([]byte("x"), len(old)), 0o644)
			_ = os.Chtimes(path, mt, mt)
		},
		"same file rewritten": func(path string, _ time.Time) {
			_ = os.WriteFile(path, []byte("rewritten in place, longer than ours\n"), 0o644)
		},
	}
	for op, run := range policyOps() {
		for name, swap := range swaps {
			t.Run(op+"/"+name, func(t *testing.T) {
				path, ran := policySeams(t, 0)
				put(t, path, old)
				fi, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				policyImmutable = func(os.FileInfo) bool { swap(path, fi.ModTime()); return true }
				t.Cleanup(func() { policyImmutable = fileImmutable })
				got := run()
				if got == nil || !strings.Contains(got.Error(), "file unchanged") {
					t.Errorf("err = %v, want a refusal that says the file is unchanged", got)
				}
				if len(*ran) != 0 || len(flagSets) != 0 {
					t.Errorf("flags were changed on a file that was swapped in: %v %v", *ran, flagSets)
				}
				if string(read(t, path)) == string(old) {
					t.Error("the swap did not happen")
				}
			})
		}
	}
}

// A file that arrives while the flag is being cleared never has its flag changed: the
// clear acts on the checked file through its descriptor. The old file's flag is put
// back, and the error says the file now there is unchanged.
func TestPolicyOwner_SwapDuringFlagClearTouchesNothingForeign(t *testing.T) {
	for op, run := range policyOps() {
		t.Run(op, func(t *testing.T) {
			path, ran := policySeams(t, 0)
			put(t, path, []byte(ownedFile))
			old, _ := os.Lstat(path)
			policyImmutable = func(os.FileInfo) bool { return true }
			t.Cleanup(func() { policyImmutable = fileImmutable })
			base := policyFchflags
			policyFchflags = func(f *os.File, fl uint32) error {
				_ = os.Remove(path)
				_ = os.WriteFile(path, []byte("foreign tool's file, longer than ours\n"), 0o644)
				return base(f, fl)
			}
			err := run()
			if err == nil || !strings.Contains(err.Error(), "file unchanged") {
				t.Fatalf("err = %v, want a refusal that says the file is unchanged", err)
			}
			fi, _ := os.Lstat(path)
			if setOn(fi, true)+setOn(fi, false) != 0 || flagCommands(*ran, "uchg") != 0 {
				t.Errorf("a flag was changed on the foreign file: %v %v", flagSets, *ran)
			}
			if setOn(old, false) != 1 || setOn(old, true) != 1 {
				t.Errorf("flag changes on the old file = %v; want one clear and one restore", flagSets)
			}
		})
	}
}

// A file swapped in after a successful clear, followed by a failure: the restore sets
// the flag on the checked file only, never on the file now at the path.
func TestPolicyOwner_RestoreNeverSetsFlagOnForeignFile(t *testing.T) {
	foreign := func(path string) {
		_ = os.Remove(path)
		_ = os.WriteFile(path, []byte("foreign tool's file, longer than ours\n"), 0o644)
	}
	cases := map[string]func(path string) (func() error, *[]string){
		"install": func(path string) (func() error, *[]string) {
			installChown = func(*os.File, int, int) error { foreign(path); return os.ErrPermission }
			return policyOps()["install"], nil
		},
		"remove": func(path string) (func() error, *[]string) {
			policyUnlink = func(string) error { foreign(path); return os.ErrPermission }
			return policyOps()["remove"], nil
		},
	}
	for op, setup := range cases {
		t.Run(op, func(t *testing.T) {
			path, ran := policySeams(t, 0)
			put(t, path, []byte(ownedFile))
			old, _ := os.Lstat(path)
			policyImmutable = func(os.FileInfo) bool { return true }
			t.Cleanup(func() { policyImmutable = fileImmutable; policyUnlink = os.Remove })
			run, _ := setup(path)
			if err := run(); err == nil {
				t.Fatal("want the failure")
			}
			fi, err := os.Lstat(path)
			if err != nil || string(read(t, path)) != "foreign tool's file, longer than ours\n" {
				t.Fatal("the foreign file is not in place")
			}
			if setOn(fi, true)+setOn(fi, false) != 0 || flagCommands(*ran, "uchg") != 0 {
				t.Errorf("a flag was set on the foreign file: %v %v", flagSets, *ran)
			}
			if setOn(old, true) != 1 {
				t.Errorf("the checked file's flag was not restored: %v", flagSets)
			}
		})
	}
}

// An absent destination is filled by a rename, not a hard link (link(2)
// follows a link at the temporary name on macOS), so the installed file has exactly one
// name and nothing is left to remove. This replaces the test of the second name that
// could not be removed: that second name no longer exists.
func TestPolicyOwner_InstalledFileHasOneName(t *testing.T) {
	path, _ := policySeams(t, 0)
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := fi.Sys().(*syscall.Stat_t).Nlink; n != 1 {
		t.Errorf("the installed file has %d names, want 1", n)
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Errorf("leftover names: %v", ents)
	}
}

// When the final flag cannot be set, the file is in place and hats says it is not
// protected.
func TestPolicyOwner_UnprotectedInstallIsReported(t *testing.T) {
	path, _ := policySeams(t, 0)
	policyFchflags = func(f *os.File, flags uint32) error {
		if flags&ufImmutable != 0 {
			return errors.New("uchg failed")
		}
		return nil
	}
	_, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err == nil || !strings.Contains(err.Error(), "NOT protected") {
		t.Errorf("err = %v, want it to say the installed file is not protected", err)
	}
	if !strings.Contains(string(read(t, path)), "policy-owner: hats:abc") {
		t.Error("the file is not installed")
	}
}
