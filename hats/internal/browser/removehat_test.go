package browser

// RemoveHatData on real files in temporary folders, with a stand-in
// for the running-browser check: no process table is read.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func removeFixture(t *testing.T, class string) (idFixture, Config) {
	t.Helper()
	f := newIDFixture(t, class,
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", class))
	return f, f.cfg(testInstallationID, false)
}

var never = RemoveHatOptions{InUse: func(string, *os.Root) bool { return false }}

func TestRemoveHatData_RemovesFolderAndLogsOneEvent(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	rec := &nameRec{}
	res, err := RemoveHatData(cfg, "tmp", false, Deps{Log: rec}, never)
	if err != nil || res.Absent {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if _, err := os.Lstat(f.dir); !os.IsNotExist(err) {
		t.Errorf("folder still there: %v", err)
	}
	if len(rec.events) != 1 || rec.events[0] != "hats.remove" {
		t.Errorf("events = %v, want exactly [hats.remove]", rec.events)
	}
}

// A refusal logs one warning and removes nothing; a nil logger is silent.
func TestRemoveHatData_RefusalLogsAndKeepsData(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	rec := &nameRec{}
	_, err := RemoveHatData(cfg, "tmp", false, Deps{Log: rec}, RemoveHatOptions{InUse: func(string, *os.Root) bool { return true }})
	if err == nil {
		t.Fatal("removed while in use")
	}
	survives(t, f.victim, "refused remove")
	if len(rec.events) != 1 || rec.events[0] != "hats.remove.refused" {
		t.Errorf("events = %v", rec.events)
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, RemoveHatOptions{InUse: func(string, *os.Root) bool { return true }}); err == nil {
		t.Fatal("removed while in use (nil logger)")
	}
}

// Another installation's marker, and a throwaway marker under a durable configuration.
func TestRemoveHatData_RefusesForeignAndWrongClassMarkers(t *testing.T) {
	for name, body := range map[string]string{
		"other installation": markerBody(2, "ffffffffffffffffffffffffffffffff", "profile", "durable"),
		"throwaway marker":   markerBody(2, testInstallationID, "profile", "throwaway"),
		"version 1 marker":   markerBody(1, "", "profile", "durable"),
	} {
		t.Run(name, func(t *testing.T) {
			f, cfg := removeFixture(t, "durable")
			putMarker(t, filepath.Join(f.dir, ProfileMarkerName), body)
			if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, never); err == nil {
				t.Fatal("removed a folder it does not own")
			}
			survives(t, f.victim, name)
		})
	}
}

// The folder is replaced between the check and the delete by another directory that
// carries a copy of the marker: the delete refuses and both folders survive.
func TestRemoveHatData_SwapAfterCheckSurvives(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	aside := f.dir + ".aside"
	opt := never
	n := 0
	opt.AfterCheck = func(dir string) {
		n++
		mb, _ := os.ReadFile(filepath.Join(dir, ProfileMarkerName))
		if err := os.Rename(dir, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		putMarker(t, filepath.Join(dir, ProfileMarkerName), string(mb))
		plantFile(t, filepath.Join(dir, "theirs"))
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt); err == nil || n != 1 {
		t.Fatalf("err=%v hook calls=%d", err, n)
	}
	survives(t, filepath.Join(f.dir, "theirs"), "swapped-in folder")
	survives(t, filepath.Join(aside, "victim"), "original folder")
}

// ---- one test per defense, each failing when that defense is removed

func foreignMarkerBody() string {
	return markerBody(2, "ffffffffffffffffffffffffffffffff", "profile", "durable")
}

// The verify callback asks the running-browser question again, through the tombstone's handle:
// a browser that starts between the first check and the rename is caught there.
func TestRemoveHatData_BrowserStartsAfterFirstCheck_Refused(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	calls := 0
	opt := RemoveHatOptions{InUse: func(string, *os.Root) bool { calls++; return calls >= 2 }}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt); err == nil {
		t.Fatal("removed although a browser was running at the second look")
	}
	survives(t, f.victim, "running at the second look")
	if calls != 2 {
		t.Errorf("InUse called %d times, want 2 (before the rename and on the tombstone)", calls)
	}
}

// The verify callback reads the marker again through the tombstone's handle: a marker that
// became another installation's after the check (the folder keeps its identity) is refused.
func TestRemoveHatData_MarkerChangesAfterCheck_Refused(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	opt := never
	opt.AfterCheck = func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, ProfileMarkerName), []byte(foreignMarkerBody()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt)
	if err == nil {
		t.Fatal("removed a folder whose marker became another installation's")
	}
	survives(t, f.victim, "marker changed after the check")
	survives(t, f.dir, "folder put back")
}

// The verify callback scans the tombstone for nested markers again.
func TestRemoveHatData_NestedMarkerAppearsAfterCheck_Refused(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	opt := never
	opt.AfterCheck = func(dir string) {
		plantFile(t, filepath.Join(dir, "inner", RootMarkerName))
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt); err == nil {
		t.Fatal("removed a folder that received a nested marker after the check")
	}
	survives(t, f.victim, "nested marker after the check")
}

// The folder is swapped between the scans and the open: the comparison made right after the
// open refuses with its own message (not removeCheckedDir's later one), and both survive.
func TestRemoveHatData_SwapBeforeOpen_RefusedByThePreDeleteComparison(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	aside := f.dir + ".aside"
	opt := never
	opt.beforeOpen = func(dir string) {
		mb, _ := os.ReadFile(filepath.Join(dir, ProfileMarkerName))
		if err := os.Rename(dir, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		putMarker(t, filepath.Join(dir, ProfileMarkerName), string(mb))
		plantFile(t, filepath.Join(dir, "theirs"))
	}
	_, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt)
	if err == nil || !strings.Contains(err.Error(), "changed during the check; not removing") {
		// removeCheckedDir's own, later refusal reads "...; not deleting": it must not be the one that fired
		t.Fatalf("err = %v, want the pre-delete comparison's refusal", err)
	}
	survives(t, filepath.Join(f.dir, "theirs"), "swapped-in folder")
	survives(t, filepath.Join(aside, "victim"), "original folder")
}

// profileLocation: a hat whose profile directory is not <root>/hat-<name> directly inside the
// profiles root, or whose name is not a plain name, is refused; nothing is removed.
func TestRemoveHatData_RefusesProfileDirOutsideTheRoot(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	elsewhere := filepath.Join(t.TempDir(), "hat-tmp")
	plantFile(t, filepath.Join(elsewhere, "victim"))
	cfg.Hats[0].ProfileDir = elsewhere
	_, err := RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err == nil || !strings.Contains(err.Error(), "not directly inside the profiles root") {
		t.Fatalf("err = %v", err)
	}
	survives(t, f.victim, "profile dir outside the root")
	survives(t, filepath.Join(elsewhere, "victim"), "the folder the configuration pointed at")
}

func TestRemoveHatData_RefusesNameThatIsNotAPlainName(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	cfg.Hats = append(cfg.Hats, Hat{Name: "a/b", Durability: "durable", ProfileDir: filepath.Join(f.root, "hat-a", "b")})
	_, err := RemoveHatData(cfg, "a/b", false, Deps{}, never)
	if err == nil || !strings.Contains(err.Error(), "cannot be used as a directory name") {
		t.Fatalf("err = %v", err)
	}
}

// A durable tombstone left by a removal killed after the rename is finished by the next
// remove (identity-checked, the purge's path), listed in the result, and a dry run lists it
// and removes nothing. It is never reported as "nothing to remove".
func TestRemoveHatData_FinishesItsOwnDurableTombstone(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	tomb := filepath.Join(f.root, tombstonePrefix+"00112233445566778899aabbccddeeff")
	if err := os.Rename(f.dir, tomb); err != nil {
		t.Fatal(err)
	}
	res, err := RemoveHatData(cfg, "tmp", true, Deps{}, never)
	if err != nil || res.Absent || !res.FolderAbsent || len(res.Tombstones) != 1 {
		t.Fatalf("dry: res=%+v err=%v", res, err)
	}
	survives(t, filepath.Join(tomb, "victim"), "dry run")
	res, err = RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err != nil || res.Absent || len(res.Tombstones) != 1 {
		t.Fatalf("real: res=%+v err=%v", res, err)
	}
	if _, err := os.Lstat(tomb); !os.IsNotExist(err) {
		t.Errorf("the tombstone is still there: %v", err)
	}
	res, err = RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err != nil || !res.Absent {
		t.Errorf("after it was finished: res=%+v err=%v, want nothing to remove", res, err)
	}
}

// A tombstone that is not this hat's durable one is left alone: another hat's marker,
// a throwaway marker, another installation's marker, no marker.
func TestRemoveHatData_LeavesTombstonesThatAreNotItsOwn(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	if err := os.RemoveAll(f.dir); err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{
		"00000000000000000000000000000001": markerBody(2, testInstallationID, "profile", "throwaway"),
		"00000000000000000000000000000002": foreignMarkerBody(),
		"00000000000000000000000000000003": strings.Replace(markerBody(2, testInstallationID, "profile", "durable"), `"hat":"tmp"`, `"hat":"other"`, 1),
		"00000000000000000000000000000004": "",
	}
	for h, b := range bodies {
		d := filepath.Join(f.root, tombstonePrefix+h)
		plantFile(t, filepath.Join(d, "theirs"))
		if b != "" {
			putMarker(t, filepath.Join(d, ProfileMarkerName), b)
		}
	}
	res, err := RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err != nil || !res.Absent {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for h := range bodies {
		survives(t, filepath.Join(f.root, tombstonePrefix+h, "theirs"), "tombstone "+h)
	}
}

// A tombstone of this hat that cannot be finished is an error naming it; and a refusal for the
// hat's folder happens before any tombstone is finished.
func TestRemoveHatData_UnfinishableTombstoneIsReportedByPath(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	tomb := filepath.Join(f.root, tombstonePrefix+"00112233445566778899aabbccddeeff")
	if err := os.Rename(f.dir, tomb); err != nil {
		t.Fatal(err)
	}
	plantFile(t, filepath.Join(tomb, "inner", RootMarkerName))
	_, err := RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err == nil || !strings.Contains(err.Error(), tomb) {
		t.Fatalf("err = %v, want one naming %s", err, tomb)
	}
	survives(t, filepath.Join(tomb, "victim"), "unfinishable tombstone")
}

func TestRemoveHatData_FolderRefusalLeavesTombstonesAlone(t *testing.T) {
	f, cfg := removeFixture(t, "durable")
	tomb := filepath.Join(f.root, tombstonePrefix+"00112233445566778899aabbccddeeff")
	plantFile(t, filepath.Join(tomb, "victim"))
	putMarker(t, filepath.Join(tomb, ProfileMarkerName), markerBody(2, testInstallationID, "profile", "durable"))
	busy := RemoveHatOptions{InUse: func(d string, ph *os.Root) bool { return true }}
	// the tombstone itself is reported as held first (same hook): use a hook that is true only for the live folder
	busy.InUse = func(dir string, ph *os.Root) bool {
		st, _ := ph.Stat(".")
		fi, _ := os.Stat(f.dir)
		return os.SameFile(st, fi)
	}
	if _, err := RemoveHatData(cfg, "tmp", false, Deps{}, busy); err == nil {
		t.Fatal("removed while the folder was in use")
	}
	survives(t, filepath.Join(tomb, "victim"), "tombstone left alone by a refused removal")
	survives(t, f.victim, "folder")
}

// ---- the tombstone swapped after its checks

func ownTombFixture(t *testing.T, suffix string) (idFixture, Config, string) {
	t.Helper()
	f, cfg := removeFixture(t, "durable")
	tomb := filepath.Join(f.root, tombstonePrefix+"0000000000000000000000000000"+suffix)
	if err := os.Rename(f.dir, tomb); err != nil {
		t.Fatal(err)
	}
	return f, cfg, tomb
}

// The checks of a leftover tombstone
// and its delete go through one handle. A folder carrying a byte copy of the marker and a nested
// profiles root, put at the tombstone's name after the checks, is not deleted, and nothing is
// removed at all.
func TestRemoveHatData_TombstoneSwappedAfterItsChecks_NothingIsDeleted(t *testing.T) {
	// onCall 2 is the window (the scan made inside the finish, before the handle is opened); onCall 3 is
	// the check made on the very handle the delete goes through.
	for _, onCall := range []int{2, 3} {
		f, cfg, tomb := ownTombFixture(t, "00d1")
		mb, _ := os.ReadFile(filepath.Join(tomb, ProfileMarkerName))
		parked := filepath.Join(f.root, "parked")
		nestedVictim := filepath.Join(tomb, "other", "nested-victim")
		calls := 0
		opt := RemoveHatOptions{InUse: func(string, *os.Root) bool {
			calls++
			if calls == onCall {
				if err := os.Rename(tomb, parked); err != nil {
					t.Fatal(err)
				}
				putMarker(t, filepath.Join(tomb, ProfileMarkerName), string(mb))
				plantFile(t, filepath.Join(tomb, "other", RootMarkerName))
				plantFile(t, nestedVictim)
			}
			return false
		}}
		_, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt)
		if calls < onCall {
			t.Fatalf("swap on call %d never ran (%d calls)", onCall, calls)
		}
		if err == nil {
			t.Errorf("swap on call %d: no error although the tombstone was swapped during the finish", onCall)
		}
		survives(t, nestedVictim, "nested root of the folder swapped in after the checks")
		survives(t, filepath.Join(parked, "victim"), "the checked tombstone")
	}
}

// The identity of the tombstone is confirmed (the name looked at is the folder opened). A
// folder with a copy of the marker put at the name between the look and the open is not taken as
// this hat's: with the check removed it would be, and the removal would go on and report it.
func TestRemoveHatData_TombstoneSwappedBetweenLookAndOpen_NotTakenAsOwn(t *testing.T) {
	f, cfg, tomb := ownTombFixture(t, "00d2")
	mb, _ := os.ReadFile(filepath.Join(tomb, ProfileMarkerName))
	parked := filepath.Join(f.root, "parked")
	n := 0
	removeTombAfterLstat = func(string) {
		n++
		if n == 1 {
			if err := os.Rename(tomb, parked); err != nil {
				t.Fatal(err)
			}
			putMarker(t, filepath.Join(tomb, ProfileMarkerName), string(mb))
			plantFile(t, filepath.Join(tomb, "theirs"))
		}
	}
	t.Cleanup(func() { removeTombAfterLstat = nil })
	res, err := RemoveHatData(cfg, "tmp", false, Deps{}, never)
	if err != nil || len(res.Tombstones) != 0 || !res.Absent {
		t.Fatalf("res=%+v err=%v: the swapped-in folder was taken as this hat's tombstone", res, err)
	}
	survives(t, filepath.Join(tomb, "theirs"), "swapped-in folder")
	survives(t, filepath.Join(parked, "victim"), "original tombstone")
}

// A tombstone of this hat held by a running browser is an error naming it; nothing is removed.
// Each look (the scan, the scan repeated when finishing, and the check on the handle the delete goes
// through) refuses on its own.
func TestRemoveHatData_TombstoneHeldByABrowser_Refused(t *testing.T) {
	for _, onCall := range []int{1, 2, 3} {
		f, cfg, tomb := ownTombFixture(t, "00d3")
		calls := 0
		opt := RemoveHatOptions{InUse: func(string, *os.Root) bool { calls++; return calls == onCall }}
		_, err := RemoveHatData(cfg, "tmp", false, Deps{}, opt)
		if calls < onCall {
			t.Fatalf("call %d never happened (%d calls)", onCall, calls)
		}
		if err == nil || !strings.Contains(err.Error(), tomb) || !strings.Contains(err.Error(), "running browser") {
			t.Fatalf("refusal on call %d: err = %v", onCall, err)
		}
		survives(t, filepath.Join(tomb, "victim"), "tombstone held by a browser")
		_ = f
	}
}
