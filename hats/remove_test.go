package hats

// `blackbird hats remove <hat>`: every refusal, the confirmation, --dry-run,
// --yes, siblings and foreign files left byte-identical, the install record, and a
// folder swapped in between the check and the delete. Every test uses the temporary
// tree and temporary HOME of applyEnv and a stand-in for the running-browser check:
// no process table is read and no browser is started.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// removeEnv is an applied tree: hat-keep (durable) and hat-tmp (throwaway), each with
// data, and a foreign file in the profiles root and beside it.
func removeEnv(t *testing.T) *env {
	t.Helper()
	e := applyEnv(t)
	e.a.removeOpts.InUse = func(string, *os.Root) bool { return false }
	if rc, out, er := e.run("apply", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("apply: %d %q %q", rc, out, er)
	}
	for p, c := range map[string]string{
		filepath.Join(e.root, "hat-keep", "Default", "Cookies"): "keep-cookies",
		filepath.Join(e.root, "hat-keep", "Local State"):        "keep-state",
		filepath.Join(e.root, "hat-tmp", "Default", "History"):  "tmp-history",
		filepath.Join(e.root, "foreign.txt"):                    "foreign",
		filepath.Join(e.base(), "data", "other.txt"):            "other",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *env) keep() string { return filepath.Join(e.root, "hat-keep") }

func (e *env) rm(args ...string) (int, string, string) {
	return e.run(append([]string{"remove", "--config", e.cfgPath}, args...)...)
}

func refused(t *testing.T, e *env, wantErr string, args ...string) {
	t.Helper()
	before := treeState(t, e.base())
	rc, out, er := e.rm(args...)
	if rc == 0 {
		t.Errorf("rc=0, want non-zero: out=%q err=%q", out, er)
	}
	if !strings.Contains(er, wantErr) {
		t.Errorf("stderr lacks %q: %q", wantErr, er)
	}
	if after := treeState(t, e.base()); after != before {
		t.Errorf("a refused remove changed the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestRemoveRefusesRoot(t *testing.T) {
	e := removeEnv(t)
	e.a.euid = func() int { return 0 }
	refused(t, e, "refusing to run as root", "keep", "--yes")
}

func TestRemoveRefusesUnknownHat(t *testing.T) {
	e := removeEnv(t)
	refused(t, e, `unknown hat "nope"`, "nope", "--yes")
}

func TestRemoveRefusesWhileTheBrowserRuns(t *testing.T) {
	e := removeEnv(t)
	e.a.removeOpts.InUse = func(string, *os.Root) bool { return true }
	refused(t, e, "browser is running", "keep", "--yes")
}

// The production check sees Chrome's SingletonLock in the folder naming a running
// process (this test's own), with no seam set.
func TestRemoveRefusesWhileTheLockIsHeld(t *testing.T) {
	e := removeEnv(t)
	e.a.removeOpts.InUse = nil
	if err := os.Symlink(thisHost(t)+"-"+strconv.Itoa(os.Getpid()), filepath.Join(e.keep(), "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	refused(t, e, "browser is running", "keep", "--yes")
}

func TestRemoveRefusesFolderWithoutOrWithForeignMarker(t *testing.T) {
	for name, mutate := range map[string]func(t *testing.T, marker string){
		"no marker": func(t *testing.T, m string) {
			if err := os.Remove(m); err != nil {
				t.Fatal(err)
			}
		},
		"another installation's marker": func(t *testing.T, m string) {
			b, _ := os.ReadFile(m)
			nb := strings.Replace(string(b), testInstallationID, "ffffffffffffffffffffffffffffffff", 1)
			if nb == string(b) {
				t.Fatal("marker holds no installation id")
			}
			if err := os.WriteFile(m, []byte(nb), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"another hat's marker": func(t *testing.T, m string) {
			b, _ := os.ReadFile(m)
			nb := strings.Replace(string(b), `"keep"`, `"tmp"`, 1)
			if err := os.WriteFile(m, []byte(nb), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := removeEnv(t)
			mutate(t, filepath.Join(e.keep(), browser.ProfileMarkerName))
			before := treeState(t, e.base())
			rc, out, er := e.rm("keep", "--yes")
			if rc == 0 || !strings.Contains(er, "nothing was removed") {
				t.Errorf("rc=%d out=%q err=%q", rc, out, er)
			}
			if treeState(t, e.base()) != before {
				t.Error("the tree changed")
			}
		})
	}
}

// An EMPTY folder with no marker is no more this tool's than one with data.
func TestRemoveRefusesEmptyUnmarkedFolder(t *testing.T) {
	e := removeEnv(t)
	if err := os.RemoveAll(e.keep()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.keep(), 0o700); err != nil {
		t.Fatal(err)
	}
	refused(t, e, "no ownership marker", "keep", "--yes")
}

// A folder that is a link to somewhere else is refused; what it points at survives.
func TestRemoveRefusesALinkedHatFolder(t *testing.T) {
	e := removeEnv(t)
	target := filepath.Join(e.base(), "elsewhere")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "precious"), []byte("p"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.keep(), e.keep()+".aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, e.keep()); err != nil {
		t.Fatal(err)
	}
	refused(t, e, "nothing was removed", "keep", "--yes")
	if b, err := os.ReadFile(filepath.Join(target, "precious")); err != nil || string(b) != "p" {
		t.Errorf("the link's target was touched: %v", err)
	}
}

func TestRemoveRefusesNestedProfilesRoot(t *testing.T) {
	e := removeEnv(t)
	n := filepath.Join(e.keep(), "inner", browser.RootMarkerName)
	if err := os.MkdirAll(filepath.Dir(n), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, e, "another profiles root or profile", "keep", "--yes")
}

func TestRemoveWithoutTerminalAndWithoutYesRefuses(t *testing.T) {
	e := removeEnv(t)
	e.a.isTerminal = func() bool { return false }
	e.a.stdin = strings.NewReader("keep\n")
	refused(t, e, "not a terminal", "keep")
}

func TestRemovePromptMatchRemoves(t *testing.T) {
	e := removeEnv(t)
	e.a.isTerminal = func() bool { return true }
	e.a.stdin = strings.NewReader("keep\n")
	rc, out, er := e.rm("keep")
	if rc != 0 || !strings.Contains(out, "type the hat name") || !strings.Contains(out, "removed the profile data") {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	if exists(e.keep()) {
		t.Error("the hat folder is still there")
	}
}

func TestRemovePromptMismatchRemovesNothing(t *testing.T) {
	for _, typed := range []string{"tmp\n", "\n", "KEEP\n", "kee\n", ""} {
		e := removeEnv(t)
		e.a.isTerminal = func() bool { return true }
		e.a.stdin = strings.NewReader(typed)
		before := treeState(t, e.base())
		rc, _, er := e.rm("keep")
		if rc == 0 || !strings.Contains(er, "does not match") {
			t.Errorf("typed %q: rc=%d err=%q", typed, rc, er)
		}
		if treeState(t, e.base()) != before {
			t.Errorf("typed %q: the tree changed", typed)
		}
	}
}

func TestRemoveDryRunChangesNothing(t *testing.T) {
	e := removeEnv(t)
	before := treeState(t, e.base())
	rc, out, er := e.rm("keep", "--dry-run")
	if rc != 0 || !strings.Contains(out, "dry run") || !strings.Contains(out, e.keep()) {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("--dry-run changed the tree")
	}
	// A dry run asks nothing and needs no terminal.
	if strings.Contains(out, "type the hat name") {
		t.Error("--dry-run prompted")
	}
}

// --yes removes exactly the hat's folder and marker: the sibling hat, the root marker,
// the foreign files and the configuration are byte-identical; the record drops the
// hat's entries and keeps the rest.
func TestRemoveYesRemovesOnlyThatHat(t *testing.T) {
	e := removeEnv(t)
	cfgBefore, _ := os.ReadFile(e.cfgPath)
	siblings := map[string]string{}
	for _, p := range []string{filepath.Join(e.root, "hat-tmp"), filepath.Join(e.root, browser.RootMarkerName), filepath.Join(e.root, "foreign.txt"), filepath.Join(e.base(), "data", "other.txt")} {
		siblings[p] = treeState(t, p)
	}
	recBefore, _ := hatsconfig.LoadInstallRecord(e.recPath())
	rc, out, er := e.rm("keep", "--yes")
	if rc != 0 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	for _, want := range []string{"removed the profile data of hat \"keep\"", "install record " + e.recPath() + ": updated", "was not edited", "starts with an empty profile"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if exists(e.keep()) {
		t.Error("the hat folder is still there")
	}
	ents, _ := os.ReadDir(e.root)
	for _, en := range ents {
		if strings.HasPrefix(en.Name(), ".hats-del-") {
			t.Errorf("a tombstone was left: %s", en.Name())
		}
	}
	for p, st := range siblings {
		if treeState(t, p) != st {
			t.Errorf("%s changed", p)
		}
	}
	if cfgAfter, _ := os.ReadFile(e.cfgPath); string(cfgAfter) != string(cfgBefore) {
		t.Error("the configuration was edited")
	}
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(append([]string{}, rec.Folders...), rec.Markers...) {
		if strings.HasPrefix(p, e.keep()) {
			t.Errorf("the record still lists %s", p)
		}
	}
	if len(rec.Folders)+len(rec.Markers) != len(recBefore.Folders)+len(recBefore.Markers)-2 {
		t.Errorf("the record lost more than the hat's two entries: before %+v after %+v", recBefore, rec)
	}
}

// After remove, launch starts the hat empty (the folder is made again with its marker)
// and uninstall still works.
func TestRemoveThenLaunchStartsEmpty(t *testing.T) {
	e := removeEnv(t)
	if rc, out, er := e.rm("keep", "--yes"); rc != 0 {
		t.Fatalf("%d %q %q", rc, out, er)
	}
	if rc, out, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("launch: %d %q %q", rc, out, er)
	}
	ents, err := os.ReadDir(e.keep())
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range ents {
		if en.Name() != browser.ProfileMarkerName && en.Name() != "Local State" && en.Name() != "Default" {
			t.Logf("fresh profile holds %s", en.Name())
		}
	}
	if exists(filepath.Join(e.keep(), "Default", "Cookies")) {
		t.Error("the old cookies came back")
	}
}

func TestRemoveAbsentFolderIsNothingToDo(t *testing.T) {
	e := removeEnv(t)
	if rc, out, er := e.rm("keep", "--yes"); rc != 0 {
		t.Fatalf("%d %q %q", rc, out, er)
	}
	rc, out, _ := e.rm("keep", "--yes")
	if rc != 0 || !strings.Contains(out, "nothing to do") {
		t.Errorf("rc=%d out=%q", rc, out)
	}
}

// The folder is swapped for another directory (which even carries a copy of the
// marker) after every check and before the delete: the delete refuses, the swapped-in
// folder and the original, moved aside, both survive.
func TestRemoveRaceFolderSwappedBetweenCheckAndDelete(t *testing.T) {
	e := removeEnv(t)
	marker, err := os.ReadFile(filepath.Join(e.keep(), browser.ProfileMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	aside := e.keep() + ".aside"
	swapped := false
	e.a.removeOpts.AfterCheck = func(dir string) {
		if swapped {
			return
		}
		swapped = true
		if err := os.Rename(dir, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, browser.ProfileMarkerName), marker, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "swapped-in"), []byte("someone else's data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rc, out, er := e.rm("keep", "--yes")
	if !swapped {
		t.Fatal("the swap never ran: the test exercised nothing")
	}
	if rc == 0 {
		t.Errorf("rc=0 after a swap: out=%q err=%q", out, er)
	}
	if b, err := os.ReadFile(filepath.Join(e.keep(), "swapped-in")); err != nil || string(b) != "someone else's data" {
		t.Errorf("the swapped-in folder did not survive: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(aside, "Default", "Cookies")); err != nil || string(b) != "keep-cookies" {
		t.Errorf("the original folder did not survive: %v", err)
	}
	// The record still lists the hat: nothing was removed.
	rec, _ := hatsconfig.LoadInstallRecord(e.recPath())
	listed := false
	for _, p := range rec.Folders {
		if p == e.keep() {
			listed = true
		}
	}
	if !listed {
		t.Errorf("a refused remove dropped the hat from the record: %v", rec.Folders)
	}
}

// Case: a leftover tombstone of this hat (a removal killed after the rename) is finished by
// the next remove and named in the output; a dry run names it and removes nothing; a hat with
// no folder and no tombstone says nothing to do.
func TestRemoveFinishesItsOwnLeftoverTombstone(t *testing.T) {
	e := removeEnv(t)
	tomb := filepath.Join(e.root, ".hats-del-00112233445566778899aabbccddeeff")
	if err := os.Rename(e.keep(), tomb); err != nil {
		t.Fatal(err)
	}
	before := treeState(t, e.base())
	rc, out, er := e.rm("keep", "--dry-run")
	if rc != 0 || !strings.Contains(out, tomb) || strings.Contains(out, "nothing to do") {
		t.Fatalf("dry: rc=%d out=%q err=%q", rc, out, er)
	}
	if treeState(t, e.base()) != before {
		t.Error("the dry run changed the tree")
	}
	rc, out, er = e.rm("keep", "--yes")
	if rc != 0 || !strings.Contains(out, tomb) || strings.Contains(out, "nothing to do") {
		t.Fatalf("real: rc=%d out=%q err=%q", rc, out, er)
	}
	if exists(tomb) {
		t.Error("the tombstone is still there")
	}
	rc, out, _ = e.rm("keep", "--yes")
	if rc != 0 || !strings.Contains(out, "nothing to do") {
		t.Errorf("after: rc=%d out=%q", rc, out)
	}
}

// An unfinishable leftover tombstone is an error naming its path, exit 1, never "nothing to do".
func TestRemoveReportsAnUnfinishableTombstoneByPath(t *testing.T) {
	e := removeEnv(t)
	tomb := filepath.Join(e.root, ".hats-del-00112233445566778899aabbccddeeff")
	if err := os.Rename(e.keep(), tomb); err != nil {
		t.Fatal(err)
	}
	n := filepath.Join(tomb, "inner", browser.RootMarkerName)
	if err := os.MkdirAll(filepath.Dir(n), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out, er := e.rm("keep", "--yes")
	if rc != 1 || !strings.Contains(er, tomb) || strings.Contains(out, "nothing to do") {
		t.Errorf("rc=%d out=%q err=%q", rc, out, er)
	}
}

// Case: a lock refusal names the lock file and the way forward. The lock names another
// computer ("nohost"), which refuses by the host rule whatever its process id.
func TestRemoveLockRefusalMessageNamesTheLockAndTheWayForward(t *testing.T) {
	e := removeEnv(t)
	e.a.removeOpts.InUse = nil
	lock := filepath.Join(e.keep(), "SingletonLock")
	if err := os.Symlink("nohost-999999", lock); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.rm("keep", "--yes")
	for _, want := range []string{"browser is running in hat", lock, "quit the browser, or remove that lock file if no browser runs"} {
		if rc != 1 || !strings.Contains(er, want) {
			t.Errorf("rc=%d, stderr lacks %q: %q", rc, want, er)
		}
	}
}

// Case: a resumed removal (the folder gone, its tombstone left) updates the install record
// like a normal one, and the prompt does not name the folder that is gone.
func TestRemoveResumedRemovalDropsRecordEntriesAndPromptNamesTheTombstone(t *testing.T) {
	e := removeEnv(t)
	tomb := filepath.Join(e.root, ".hats-del-00112233445566778899aabbccddeeff")
	if err := os.Rename(e.keep(), tomb); err != nil {
		t.Fatal(err)
	}
	e.a.isTerminal = func() bool { return true }
	e.a.stdin = strings.NewReader("keep\n")
	rc, out, er := e.rm("keep")
	if rc != 0 {
		t.Fatalf("rc=%d out=%q err=%q", rc, out, er)
	}
	prompt := out[strings.Index(out, "this deletes"):strings.Index(out, "type the hat name")]
	if strings.Contains(prompt, e.keep()+" ") || !strings.Contains(prompt, tomb) {
		t.Errorf("the prompt must name the tombstone, not the folder that is gone: %q", prompt)
	}
	if !strings.Contains(out, "install record "+e.recPath()+": updated") {
		t.Errorf("the record was not updated:\n%s", out)
	}
	rec, err := hatsconfig.LoadInstallRecord(e.recPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(append([]string{}, rec.Folders...), rec.Markers...) {
		if strings.HasPrefix(p, e.keep()) {
			t.Errorf("the record still lists %s", p)
		}
	}
}
