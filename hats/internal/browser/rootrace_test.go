package browser

// Two commands started together on a Mac with no profiles root: neither refuses
// because the other made the root and its marker first. Goroutines stand in for
// the two commands; they run the same code paths. Temporary folders only; no browser.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// rootRace runs a and b at the same moment on a fresh, absent profiles root, n times,
// and returns the errors seen, by path.
func rootRace(t *testing.T, n int, a, b func(root string) error) []error {
	t.Helper()
	var errs []error
	for i := 0; i < n; i++ {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(base, "profiles")
		var wg sync.WaitGroup
		start := make(chan struct{})
		got := make([]error, 2)
		for k, f := range []func(string) error{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[k] = f(root)
			}()
		}
		close(start)
		wg.Wait()
		for _, e := range got {
			if e != nil {
				errs = append(errs, e)
			}
		}
	}
	return errs
}

// launchOpen is what launch does to the profiles root (openManagedRoot with create).
func launchOpen(root string) error {
	rh, err := openManagedRoot(root, managedHomes(), true, testOwner)
	if err == nil {
		rh.Close()
	}
	return err
}

// planLook is what plan and status do to the profiles root.
func planLook(root string) error {
	_, err := CheckManagedRoot(root, testOwner)
	return err
}

const rootRaceRuns = 200

func TestRootRace_TwoLaunchesNeitherRefuses(t *testing.T) {
	tempHome(t)
	if errs := rootRace(t, rootRaceRuns, launchOpen, launchOpen); len(errs) != 0 {
		t.Errorf("%d of %d pairs of launches refused; first: %v", len(errs), rootRaceRuns, errs[0])
	}
}

func TestRootRace_LaunchAndPlanNeitherRefuses(t *testing.T) {
	tempHome(t)
	if errs := rootRace(t, rootRaceRuns, launchOpen, planLook); len(errs) != 0 {
		t.Errorf("%d of %d launch and plan pairs refused; first: %v", len(errs), rootRaceRuns, errs[0])
	}
}

// Control: with the 0.1 behaviour brought back through the seam, the same race refuses
// at least once in the same number of runs. This shows the test can see the race.
func TestRootRace_Control01Refuses(t *testing.T) {
	tempHome(t)
	rootMarkerExistRefuses = true
	t.Cleanup(func() { rootMarkerExistRefuses = false })
	errs := rootRace(t, rootRaceRuns, launchOpen, launchOpen)
	if len(errs) == 0 {
		t.Fatalf("with the 0.1 behaviour no pair of %d refused: the race test cannot see the race", rootRaceRuns)
	}
	t.Logf("0.1 behaviour: %d refusals in %d pairs; first: %v", len(errs), rootRaceRuns, errs[0])
}

// The marker another command finds is still judged: a root marker of another
// installation that appears between the check and the create is refused, not adopted.
func TestRootRace_ForeignMarkerStillRefused(t *testing.T) {
	tempHome(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "profiles")
	other := Owner{ID: "fedcba9876543210fedcba9876543210"}
	// The other installation makes the root while this launch is between its check and
	// its create: the check saw an absent root, the create finds a marker.
	beforeRootMarkerCreate = func() {
		beforeRootMarkerCreate = nil // the other installation's own open must not run this again
		rh, err := openManagedRoot(root, managedHomes(), true, other)
		if err != nil {
			t.Errorf("the other installation could not make its root: %v", err)
			return
		}
		rh.Close()
	}
	t.Cleanup(func() { beforeRootMarkerCreate = nil })
	if err := launchOpen(root); err == nil {
		t.Fatal("a root marker of another installation was accepted")
	}
	// Control: the same path with no marker appearing opens the root.
	beforeRootMarkerCreate = nil
	base2, _ := filepath.EvalSymlinks(t.TempDir())
	if err := launchOpen(filepath.Join(base2, "profiles")); err != nil {
		t.Fatalf("control: a fresh root did not open: %v", err)
	}
}

// applyEnsure is what apply does to the profiles root (no hats).
func applyEnsure(root string) error {
	_, err := EnsureManaged(root, nil, testOwner)
	return err
}

// applyLaunchRace runs an apply (with a journal) and a launch together on a fresh root,
// n times. It returns the launch refusals, the apply refusals, the number of runs in
// which the apply recorded nothing because the launch wrote the root marker (into a root
// either command made), and the runs in which the record named the root folder without
// this run's own marker.
func applyLaunchRace(t *testing.T, n int) (launchErrs, applyErrs []error, markedByLaunch int, badRecords []string, keptMade int) {
	t.Helper()
	var kept atomic.Int64
	old := applyKeptMade
	applyKeptMade = func(string) { kept.Add(1) }
	defer func() { applyKeptMade = old; keptMade = int(kept.Load()) }()
	for i := 0; i < n; i++ {
		var aErr, lErr error
		var res EnsureResult
		j := &recordedPaths{}
		errs := rootRace(t, 1, func(r string) error {
			res, aErr = EnsureManagedJournaled(r, nil, testOwner, j)
			return nil
		}, func(r string) error { lErr = launchOpen(r); return nil })
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		if lErr != nil {
			launchErrs = append(launchErrs, lErr)
		}
		if aErr != nil {
			applyErrs = append(applyErrs, aErr)
			continue
		}
		// The record holds the root folder only together with this run's own marker (a
		// marker alone is fine: the launch made the folder empty and the apply marked it).
		if len(j.folders) > 0 && len(j.markers) == 0 {
			badRecords = append(badRecords, fmt.Sprintf("folders %v markers %v", j.folders, j.markers))
		}
		if len(j.folders) == 0 && len(res.Kept) == 1 && len(res.Markers) == 0 {
			markedByLaunch++
		}
	}
	return
}

// An apply and a launch started together on a Mac with no profiles root: neither refuses.
// When the apply's Mkdir made the root and the launch wrote this installation's marker into
// it, the apply keeps the root and does not record it (a made folder goes into the record
// only with the apply's own marker), as if the launch had made the root first.
func TestRootRace_ApplyAndLaunchNeitherRefuses(t *testing.T) {
	tempHome(t)
	launchErrs, applyErrs, kept, bad, keptMade := applyLaunchRace(t, rootRaceRuns)
	if len(launchErrs) != 0 {
		t.Errorf("%d of %d launches refused beside an apply; first: %v", len(launchErrs), rootRaceRuns, launchErrs[0])
	}
	if len(applyErrs) != 0 {
		t.Errorf("%d of %d applies refused beside a launch; first: %v", len(applyErrs), rootRaceRuns, applyErrs[0])
	}
	if len(bad) != 0 {
		t.Errorf("%d records name a folder without this run's own marker; first: %s", len(bad), bad[0])
	}
	// The path this test is about must have run: the apply made the root, the launch marked it.
	if keptMade == 0 {
		t.Errorf("in no run of %d did the launch mark the root the apply made: the race was not hit", rootRaceRuns)
	}
	t.Logf("the launch wrote the root marker and the apply recorded nothing: %d of %d; of these, the apply had made the root: %d", kept, rootRaceRuns, keptMade)
}

// Control: with the 0.1 behaviour brought back through the seam, the same race refuses the
// apply at least once, with the refusal a second apply passes. This shows the test can see the race.
func TestRootRace_ApplyAndLaunchControl01Refuses(t *testing.T) {
	tempHome(t)
	applyMadeMarkedRefuses = true
	t.Cleanup(func() { applyMadeMarkedRefuses = false })
	launchErrs, applyErrs, _, _, _ := applyLaunchRace(t, rootRaceRuns)
	if len(launchErrs) != 0 {
		t.Errorf("%d launches refused; first: %v", len(launchErrs), launchErrs[0])
	}
	if len(applyErrs) == 0 {
		t.Fatalf("with the 0.1 behaviour no apply of %d refused: the race test cannot see the race", rootRaceRuns)
	}
	for _, e := range applyErrs {
		if !errors.Is(e, errMadeNotOurs) {
			t.Errorf("an apply refused for another reason: %v", e)
		}
	}
	t.Logf("0.1 behaviour: %d apply refusals in %d pairs; first: %v", len(applyErrs), rootRaceRuns, applyErrs[0])
}

// The marker the apply finds in the root it made is still judged: a root marker of another
// installation written into it is refused, and the folder is named as made and not recorded.
func TestRootRace_ApplyMadeRootForeignMarkerRefused(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	other := Owner{ID: "fedcba9876543210fedcba9876543210"}
	old := applyAfterMkdir
	applyAfterMkdir = func(p string) {
		if p != root {
			return
		}
		r, err := os.OpenRoot(p)
		if err != nil {
			t.Fatal(err)
		}
		writeMarker(r, RootMarkerName, marker{Kind: "root"}, other)
		r.Close()
	}
	t.Cleanup(func() { applyAfterMkdir = old })
	j := &recordedPaths{}
	_, err := EnsureManagedJournaled(root, nil, testOwner, j)
	if err == nil {
		t.Fatal("a root marker of another installation in the root apply made was accepted")
	}
	if !strings.Contains(err.Error(), "NOT recorded") {
		t.Errorf("error does not say not recorded: %v", err)
	}
	if len(j.folders)+len(j.markers) != 0 {
		t.Errorf("recorded folders %v markers %v", j.folders, j.markers)
	}
	// Control: the same marker written by this installation is kept, not refused, not recorded.
	applyAfterMkdir = func(p string) {
		if p != root {
			return
		}
		r, err := os.OpenRoot(p)
		if err != nil {
			t.Fatal(err)
		}
		writeMarker(r, RootMarkerName, marker{Kind: "root"}, testOwner)
		r.Close()
	}
	os.RemoveAll(root)
	j = &recordedPaths{}
	res, err := EnsureManagedJournaled(root, nil, testOwner, j)
	if err != nil {
		t.Fatalf("control: this installation's marker in the root apply made was refused: %v", err)
	}
	if len(j.folders)+len(j.markers) != 0 || !has(res.Kept, root) {
		t.Errorf("control: recorded folders %v markers %v, kept %v", j.folders, j.markers, res.Kept)
	}
}

// foreignV2RootMarker is a valid version 2 root marker of another installation.
func foreignV2RootMarker() []byte {
	b, _ := marshalMarker(marker{Tool: markerTool, Version: markerVersion, Installation: "fedcba9876543210fedcba9876543210", Kind: "root"})
	return b
}

// A root marker of another installation written into the root this run made, just before
// this run's own exclusive create (the window in which a launch's marker is kept): refused,
// the folder named as made and not recorded, nothing recorded.
func TestForeignRootMarkerInCreateWindowRefused(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	mk := filepath.Join(root, RootMarkerName)
	beforeCreate(t, mk, func() { os.WriteFile(mk, foreignV2RootMarker(), 0o600) })
	j := &recordedPaths{}
	res, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
	if err == nil || !strings.Contains(err.Error(), "NOT recorded") {
		t.Fatalf("err = %v", err)
	}
	if len(j.folders)+len(j.markers) != 0 || has(res.Kept, root) {
		t.Errorf("result %+v recorded %v %v", res, j.folders, j.markers)
	}
	// Control: the same window with this installation's marker is kept.
	os.RemoveAll(root)
	beforeCreate(t, mk, func() { os.WriteFile(mk, v2RootMarker(), 0o600) })
	j = &recordedPaths{}
	if res, err = EnsureManagedJournaled(root, applyHats, testOwner, j); err != nil || !has(res.Kept, root) {
		t.Fatalf("control: err = %v, result %+v", err, res)
	}
}

// The stated residual: nothing ties the identity Lstat to the Mkdir, so a folder carrying
// this installation's root marker (with or without other content) swapped in during that
// instant is kept like a root a launch marked: not recorded, and the hat folders are made
// and recorded inside it. A swap after the Lstat is refused
// (TestMadeFolderReplacedByOwnMarkedFolderIsNotRecorded).
func TestOwnMarkedRootSwappedBeforeIdentityLstatIsKeptNotRecorded(t *testing.T) {
	for _, data := range []bool{false, true} {
		t.Run(fmt.Sprintf("data=%v", data), func(t *testing.T) {
			home := tempHome(t)
			root := filepath.Join(home, "profiles")
			old := applyBeforeMadeLstat
			applyBeforeMadeLstat = func(p string) {
				if p == root {
					replaceWithOwnMarked(t, root, filepath.Join(home, "f"), true, data)
				}
			}
			t.Cleanup(func() { applyBeforeMadeLstat = old })
			j := &recordedPaths{}
			hats := []ManagedHat{{Name: "tmp", Class: "throwaway"}}
			res, err := EnsureManagedJournaled(root, hats, testOwner, j)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			hat := filepath.Join(root, "hat-tmp")
			if !has(res.Kept, root) || has(j.folders, root) || has(j.markers, filepath.Join(root, RootMarkerName)) {
				t.Errorf("root: result %+v recorded %v %v", res, j.folders, j.markers)
			}
			if !has(j.folders, hat) || !has(j.markers, filepath.Join(hat, ProfileMarkerName)) {
				t.Errorf("hat: recorded %v %v", j.folders, j.markers)
			}
			if _, err := os.Lstat(filepath.Join(home, "f-moved")); err != nil {
				t.Errorf("the folder the Mkdir made is not where the swap put it: %v", err)
			}
		})
	}
}

// The record and the disk after the kept path are those of the 0.1 flow it replaces: the
// apply refused, and the user ran apply again. Both runs are made here on the same race
// (this installation's root marker written into the root the apply made) and compared.
func TestKeptRootEndsAsTheRefusedApplyAndRetryDid(t *testing.T) {
	run := func(refuse bool) (recorded []string, kept []string, tree []string) {
		home := tempHome(t)
		root := filepath.Join(home, "profiles")
		mk := filepath.Join(root, RootMarkerName)
		applyMadeMarkedRefuses = refuse
		defer func() { applyMadeMarkedRefuses = false }()
		j := &recordedPaths{}
		old := applyBeforeCreate
		applyBeforeCreate = func(p string) {
			if p == mk {
				os.WriteFile(mk, v2RootMarker(), 0o600)
			}
		}
		res, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
		applyBeforeCreate = old
		if refuse {
			if !errors.Is(err, errMadeNotOurs) {
				t.Fatalf("0.1 flow: first apply err = %v", err)
			}
			applyMadeMarkedRefuses = false
			if res, err = EnsureManagedJournaled(root, applyHats, testOwner, j); err != nil {
				t.Fatalf("0.1 flow: second apply: %v", err)
			}
		} else if err != nil {
			t.Fatalf("apply: %v", err)
		}
		rel := func(ps []string) []string {
			var out []string
			for _, p := range ps {
				r, _ := filepath.Rel(root, p)
				out = append(out, r)
			}
			sort.Strings(out)
			return out
		}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil {
				tree = append(tree, p)
			}
			return nil
		})
		return rel(append(append([]string{}, j.folders...), j.markers...)), rel(res.Kept), rel(tree)
	}
	newRec, newKept, newTree := run(false)
	oldRec, oldKept, oldTree := run(true)
	if fmt.Sprint(newRec) != fmt.Sprint(oldRec) {
		t.Errorf("record: kept path %v, refused apply and retry %v", newRec, oldRec)
	}
	if fmt.Sprint(newTree) != fmt.Sprint(oldTree) {
		t.Errorf("tree: kept path %v, refused apply and retry %v", newTree, oldTree)
	}
	if fmt.Sprint(newKept) != fmt.Sprint(oldKept) {
		t.Errorf("kept: kept path %v, retry %v", newKept, oldKept)
	}
	for _, r := range newRec {
		if r == "." || r == RootMarkerName {
			t.Errorf("the root is recorded on the kept path: %v", newRec)
		}
	}
	t.Logf("both record %v; root kept", newRec)
}
