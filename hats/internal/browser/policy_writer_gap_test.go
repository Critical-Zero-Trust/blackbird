package browser

// More cases of the policy writer. Every path is under t.TempDir through policySeams; the flag
// call is the recorder from policySeams. Nothing here touches /Library.

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func plantForeign(t *testing.T, path string) {
	t.Helper()
	side := path + ".other-writer"
	if err := os.WriteFile(side, []byte("FOREIGN"), 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(side, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(side, path); err != nil {
		t.Fatal(err)
	}
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// A file that appears at the empty policy path after the last check and before
// the placement is never replaced by hats' install: refused, the file untouched
// (content, mode, times, inode), no temporary file left, no flag set. 300 runs.
func TestPolicyWriter_InstallOwnedRefusesAnEntryThatAppearsInTheGap(t *testing.T) {
	for i := 0; i < 300; i++ {
		path, _ := policySeams(t, 0)
		t.Cleanup(func() { policyBeforePlace = func() {} })
		var before victimSnap
		var mt time.Time
		policyBeforePlace = func() {
			plantForeign(t, path)
			before = snapVictim(t, path)
			fi, _ := os.Lstat(path)
			mt = fi.ModTime()
		}
		_, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
		if err == nil || !strings.Contains(err.Error(), "appeared while") {
			t.Fatalf("run %d: err = %v, want a refusal (appeared while ...)", i, err)
		}
		after := snapVictim(t, path)
		fi, _ := os.Lstat(path)
		if !sameVictim(before, after) || !fi.ModTime().Equal(mt) || string(after.data) != "FOREIGN" || after.mode.Perm() != 0o640 {
			t.Fatalf("run %d: the other writer's file changed: %q mode %v", i, after.data, after.mode)
		}
		if got := entries(t, filepath.Dir(path)); len(got) != 1 {
			t.Fatalf("run %d: leftovers in the policy folder: %v", i, got)
		}
		if len(flagSets) != 0 {
			t.Fatalf("run %d: a flag was set", i)
		}
	}
}

// Stated: the replace mode (ReplaceOwned) always replaces, so an entry that
// fills an empty path in the gap is replaced by the new file, and installed.
func TestPolicyWriter_ReplaceOwnedReplacesAnEntryThatAppearsInTheGap(t *testing.T) {
	path, _ := policySeams(t, 0)
	policyBeforePlace = func() { plantForeign(t, path) }
	t.Cleanup(func() { policyBeforePlace = func() {} })
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), "integration", io.Discard); err != nil {
		t.Fatalf("ReplaceOwned: %v", err)
	}
	if b := read(t, path); strings.Contains(string(b), "FOREIGN") || !strings.Contains(string(b), "policy-owner: integration") {
		t.Errorf("the new file is not in place: %q", b)
	}
}

// Control: with nothing in the gap, the exclusive placement installs, leaves one
// entry in the folder and sets the flag on the written file.
func TestPolicyWriter_InstallOwnedStillInstallsAnEmptyPath(t *testing.T) {
	path, _ := policySeams(t, 0)
	if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, filepath.Dir(path)); len(got) != 1 {
		t.Errorf("folder holds %v", got)
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
		t.Fatalf("path: %v %v", fi, err)
	}
	if st := fi.Sys().(*syscall.Stat_t); st.Nlink != 1 {
		t.Errorf("link count %d, the temporary name was not dropped", st.Nlink)
	}
	if len(flagSets) != 1 || !os.SameFile(flagSets[0].fi, fi) {
		t.Errorf("flag calls: %v", flagSets)
	}
}

// The exclusive call follows no link at either name. A link at the policy path (to a
// file, or dangling) is EEXIST and its target is untouched; a link at the temporary
// name is linked itself, never its target.
func TestPolicyWriter_LinkExclusiveFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	out := t.TempDir()
	victim := filepath.Join(out, "victim")
	if err := os.WriteFile(victim, []byte("VICTIM"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapVictim(t, victim)
	mustWrite := func(n string) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("tmp"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Dangling link at the policy path.
	mustWrite("t1")
	missing := filepath.Join(out, "missing")
	if err := os.Symlink(missing, filepath.Join(dir, "p1")); err != nil {
		t.Fatal(err)
	}
	if err := linkExclusive(dir, "t1", "p1"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("dangling link at the path: %v, want exists", err)
	}
	if _, err := os.Lstat(missing); err == nil {
		t.Errorf("the dangling link's target was created")
	}
	// Link to a file at the policy path.
	mustWrite("t2")
	if err := os.Symlink(victim, filepath.Join(dir, "p2")); err != nil {
		t.Fatal(err)
	}
	if err := linkExclusive(dir, "t2", "p2"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("link at the path: %v, want exists", err)
	}
	// Link at the temporary name.
	if err := os.Symlink(victim, filepath.Join(dir, "t3")); err != nil {
		t.Fatal(err)
	}
	err := linkExclusive(dir, "t3", "p3")
	if fi, lerr := os.Lstat(filepath.Join(dir, "p3")); err == nil && (lerr != nil || fi.Mode()&os.ModeSymlink == 0) {
		t.Errorf("the target of the link at the temporary name was linked: %v %v", fi, lerr)
	}
	if after := snapVictim(t, victim); !sameVictim(before, after) {
		t.Errorf("the victim changed")
	}
	if st := mustStat(t, victim); st.Nlink != 1 {
		t.Errorf("victim link count %d", st.Nlink)
	}
}

func mustStat(t *testing.T, p string) *syscall.Stat_t {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t)
}

// The temporary name is swapped for a link after the identity check. What is
// then at the policy path is not the written file: the install is not reported, no flag
// is set on anything, the victim is unchanged, and the text says what happened.
func TestPolicyWriter_TempNameSwappedAfterTheIdentityCheck(t *testing.T) {
	path, _ := policySeams(t, 0)
	victim := filepath.Join(t.TempDir(), "victim")
	_ = os.WriteFile(victim, []byte("VICTIM"), 0o600)
	before := snapVictim(t, victim)
	policyBeforePlace = func() {
		es := entries(t, filepath.Dir(path))
		for _, n := range es {
			if strings.HasPrefix(n, ".com.google.Chrome.plist.tmp-") {
				tmp := filepath.Join(filepath.Dir(path), n)
				_ = os.Remove(tmp)
				_ = os.Symlink(victim, tmp)
			}
		}
	}
	t.Cleanup(func() { policyBeforePlace = func() {} })
	_, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
	if err == nil || !strings.Contains(err.Error(), "is not the file that was written") || !strings.Contains(err.Error(), "run the install again") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "replaced after the rename") {
		t.Errorf("the old, wrong wording is back: %v", err)
	}
	if !sameVictim(before, snapVictim(t, victim)) {
		t.Error("the victim changed")
	}
	if len(flagSets) != 0 {
		t.Error("a flag was set")
	}
}

// A binary property list is not compared; key names come only from key
// elements, not from comments or CDATA.
func TestPolicyWriter_DifferenceBinaryAndNoise(t *testing.T) {
	next := []byte(bodyPlist)
	bin := append([]byte("bplist00"), 0, 1, 2, 3, 'A')
	got := PolicyDifference(bin, true, next)
	if !strings.Contains(got, "not compared (not a text property list)") || strings.Contains(got, "  + ") || strings.Contains(got, "  - ") {
		t.Errorf("binary: %q", got)
	}
	u16 := []byte{0xff, 0xfe, '<', 0, 'k', 0}
	if got := PolicyDifference(u16, true, next); !strings.Contains(got, "not compared") {
		t.Errorf("utf-16: %q", got)
	}
	noisy := []byte("<dict>\n<!-- <key>SECRET-IN-COMMENT</key> -->\n<key>A</key><true/>\n<key>S</key><string><![CDATA[<key>SECRETPW</key>]]></string>\n</dict>\n")
	got = PolicyDifference(noisy, true, next)
	for _, bad := range []string{"SECRET-IN-COMMENT", "SECRETPW"} {
		if strings.Contains(got, bad) {
			t.Errorf("%s printed as a key:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "  - S") {
		t.Errorf("the real key S is not named:\n%s", got)
	}
	// Control: an XML plist is still compared.
	xml := []byte("<dict>\n<key>OnlyInstalled</key><true/>\n</dict>\n")
	if got := PolicyDifference(xml, true, next); !strings.Contains(got, "  - OnlyInstalled") {
		t.Errorf("xml: %q", got)
	}
}
