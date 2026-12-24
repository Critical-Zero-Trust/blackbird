package browser

// The guard is chosen per hat (Hat.ManagedRoot). These tests use only temp
// directories and a stand-in browser.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// guardFixture is an owner-shaped tree: durable and throwaway hats whose folders
// already exist at the legacy layout, hold data and carry no markers.
type guardFixture struct {
	t       *testing.T
	base    string
	legacy  string // <base>/Application Support/<legacy folder>
	newRoot string // a root no hat has used yet
	cfg     Config
}

func newGuardFixture(t *testing.T) guardFixture {
	t.Helper()
	tempHome(t)
	stubLaunchSeams(t)
	noProcesses(t)
	base := resolvedTemp(t)
	f := guardFixture{t: t, base: base,
		legacy:  filepath.Join(base, "Application Support", fullTestNames().LegacyFolder),
		newRoot: filepath.Join(base, "managed", "profiles"),
	}
	bin := filepath.Join(base, "chrome")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg = Config{Names: fullTestNames(), Configured: true, BinaryPath: bin, DefaultHat: "work",
		InstallationID: testInstallationID,
		Hats: []Hat{
			{Name: "work", Durability: "durable", ProfileDir: filepath.Join(f.legacy, "group-work")},
			{Name: "scratch", Durability: "throwaway", ProfileDir: filepath.Join(f.legacy, "group-scratch")},
		}}
	for _, h := range f.cfg.Hats {
		plantChrome(t, h.ProfileDir)
	}
	return f
}

func (f guardFixture) hat(name string) Hat {
	h, ok := f.cfg.Hat(name)
	if !ok {
		f.t.Fatalf("no hat %q", name)
	}
	return h
}

func (f *guardFixture) setRoot(name, root string) {
	for i := range f.cfg.Hats {
		if f.cfg.Hats[i].Name == name {
			f.cfg.Hats[i].ManagedRoot = root
		}
	}
}

func anyMarker(t *testing.T, root string) bool {
	t.Helper()
	found := false
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && isMarkerName(d.Name()) {
			found = true
		}
		return nil
	})
	return found
}

// Fields empty, Config.ManagedRoot empty: legacy behaviour, no markers anywhere.
func TestHatGuard_EmptyFieldKeepsLegacyPath(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	for _, name := range []string{"work", "scratch"} {
		if err := Launch(ctx, f.cfg, Deps{}, name, ""); err != nil {
			t.Fatalf("launch %s: %v", name, err)
		}
	}
	if !fileExists(filepath.Join(f.hat("work").ProfileDir, "Default", "Cookies")) {
		t.Error("durable data must survive launch")
	}
	if fileExists(filepath.Join(f.hat("scratch").ProfileDir, "Default", "Cookies")) {
		t.Error("throwaway data must be purged by launch")
	}
	if anyMarker(t, f.base) {
		t.Error("legacy guard must not write markers")
	}
	plantChrome(t, f.hat("scratch").ProfileDir)
	purged := ReapThrowaway(f.cfg, Deps{}, func(string) bool { return false })
	if len(purged) != 1 || purged[0] != f.hat("scratch").ProfileDir {
		t.Errorf("reap purged %v", purged)
	}
	if !fileExists(filepath.Join(f.hat("work").ProfileDir, "Default", "Cookies")) {
		t.Error("reap touched a durable hat")
	}
	pr, _ := Plan(f.cfg, "")
	if strings.Contains(PrintPlanResult(pr), "guard") {
		t.Error("plan names a guard although no hat sets the field")
	}
	for _, it := range Status(f.cfg, Deps{}) {
		if strings.Contains(strings.ToLower(it.Item), "guard") {
			t.Errorf("status row %q although no hat sets the field", it.Item)
		}
	}
}

// One hat names a new root; the others stay on the legacy guard.
func TestHatGuard_FieldSetCreatesMarkedFolderOthersUnchanged(t *testing.T) {
	f := newGuardFixture(t)
	f.cfg.Hats = append(f.cfg.Hats, Hat{Name: "fresh", Durability: "durable",
		ProfileDir: filepath.Join(f.newRoot, "hat-fresh"), ManagedRoot: f.newRoot})
	legacyBefore := treeHash(t, f.legacy)
	if err := Launch(context.Background(), f.cfg, Deps{}, "fresh", ""); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(f.newRoot, RootMarkerName), filepath.Join(f.newRoot, "hat-fresh", ProfileMarkerName)} {
		if !fileExists(p) {
			t.Errorf("missing marker %s", p)
		}
	}
	// negative control: the other hats are still on the legacy guard (no markers, no change).
	if anyMarker(t, f.legacy) || treeHash(t, f.legacy) != legacyBefore {
		t.Error("launching the hat with the field changed the legacy hats")
	}
	if err := Launch(context.Background(), f.cfg, Deps{}, "scratch", ""); err != nil {
		t.Fatal(err)
	}
	if anyMarker(t, f.legacy) {
		t.Error("a legacy hat was given markers")
	}
}

// A hat with the field set and a non-empty unmarked folder is refused with the text
// Config.ManagedRoot gives today; nothing is touched; the other hats are unaffected.
func TestHatGuard_FieldSetNonEmptyUnmarkedRefused(t *testing.T) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	dir := filepath.Join(f.newRoot, "hat-old")
	plantChrome(t, dir)
	f.cfg.Hats = append(f.cfg.Hats, Hat{Name: "old", Durability: "durable", ProfileDir: dir, ManagedRoot: f.newRoot})
	before := treeHash(t, f.base)

	err := Launch(context.Background(), f.cfg, Deps{}, "old", "")
	if err == nil {
		t.Fatal("must refuse a non-empty unmarked folder")
	}
	if treeHash(t, f.base) != before {
		t.Error("tree changed")
	}
	global := f.cfg
	global.ManagedRoot = f.newRoot
	global.Hats = []Hat{{Name: "old", Durability: "durable", ProfileDir: dir}}
	if gerr := Launch(context.Background(), global, Deps{}, "old", ""); gerr == nil || gerr.Error() != err.Error() {
		t.Errorf("error text differs from the global setting: %v vs %v", err, gerr)
	}
	if treeHash(t, f.base) != before {
		t.Error("tree changed")
	}
	if err := Launch(context.Background(), f.cfg, Deps{}, "work", ""); err != nil {
		t.Errorf("a legacy hat was affected: %v", err)
	}
	// negative control: an owned folder at the same place launches.
	markProfile(t, f.newRoot, "old", "durable")
	if err := Launch(context.Background(), f.cfg, Deps{}, "old", ""); err != nil {
		t.Errorf("marked folder refused: %v", err)
	}
}

// A hat's own field wins over Config.ManagedRoot, and an empty field follows it.
func TestHatGuard_FieldOverridesGlobalRoot(t *testing.T) {
	f := newGuardFixture(t)
	other := filepath.Join(f.base, "managed", "other")
	f.cfg.ManagedRoot = f.newRoot
	f.cfg.Hats = []Hat{
		{Name: "a", Durability: "durable", ProfileDir: filepath.Join(f.newRoot, "hat-a")},
		{Name: "b", Durability: "durable", ProfileDir: filepath.Join(other, "hat-b"), ManagedRoot: other},
	}
	for _, n := range []string{"a", "b"} {
		if err := Launch(context.Background(), f.cfg, Deps{}, n, ""); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if !fileExists(filepath.Join(other, RootMarkerName)) || !fileExists(filepath.Join(f.newRoot, RootMarkerName)) {
		t.Error("each hat must use its own root")
	}
	// negative control: b's folder is not inside the global root, so with an empty field it is refused.
	f.setRoot("b", "")
	if err := Launch(context.Background(), f.cfg, Deps{}, "b", ""); err == nil {
		t.Error("an empty field must follow the global root, which b's folder is outside")
	}
}

// A legacy hat whose folder lies inside a marked root is refused by the legacy guard.
func TestHatGuard_LegacyHatInsideMarkedRootRefused(t *testing.T) {
	f := newGuardFixture(t)
	plantMarker(t, f.legacy, RootMarkerName)
	before := treeHash(t, f.base)
	if err := Launch(context.Background(), f.cfg, Deps{}, "scratch", ""); err == nil {
		t.Error("launch purged inside a marked root")
	}
	if got := ReapThrowaway(f.cfg, Deps{}, func(string) bool { return false }); len(got) != 0 {
		t.Errorf("reap purged %v", got)
	}
	if treeHash(t, f.base) != before {
		t.Error("tree changed")
	}
	// negative control: without the marker the same hat is purged.
	os.Remove(filepath.Join(f.legacy, RootMarkerName))
	if got := ReapThrowaway(f.cfg, Deps{}, func(string) bool { return false }); len(got) != 1 {
		t.Errorf("control: reap purged %v", got)
	}
}

// Reap picks the guard per hat.
func TestHatGuard_ReapPerHat(t *testing.T) {
	f := newGuardFixture(t)
	f.cfg.Hats = append(f.cfg.Hats, Hat{Name: "tmp", Durability: "throwaway",
		ProfileDir: filepath.Join(f.newRoot, "hat-tmp"), ManagedRoot: f.newRoot})
	if err := Launch(context.Background(), f.cfg, Deps{}, "tmp", ""); err != nil {
		t.Fatal(err)
	}
	plantChrome(t, filepath.Join(f.newRoot, "hat-tmp"))
	got := ReapThrowaway(f.cfg, Deps{}, func(string) bool { return false })
	if len(got) != 2 {
		t.Fatalf("both throwaway hats must be reaped, got %v", got)
	}
	if fileExists(filepath.Join(f.newRoot, "hat-tmp")) || !fileExists(filepath.Join(f.newRoot, RootMarkerName)) {
		t.Error("the owned folder must go and the root marker must stay")
	}
	// negative control: an unmarked folder under a root-bound hat is not reaped.
	f2 := newGuardFixture(t)
	markRoot(t, f2.newRoot)
	d := filepath.Join(f2.newRoot, "hat-tmp")
	plantChrome(t, d)
	f2.cfg.Hats = []Hat{{Name: "tmp", Durability: "throwaway", ProfileDir: d, ManagedRoot: f2.newRoot}}
	if got := ReapThrowaway(f2.cfg, Deps{}, func(string) bool { return false }); len(got) != 0 || !fileExists(filepath.Join(d, "Default", "Cookies")) {
		t.Errorf("unmarked folder reaped: %v", got)
	}
}

func TestHatGuard_PlanAndStatusNameGuardOnlyWhenFieldSet(t *testing.T) {
	f := newGuardFixture(t)
	basePlan, _ := Plan(f.cfg, "")
	baseStatus := PrintStatus(Status(f.cfg, Deps{}))
	f.setRoot("work", f.newRoot)
	plan, _ := Plan(f.cfg, "")
	text := PrintPlanResult(plan)
	if !strings.Contains(text, `"work"`) || !strings.Contains(text, "marker-based") || !strings.Contains(text, f.newRoot) {
		t.Errorf("plan lacks the guard line for the hat:\n%s", text)
	}
	if strings.Contains(text, `"scratch"`) && strings.Contains(guardLines(text), `"scratch"`) {
		t.Error("plan names a guard for a hat that does not set the field")
	}
	st := PrintStatus(Status(f.cfg, Deps{}))
	if !strings.Contains(st, "marker-based") || strings.Count(st, "marker-based") != 1 {
		t.Errorf("status must name the guard for exactly the one hat:\n%s", st)
	}
	// negative control: with the field cleared, both outputs return to the plain text.
	f.setRoot("work", "")
	plan, _ = Plan(f.cfg, "")
	if PrintPlanResult(plan) != PrintPlanResult(basePlan) || PrintStatus(Status(f.cfg, Deps{})) != baseStatus {
		t.Error("output differs from the unchanged output once no hat sets the field")
	}
}

func guardLines(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "guard") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// FlushHat on a hat on the legacy guard returns what FlushProfile returns.
func TestFlushHat_LegacyHatsMatchFlushProfile(t *testing.T) {
	for _, scope := range allFlushScopes {
		for _, kind := range []string{"unmarked", "marked", "absent", "outside", "running"} {
			for _, class := range []string{"durable", "throwaway"} {
				run := func(viaHat bool) (string, error, string) {
					f := newGuardFixture(t)
					h := Hat{Name: "g", Durability: class, ProfileDir: filepath.Join(f.legacy, "g")}
					switch kind {
					case "unmarked":
						plantChrome(t, h.ProfileDir)
					case "marked":
						plantChrome(t, h.ProfileDir)
						plantMarker(t, h.ProfileDir, ProfileMarkerName)
					case "outside":
						h.ProfileDir = filepath.Join(f.base, "elsewhere", "g")
						plantChrome(t, h.ProfileDir)
					case "running":
						plantChrome(t, h.ProfileDir)
						if err := os.Symlink("host-1234", filepath.Join(h.ProfileDir, "SingletonLock")); err != nil {
							t.Fatal(err)
						}
					}
					var err error
					if viaHat {
						err = FlushHat(f.cfg, h, scope)
					} else {
						err = f.cfg.FlushProfile(h.ProfileDir, scope)
					}
					return treeHash(t, f.base), err, f.base
				}
				h1, e1, b1 := run(true)
				h2, e2, b2 := run(false)
				if (e1 == nil) != (e2 == nil) || (e1 != nil && strings.ReplaceAll(e1.Error(), b1, "") != strings.ReplaceAll(e2.Error(), b2, "")) {
					t.Errorf("%s/%s/%s: FlushHat %v, FlushProfile %v", scope, kind, class, e1, e2)
				}
				if h1 != h2 {
					t.Errorf("%s/%s/%s: the resulting trees differ", scope, kind, class)
				}
				if (kind == "unmarked" || kind == "absent") && e1 != nil {
					t.Errorf("%s/%s: control: legacy flush must succeed, got %v", scope, kind, e1)
				}
				if (kind == "marked" || kind == "outside" || kind == "running") && e1 == nil {
					t.Errorf("%s/%s: legacy flush must refuse", scope, kind)
				}
			}
		}
	}
}

// markedHat builds a marked root holding one owned folder for a hat of class.
func markedHat(t *testing.T, class string) (guardFixture, Hat) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	markProfile(t, f.newRoot, "g", class)
	h := Hat{Name: "g", Durability: class, ProfileDir: filepath.Join(f.newRoot, "hat-g"), ManagedRoot: f.newRoot}
	plantChrome(t, h.ProfileDir)
	f.cfg.Hats = append(f.cfg.Hats, h)
	return f, h
}

func TestFlushHat_MarkerGuardScopes(t *testing.T) {
	removed := map[FlushScope][]string{
		FlushCookies: {"Default/Cookies", "Default/Network/Cookies"},
		FlushLogins:  {"Default/Login Data", "Default/Login Data For Account"},
		FlushCache:   {"Default/Cache/data"},
		FlushHistory: {"Default/History", "Default/Visited Links"},
	}
	for _, class := range []string{"durable", "throwaway"} {
		for _, scope := range allFlushScopes {
			f, h := markedHat(t, class)
			mk := filepath.Join(h.ProfileDir, ProfileMarkerName)
			mkBefore, _ := os.ReadFile(mk)
			rootBefore, _ := os.ReadFile(filepath.Join(f.newRoot, RootMarkerName))
			if err := FlushHat(f.cfg, h, scope); err != nil {
				t.Fatalf("%s/%s: %v", class, scope, err)
			}
			if mkAfter, _ := os.ReadFile(mk); !bytes.Equal(mkBefore, mkAfter) {
				t.Errorf("%s/%s: profile marker changed", class, scope)
			}
			if rootAfter, _ := os.ReadFile(filepath.Join(f.newRoot, RootMarkerName)); !bytes.Equal(rootBefore, rootAfter) {
				t.Errorf("%s/%s: root marker changed", class, scope)
			}
			ents, _ := os.ReadDir(h.ProfileDir)
			if scope == FlushFull {
				if len(ents) != 1 || ents[0].Name() != ProfileMarkerName {
					t.Errorf("%s/full: children left: %v", class, ents)
				}
			} else {
				for _, p := range removed[scope] {
					if fileExists(filepath.Join(h.ProfileDir, filepath.FromSlash(p))) {
						t.Errorf("%s/%s: %s must be removed", class, scope, p)
					}
				}
				for s, ps := range removed {
					if s == scope {
						continue
					}
					for _, p := range ps {
						if !fileExists(filepath.Join(h.ProfileDir, filepath.FromSlash(p))) {
							t.Errorf("%s/%s: %s must stay", class, scope, p)
						}
					}
				}
				if !fileExists(filepath.Join(h.ProfileDir, "Local State")) {
					t.Errorf("%s/%s: selective scope removed unrelated data", class, scope)
				}
			}
			if err := Launch(context.Background(), f.cfg, Deps{}, "g", ""); err != nil {
				t.Errorf("%s/%s: launch after flush: %v", class, scope, err)
			}
		}
	}
}

func TestFlushHat_MarkerGuardRefusals(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, f guardFixture, h Hat) (Config, Hat)
	}
	cases := []tc{
		{"another installation", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			c := f.cfg
			c.InstallationID = otherInstallationID
			return c, h
		}},
		{"non-empty unmarked", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			os.Remove(filepath.Join(h.ProfileDir, ProfileMarkerName))
			return f.cfg, h
		}},
		{"marked for another hat", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			putMarker(t, filepath.Join(h.ProfileDir, ProfileMarkerName), markerBody(2, testInstallationID, "profile", "durable"))
			return f.cfg, h
		}},
		{"marked for another class", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			h.Durability = "throwaway"
			return f.cfg, h
		}},
		{"marker below it", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			plantMarker(t, filepath.Join(h.ProfileDir, "Default", "inner"), ProfileMarkerName)
			return f.cfg, h
		}},
		{"not at root/hat-name", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			h.ProfileDir = filepath.Join(f.newRoot, "hat-other")
			plantChrome(t, h.ProfileDir)
			return f.cfg, h
		}},
		{"outside the root", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			h.ProfileDir = filepath.Join(f.base, "elsewhere", "hat-g")
			plantChrome(t, h.ProfileDir)
			return f.cfg, h
		}},
		{"browser holds it", func(t *testing.T, f guardFixture, h Hat) (Config, Hat) {
			if err := os.Symlink("host-1234", filepath.Join(h.ProfileDir, "SingletonLock")); err != nil {
				t.Fatal(err)
			}
			return f.cfg, h
		}},
	}
	for _, c := range cases {
		for _, scope := range allFlushScopes {
			if c.name == "marker below it" && scope != FlushFull {
				continue // the nested-marker scan guards full
			}
			f, h := markedHat(t, "durable")
			cfg, hat := c.setup(t, f, h)
			before := treeHash(t, f.base)
			if err := FlushHat(cfg, hat, scope); err == nil {
				t.Errorf("%s/%s: must refuse", c.name, scope)
			}
			if treeHash(t, f.base) != before {
				t.Errorf("%s/%s: tree changed", c.name, scope)
			}
		}
	}
	// negative controls: the unmodified owned folder is flushed; the same folder is
	// refused by the legacy guard (it carries a marker).
	f, h := markedHat(t, "durable")
	before := treeHash(t, f.base)
	if err := f.cfg.FlushProfile(h.ProfileDir, FlushFull); err == nil {
		t.Error("the legacy guard must refuse a marked folder")
	}
	if treeHash(t, f.base) != before {
		t.Error("legacy refusal changed the tree")
	}
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestFlushHat_AbsentFolderIsNoop(t *testing.T) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	h := Hat{Name: "g", Durability: "durable", ProfileDir: filepath.Join(f.newRoot, "hat-g"), ManagedRoot: f.newRoot}
	before := treeHash(t, f.base)
	for _, s := range allFlushScopes {
		if err := FlushHat(f.cfg, h, s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	if treeHash(t, f.base) != before || fileExists(h.ProfileDir) {
		t.Error("an absent folder was created or the tree changed")
	}
	// negative control: an absent folder outside the root is still refused.
	h.ProfileDir = filepath.Join(f.base, "elsewhere", "hat-g")
	if err := FlushHat(f.cfg, h, FlushFull); err == nil {
		t.Error("an absent folder outside the root must be refused")
	}
}

// The marker-based flush removes through a handle, so a link inside the profile is not followed.
func TestFlushHat_MarkerGuardDoesNotFollowLinks(t *testing.T) {
	f, h := markedHat(t, "durable")
	victim := filepath.Join(f.base, "victim")
	plantChrome(t, victim)
	if err := os.Symlink(filepath.Join(victim, "Default"), filepath.Join(h.ProfileDir, "Link")); err != nil {
		t.Fatal(err)
	}
	before := treeHash(t, victim)
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Fatal(err)
	}
	if treeHash(t, victim) != before {
		t.Error("the flush followed a link")
	}
	if _, err := os.Lstat(filepath.Join(h.ProfileDir, "Link")); err == nil {
		t.Error("the link itself must be removed")
	}
}

// The folder is swapped for a link to another hat's owned folder (or for that folder
// itself) after the checks and before the removal: refused, the victim untouched.
func TestFlushHat_MarkerGuardRefusesSwapAfterChecks(t *testing.T) {
	for _, swap := range []string{"link", "rename"} {
		for _, scope := range allFlushScopes {
			f, h := markedHat(t, "durable")
			markProfile(t, f.newRoot, "victim", "durable")
			victim := filepath.Join(f.newRoot, "hat-victim")
			plantChrome(t, victim)
			before := treeHash(t, victim)
			flushAfterChecks = func() {
				if err := os.Rename(h.ProfileDir, h.ProfileDir+".aside"); err != nil {
					t.Error(err)
				}
				if swap == "link" {
					err := os.Symlink("hat-victim", h.ProfileDir)
					if err != nil {
						t.Error(err)
					}
				} else if err := os.Rename(victim, h.ProfileDir); err != nil {
					t.Error(err)
				}
			}
			err := FlushHat(f.cfg, h, scope)
			flushAfterChecks = func() {}
			if err == nil {
				t.Errorf("%s/%s: a swapped folder was flushed", swap, scope)
			}
			target := victim
			if swap == "rename" {
				target = h.ProfileDir
			}
			if treeHash(t, target) != before {
				t.Errorf("%s/%s: the other hat's data changed", swap, scope)
			}
		}
	}
	// negative control: no swap, the flush works.
	f, h := markedHat(t, "durable")
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: %v", err)
	}
}

// A profile folder that is itself a link is refused before anything is read through it.
func TestFlushHat_MarkerGuardRefusesLinkedProfileFolder(t *testing.T) {
	f, h := markedHat(t, "durable")
	markProfile(t, f.newRoot, "victim", "durable")
	victim := filepath.Join(f.newRoot, "hat-victim")
	plantChrome(t, victim)
	before := treeHash(t, victim)
	if err := os.RemoveAll(h.ProfileDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("hat-victim", h.ProfileDir); err != nil {
		t.Fatal(err)
	}
	for _, scope := range allFlushScopes {
		if err := FlushHat(f.cfg, h, scope); err == nil || treeHash(t, victim) != before {
			t.Errorf("%s: linked folder flushed (err %v)", scope, err)
		}
	}
}

// The hat comes from the configuration, not from the folder name: a hat whose folder
// is another hat's owned folder is refused.
func TestFlushHat_MarkerGuardRefusesAnotherHatsOwnedFolder(t *testing.T) {
	for _, scope := range allFlushScopes {
		f, _ := markedHat(t, "durable")
		markProfile(t, f.newRoot, "other", "durable")
		od := filepath.Join(f.newRoot, "hat-other")
		plantChrome(t, od)
		h := Hat{Name: "g", Durability: "durable", ProfileDir: od, ManagedRoot: f.newRoot}
		before := treeHash(t, od)
		if err := FlushHat(f.cfg, h, scope); err == nil || treeHash(t, od) != before {
			t.Errorf("%s: hat g flushed hat-other's owned folder (err %v)", scope, err)
		}
	}
}

// With the field empty the root comes from Config.ManagedRoot and the marker path applies.
func TestFlushHat_FollowsConfigManagedRoot(t *testing.T) {
	f, h := markedHat(t, "durable")
	f.cfg.ManagedRoot = f.newRoot
	h.ManagedRoot = ""
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("owned folder under Config.ManagedRoot refused: %v", err)
	}
	// the marker path refuses an unmarked folder where the legacy guard would flush it.
	f2 := newGuardFixture(t)
	markRoot(t, f2.newRoot)
	dir := filepath.Join(f2.newRoot, "hat-g")
	plantChrome(t, dir)
	f2.cfg.ManagedRoot = f2.newRoot
	before := treeHash(t, dir)
	if err := FlushHat(f2.cfg, Hat{Name: "g", Durability: "durable", ProfileDir: dir}, FlushFull); err == nil || treeHash(t, dir) != before {
		t.Errorf("unmarked folder under Config.ManagedRoot not refused (err %v)", err)
	}
}

// A process that holds the profile blocks the flush even when the lock file is gone.
func TestFlushHat_MarkerGuardRefusesProcessHeldProfile(t *testing.T) {
	for _, scope := range allFlushScopes {
		f, h := markedHat(t, "durable")
		launchProfileInUse = func(string) (bool, string) { return true, heldRunning }
		before := treeHash(t, f.base)
		err := FlushHat(f.cfg, h, scope)
		launchProfileInUse = func(string) (bool, string) { return false, "" }
		if err == nil || treeHash(t, f.base) != before {
			t.Errorf("%s: flushed under a running browser (err %v)", scope, err)
		}
	}
	f, h := markedHat(t, "durable")
	if err := FlushHat(f.cfg, h, FlushFull); err != nil {
		t.Errorf("control: %v", err)
	}
}

// An absent folder is a no-op only when the root, the owner and the scope are ones
// every other operation accepts, and only for "does not exist".
func TestFlushHat_AbsentFolderValidatesRootOwnerScope(t *testing.T) {
	f := newGuardFixture(t)
	markRoot(t, f.newRoot)
	mk := func(root string) Hat {
		return Hat{Name: "g", Durability: "durable", ProfileDir: filepath.Join(root, "hat-g"), ManagedRoot: root}
	}
	if err := FlushHat(f.cfg, mk(f.newRoot), FlushFull); err != nil {
		t.Fatalf("control: %v", err)
	}
	if err := FlushHat(f.cfg, mk(f.newRoot), FlushScope("nope")); err == nil {
		t.Error("an unknown scope was accepted")
	}
	for name, root := range map[string]string{"relative": "managed/rel", "dotdot": f.newRoot + "/../x", "root": "/", "home": f.base} {
		if err := FlushHat(f.cfg, mk(root), FlushFull); err == nil {
			t.Errorf("%s root: success reported for a root every other operation refuses", name)
		}
	}
	other := f.cfg
	other.InstallationID = ""
	if err := FlushHat(other, mk(f.newRoot), FlushFull); err == nil {
		t.Error("success reported without an installation id")
	}
	// a parent that is a file is not "absent".
	file := filepath.Join(f.newRoot, "afile")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h := mk(f.newRoot)
	h.ProfileDir = filepath.Join(file, "hat-g")
	if err := FlushHat(f.cfg, h, FlushFull); err == nil {
		t.Error("a path below a file was reported as absent")
	}
}

// plan and status refuse a hat root that launch, reap and flush refuse.
func TestHatGuard_PlanAndStatusFlagRefusedRoot(t *testing.T) {
	f := newGuardFixture(t)
	for _, root := range []string{"managed/rel", f.newRoot + "/../x", f.base, f.legacy} {
		cfg := f.cfg
		cfg.Hats = []Hat{{Name: "g", Durability: "durable", ProfileDir: filepath.Join(f.base, "p"), ManagedRoot: root}}
		var warned bool
		pr, err := Plan(cfg, f.base)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range pr.Lines {
			if strings.Contains(l, "guard[") && strings.Contains(l, "WARN") {
				warned = true
			}
		}
		if !warned {
			t.Errorf("plan: no warning for root %q: %v", root, pr.Lines)
		}
		for _, it := range Status(cfg, Deps{}) {
			if strings.HasPrefix(it.Item, "Profile guard") && it.Status == "OK" {
				t.Errorf("status: OK for root %q", root)
			}
		}
	}
}
