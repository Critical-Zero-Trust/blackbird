package browser

// Tests of deletion by identity, the functions that only change things.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const foreignSentinel = "FOREIGN-SENTINEL"

func foreignSentinelAlive(t *testing.T, base string) bool {
	t.Helper()
	found := false
	filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() && d.Name() == "Login Data" {
			if b, e := os.ReadFile(p); e == nil && string(b) == foreignSentinel {
				found = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return found
}

func auxWrite(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// swapper cycles: dir->aside, foreign->dir, dir->foreign, aside->dir; errors ignored.
func auxSwapper(dir, foreign, aside string, stop *atomic.Bool, wg *sync.WaitGroup) {
	defer wg.Done()
	for !stop.Load() {
		os.Rename(dir, aside)
		os.Rename(foreign, dir)
		os.Rename(dir, foreign)
		os.Rename(aside, dir)
	}
}

func auxIters() int {
	if s := os.Getenv("CRIT_ITERS"); s != "" {
		n := 0
		for _, c := range s {
			n = n*10 + int(c-'0')
		}
		return n
	}
	return 400
}

func auxTombName(c string) string { return tombstonePrefix + strings.Repeat(c, 32) }

// Reap legacy branch, deterministic: the swap happens inside inUse(), which
// runs after the guard and before os.RemoveAll. The swapped-in folder carries a nested
// ownership marker, so the guard refuses it.
func TestIdentityDeletion_ReapSwapInInUse(t *testing.T) {
	tempHome(t)
	base := resolvedTemp(t)
	leg := filepath.Join(base, testNames.LegacyFolder)
	dir := filepath.Join(leg, "tw")
	foreign := filepath.Join(leg, "foreign")
	auxWrite(t, filepath.Join(dir, "Default", "Cookies"), "c")
	auxWrite(t, filepath.Join(foreign, "Default", "Login Data"), foreignSentinel)
	auxWrite(t, filepath.Join(foreign, "Default", RootMarkerName), "{}")
	cfg := Config{Names: testNames, Hats: []Hat{{Name: "tw", Durability: "throwaway", ProfileDir: dir}}}
	purged := ReapThrowaway(cfg, Deps{}, func(string) bool {
		os.Rename(dir, filepath.Join(base, "aside"))
		os.Rename(foreign, dir)
		return false
	})
	t.Logf("purged=%v", purged)
	if !foreignSentinelAlive(t, base) {
		t.Fatal("reap deleted the swapped-in folder")
	}
}

// Legacy: an ANCESTOR (link) of the profile folder is flipped after the parent handle
// is opened and before the path guard runs. The guard approves one folder; the handle
// deletes another.
func TestIdentityDeletion_LegacyAncestorFlip(t *testing.T) {
	tempHome(t)
	base := resolvedTemp(t)
	real := filepath.Join(base, "r", "legacy")
	victim := filepath.Join(base, "v", "keep")
	auxWrite(t, filepath.Join(real, "group-x", "Default", "Cookies"), "c")
	auxWrite(t, filepath.Join(victim, "group-x", "Default", "Login Data"), foreignSentinel)
	link := filepath.Join(base, "legacy")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(link, "group-x")
	var guardOK bool
	err := removeLegacyProfile(dir, func() error {
		os.Remove(link)
		os.Symlink(real, link)
		guardOK = safeToPurgeFolder(dir, "legacy")
		if !guardOK {
			return os.ErrPermission
		}
		return nil
	})
	t.Logf("guard approved=%v err=%v", guardOK, err)
	_, verr := os.Stat(filepath.Join(victim, "group-x", "Default", "Login Data"))
	_, rerr := os.Stat(filepath.Join(real, "group-x", "Default", "Cookies"))
	t.Logf("victim present=%v, guard-approved folder present=%v", verr == nil, rerr == nil)
	if guardOK && verr != nil {
		t.Errorf("the guard approved %s but the folder deleted was %s", filepath.Join(real, "group-x"), filepath.Join(victim, "group-x"))
	}
}

// Sweep under a continuous swap of a valid tombstone with a durable hat folder.
func TestIdentityDeletion_SweepRace(t *testing.T) {
	tempHome(t)
	base := resolvedTemp(t)
	root := filepath.Join(base, "profiles")
	losses, swept := 0, 0
	for i := 0; i < auxIters()/2; i++ {
		os.RemoveAll(root)
		markRoot(t, root)
		markProfile(t, root, "t", "throwaway")
		markProfile(t, root, "d", "durable")
		tomb := filepath.Join(root, auxTombName("a"))
		os.Rename(filepath.Join(root, "hat-t"), tomb)
		auxWrite(t, filepath.Join(tomb, "Default", "Cookies"), "c")
		d := filepath.Join(root, "hat-d")
		auxWrite(t, filepath.Join(d, "Default", "Login Data"), foreignSentinel)
		rh, err := openManagedRoot(root, managedHomes(), false, testOwner)
		if err != nil {
			t.Fatal(err)
		}
		var stop atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go auxSwapper(tomb, d, filepath.Join(root, "aside"), &stop, &wg)
		for k := 0; k < 30; k++ {
			r, _, _ := sweepTombstones(rh)
			swept += len(r)
		}
		stop.Store(true)
		wg.Wait()
		rh.Close()
		if !foreignSentinelAlive(t, base) {
			losses++
		}
	}
	t.Logf("sweep race: losses=%d swept=%d", losses, swept)
	if losses > 0 {
		t.Errorf("durable folder lost in %d rounds", losses)
	}
}

// Sweep: a link at the tombstone name swapped in and out, pointing to a LIVE throwaway
// hat of this installation (valid marker) inside the root. The live hat is not a
// tombstone and must never be emptied.
func TestIdentityDeletion_SweepRaceLinkToLiveHat(t *testing.T) {
	tempHome(t)
	base := resolvedTemp(t)
	root := filepath.Join(base, "profiles")
	losses := 0
	for i := 0; i < auxIters()/2; i++ {
		os.RemoveAll(root)
		markRoot(t, root)
		markProfile(t, root, "t", "throwaway")
		markProfile(t, root, "live", "throwaway")
		tomb := filepath.Join(root, auxTombName("b"))
		os.Rename(filepath.Join(root, "hat-t"), tomb)
		live := filepath.Join(root, "hat-live")
		auxWrite(t, filepath.Join(live, "Default", "Login Data"), foreignSentinel)
		lnk := filepath.Join(root, "lnk")
		os.Symlink("hat-live", lnk)
		rh, err := openManagedRoot(root, managedHomes(), false, testOwner)
		if err != nil {
			t.Fatal(err)
		}
		var stop atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go auxSwapper(tomb, lnk, filepath.Join(root, "aside"), &stop, &wg)
		for k := 0; k < 30; k++ {
			sweepTombstones(rh)
		}
		stop.Store(true)
		wg.Wait()
		rh.Close()
		if _, err := os.Stat(filepath.Join(live, "Default", "Login Data")); err != nil {
			losses++
		}
	}
	if losses > 0 {
		t.Errorf("live hat emptied through a link in %d rounds", losses)
	}
}

// A crafted tombstone: a user folder named like a tombstone that holds a copy of this
// installation's throwaway marker. Reports whether it is swept (eligibility probe).
func TestIdentityDeletion_SweepCraftedTombstone(t *testing.T) {
	f := newTombFixture(t)
	mine, _ := os.ReadFile(filepath.Join(f.g, ProfileMarkerName))
	crafted := filepath.Join(f.root, auxTombName("c"))
	auxWrite(t, filepath.Join(crafted, "Documents", "Login Data"), foreignSentinel)
	auxWrite(t, filepath.Join(crafted, ProfileMarkerName), string(mine))
	rh, err := openManagedRoot(f.root, managedHomes(), false, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	r, s, e := sweepTombstones(rh)
	_, alive := os.Stat(filepath.Join(crafted, "Documents", "Login Data"))
	t.Logf("removed=%v skipped=%v errs=%v crafted-data-present=%v", r, s, e, alive == nil)
	// A crafted folder made by the user from a copy of the marker is swept: by design.
}

// emptyAndRemove's retry after an identity collision (inode reuse), simulated: the
// verified identity is that of another folder O in the root, with a different
// modification time from the emptied folder T. O must not be removed (the
// search requires the modification time as well), and a non-empty F is not touched.
func TestIdentityDeletion_FindSameIdentityCollision(t *testing.T) {
	base := resolvedTemp(t)
	os.MkdirAll(filepath.Join(base, "T"), 0o700)
	os.MkdirAll(filepath.Join(base, "O"), 0o700)
	os.MkdirAll(filepath.Join(base, "F", "x"), 0o700)
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(filepath.Join(base, "O"), old, old)
	os.Chtimes(filepath.Join(base, "F"), old, old)
	parent := mustRoot(t, base)
	defer parent.Close()
	ph, _ := parent.OpenRoot("T")
	defer ph.Close()
	oi, _ := parent.Lstat("O")
	err := emptyAndRemove(parent, "probe", "T", oi, ph)
	_, oerr := os.Lstat(filepath.Join(base, "O"))
	t.Logf("empty collision: err=%v O-present=%v", err, oerr == nil)
	if oerr != nil {
		t.Errorf("an unrelated empty folder was removed")
	}
	fi, _ := parent.Lstat("F")
	err = emptyAndRemove(parent, "probe", "T", fi, ph)
	_, ferr := os.Lstat(filepath.Join(base, "F", "x"))
	t.Logf("non-empty collision: err=%v F-content-present=%v", err, ferr == nil)
	if ferr != nil {
		t.Errorf("an unrelated folder's content was removed")
	}
}
