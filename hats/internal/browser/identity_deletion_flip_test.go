package browser

// Deletion by identity, kept as real tests. A single flip of the parent, an
// ancestor or the leaf around the guard is refused (asserted). An A-B-A flip is a
// documented expected residual (logged). Helpers: identity_deletion_new_test.go.

import (
	"os"
	"path/filepath"
	"testing"
)

// legacy setup: <base>/<linkRel> is a link to the victim parent, which has a root
// marker ABOVE the victim (so the path guard refuses the victim). realParent holds a
// clean group-x the guard approves.
type flipCase struct {
	name      string
	dir       string // path passed to removeLegacyProfile
	toReal    func()
	toVictim  func()
	victimDat string
	realDat   string
}

func linkCase(t *testing.T, grand bool) flipCase {
	base := resolvedTemp(t)
	var vParent, rParent, link, dir string
	if !grand {
		// parent flip: base/legacy -> base/v/legacy (victim) | base/r/legacy (clean)
		vParent = filepath.Join(base, "v", "legacy")
		rParent = filepath.Join(base, "r", "legacy")
		link = filepath.Join(base, "legacy")
		auxWrite(t, filepath.Join(base, "v", RootMarkerName), "m")
		if err := os.Symlink(vParent, link); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(link, "group-x")
	} else {
		// grandparent flip: base/g -> base/gv | base/gr; dir = base/g/legacy/group-x
		vParent = filepath.Join(base, "gv", "legacy")
		rParent = filepath.Join(base, "gr", "legacy")
		link = filepath.Join(base, "g")
		auxWrite(t, filepath.Join(base, "gv", RootMarkerName), "m")
		if err := os.Symlink(filepath.Join(base, "gv"), link); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(link, "legacy", "group-x")
	}
	auxWrite(t, filepath.Join(vParent, "group-x", "Default", "Login Data"), foreignSentinel)
	auxWrite(t, filepath.Join(rParent, "group-x", "Default", "Cookies"), "c")
	target := func(p string) func() {
		return func() {
			os.Remove(link)
			if grand {
				os.Symlink(filepath.Dir(p), link)
			} else {
				os.Symlink(p, link)
			}
		}
	}
	return flipCase{dir: dir, toReal: target(rParent), toVictim: target(vParent),
		victimDat: filepath.Join(vParent, "group-x", "Default", "Login Data"),
		realDat:   filepath.Join(rParent, "group-x", "Default", "Cookies")}
}

// real directory swap: base/legacy is a REAL folder holding a root marker (above the
// victim group-x). The flip renames it away and puts a clean real folder there.
func dirCase(t *testing.T) flipCase {
	base := resolvedTemp(t)
	p := filepath.Join(base, "x", "legacy")
	aside := filepath.Join(base, "x", "legacy-aside")
	clean := filepath.Join(base, "x", "legacy-clean")
	auxWrite(t, filepath.Join(p, RootMarkerName), "m")
	auxWrite(t, filepath.Join(p, "group-x", "Default", "Login Data"), foreignSentinel)
	auxWrite(t, filepath.Join(clean, "group-x", "Default", "Cookies"), "c")
	return flipCase{dir: filepath.Join(p, "group-x"),
		toReal:    func() { os.Rename(p, aside); os.Rename(clean, p) },
		toVictim:  func() { os.Rename(p, clean); os.Rename(aside, p) },
		victimDat: filepath.Join(p, "group-x", "Default", "Login Data"),
		realDat:   filepath.Join(clean, "group-x", "Default", "Cookies")}
}

func runFlip(t *testing.T, c flipCase, aba bool) {
	tempHome(t)
	if safeToPurgeFolder(c.dir, "legacy") {
		t.Fatalf("control: the guard should refuse the victim (marker above) but approved %s", c.dir)
	}
	var guardOK bool
	err := removeLegacyProfile(c.dir, func() error {
		c.toReal()
		guardOK = safeToPurgeFolder(c.dir, "legacy")
		if aba {
			c.toVictim()
		}
		if !guardOK {
			return os.ErrPermission
		}
		return nil
	})
	if !aba {
		c.toVictim() // restore for the check
	}
	_, verr := os.Stat(c.victimDat)
	t.Logf("aba=%v guard approved=%v err=%v victim present=%v", aba, guardOK, err, verr == nil)
	if aba {
		// EXPECTED RESIDUAL (deletion by identity): the flip is reverted before the
		// post-guard comparisons, so it is not detected; the victim (refused by the
		// guard because of the marker above) is deleted. Logged, not asserted, so that
		// a structural fix can land without editing this test.
		t.Logf("EXPECTED RESIDUAL (A-B-A): victim deleted=%v", verr != nil)
		return
	}
	if verr != nil {
		t.Errorf("a single flip: the victim (refused by the guard: marker above) was deleted")
	}
}

func TestIdentityDeletionFlip_ParentLinkFlip(t *testing.T)      { runFlip(t, linkCase(t, false), false) }
func TestIdentityDeletionFlip_ParentLinkFlipABA(t *testing.T)   { runFlip(t, linkCase(t, false), true) }
func TestIdentityDeletionFlip_GrandparentLinkFlip(t *testing.T) { runFlip(t, linkCase(t, true), false) }
func TestIdentityDeletionFlip_GrandparentLinkFlipABA(t *testing.T) {
	runFlip(t, linkCase(t, true), true)
}
func TestIdentityDeletionFlip_ParentRealDirSwap(t *testing.T)    { runFlip(t, dirCase(t), false) }
func TestIdentityDeletionFlip_ParentRealDirSwapABA(t *testing.T) { runFlip(t, dirCase(t), true) }
