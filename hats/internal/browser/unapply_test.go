package browser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// memJournal is an in-memory install record. failAt (1-based) makes that Drop call fail.
type memJournal struct {
	folders, markers []string
	calls, failAt    int
}

func (m *memJournal) Drop(paths ...string) error {
	m.calls++
	if m.failAt != 0 && m.calls == m.failAt {
		return errors.New("test: record write failed")
	}
	rm := func(in []string) []string {
		var out []string
		for _, x := range in {
			keep := true
			for _, p := range paths {
				if x == p {
					keep = false
				}
			}
			if keep {
				out = append(out, x)
			}
		}
		return out
	}
	m.folders, m.markers = rm(m.folders), rm(m.markers)
	return nil
}

type uaEnv struct {
	home, base, root string
	before           string // listing of base before apply
	j                *memJournal
}

// uaApply runs apply (EnsureManagedJournaled) for the two test hats in a fresh temp
// home and returns what it recorded.
func uaApply(t *testing.T) *uaEnv {
	t.Helper()
	home := tempHome(t)
	base, root := mkRootTree(t)
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	e := &uaEnv{home: home, base: base, root: root, before: treeHash(t, base)}
	rp := &recordedPaths{}
	if _, err := EnsureManagedJournaled(root, applyHats, testOwner, rp); err != nil {
		t.Fatal(err)
	}
	e.j = &memJournal{folders: rp.folders, markers: rp.markers}
	return e
}

func (e *uaEnv) unapply(dry bool) UnapplyResult {
	return Unapply(e.root, e.j.folders, e.j.markers, testOwner, dry, e.j)
}

func (e *uaEnv) listed(p string) bool {
	for _, l := range [][]string{e.j.folders, e.j.markers} {
		for _, x := range l {
			if x == p {
				return true
			}
		}
	}
	return false
}

func uaLeftHas(r UnapplyResult, path, sub string) bool {
	for _, l := range r.Left {
		if l.Path == path && strings.Contains(l.Reason, sub) {
			return true
		}
	}
	return false
}

func TestUnapply_RoundTripRestoresTheListing(t *testing.T) {
	e := uaApply(t)
	if treeHash(t, e.base) == e.before {
		t.Fatal("apply made nothing")
	}
	res := e.unapply(false)
	if res.Failed() || len(res.Left) != 0 {
		t.Fatalf("result: %+v", res)
	}
	if got := treeHash(t, e.base); got != e.before {
		t.Errorf("listing after uninstall differs from the start:\nbefore:\n%s\nafter:\n%s", e.before, got)
	}
	if len(e.j.folders)+len(e.j.markers) != 0 {
		t.Errorf("record not emptied: %v %v", e.j.folders, e.j.markers)
	}
	// Idempotent: nothing to do on an empty record.
	again := Unapply(e.root, nil, nil, testOwner, false, e.j)
	if len(again.Removed)+len(again.Left)+len(again.Gone) != 0 {
		t.Errorf("second run: %+v", again)
	}
}

func TestUnapply_DryRunRemovesNothingAndSaysWhat(t *testing.T) {
	e := uaApply(t)
	before := treeHash(t, e.base)
	res := e.unapply(true)
	if treeHash(t, e.base) != before {
		t.Error("dry run changed the tree")
	}
	if e.j.calls != 0 {
		t.Error("dry run wrote the record")
	}
	// Everything a real run removes: root, 2 hat folders, 3 markers.
	if len(res.Removed) != 6 || res.Failed() || len(res.Left) != 0 {
		t.Errorf("dry result: %+v", res)
	}
	real := e.unapply(false)
	if len(real.Removed) != len(res.Removed) {
		t.Errorf("dry run said %d, real run did %d", len(res.Removed), len(real.Removed))
	}
}

// A foreign file in the root survives, and so does the root with its marker; a marked
// profile is removed (negative control).
func TestUnapply_ForeignFileInRootSurvivesMarkedProfileGoes(t *testing.T) {
	e := uaApply(t)
	foreign := filepath.Join(e.root, "notes.txt")
	os.WriteFile(foreign, []byte("mine"), 0o600)
	res := e.unapply(false)
	if res.Failed() {
		t.Fatalf("%+v", res)
	}
	if b, err := os.ReadFile(foreign); err != nil || string(b) != "mine" {
		t.Errorf("foreign file: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(e.root, RootMarkerName)); err != nil {
		t.Error("root marker was removed from a root that holds a foreign file")
	}
	for _, h := range applyHats {
		if _, err := os.Lstat(filepath.Join(e.root, "hat-"+h.Name)); err == nil {
			t.Errorf("marked empty profile %s was not removed", h.Name)
		}
	}
	if !uaLeftHas(res, e.root, "other entries") || !e.listed(e.root) {
		t.Errorf("root not reported/kept in the record: %+v", res.Left)
	}
}

func TestUnapply_ProfileDataIsNeverRemoved(t *testing.T) {
	e := uaApply(t)
	data := filepath.Join(e.root, "hat-keep", "Default", "Cookies")
	os.MkdirAll(filepath.Dir(data), 0o700)
	os.WriteFile(data, []byte("d"), 0o600)
	res := e.unapply(false)
	if res.Failed() {
		t.Errorf("profile data is the user's; leaving it is not a failure: %+v", res)
	}
	if _, err := os.Lstat(data); err != nil {
		t.Error("profile data removed")
	}
	if _, err := os.Lstat(filepath.Join(e.root, "hat-keep", ProfileMarkerName)); err != nil {
		t.Error("marker of a profile holding data removed (launch would then refuse it)")
	}
	if !uaLeftHas(res, filepath.Join(e.root, "hat-keep"), "your profile data") {
		t.Errorf("not reported: %+v", res.Left)
	}
	if _, err := os.Lstat(filepath.Join(e.root, "hat-tmp")); err == nil {
		t.Error("the empty marked profile was not removed")
	}
}

func replaceMarker(t *testing.T, path string, own Owner, version1 bool) {
	t.Helper()
	os.Remove(path)
	if version1 {
		os.WriteFile(path, []byte(`{"tool":"hats-managed","version":1,"kind":"profile","hat":"keep","class":"durable"}`+"\n"), 0o600)
		return
	}
	rh, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	if err := writeMarker(rh, filepath.Base(path), marker{Kind: "profile", Hat: "keep", Class: "durable"}, own); err != nil {
		t.Fatal(err)
	}
}

func TestUnapply_ForeignAndLegacyMarkersSurvive(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, p string){
		"another installation": func(t *testing.T, p string) {
			replaceMarker(t, p, Owner{ID: "fedcba9876543210fedcba9876543210"}, false)
		},
		"version 1": func(t *testing.T, p string) { replaceMarker(t, p, testOwner, true) },
		"garbage":   func(t *testing.T, p string) { os.WriteFile(p, []byte("{}"), 0o600) },
		"link": func(t *testing.T, p string) {
			os.Remove(p)
			os.Symlink(filepath.Join(filepath.Dir(p), "..", ".hats-root.json"), p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := uaApply(t)
			mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
			set(t, mp)
			before, _ := os.ReadFile(mp)
			res := e.unapply(false)
			if !res.Failed() {
				t.Errorf("a refused candidate must fail the run: %+v", res)
			}
			if _, err := os.Lstat(mp); err != nil {
				t.Fatal("the marker was removed")
			}
			if after, _ := os.ReadFile(mp); string(after) != string(before) {
				t.Error("marker changed")
			}
			if _, err := os.Lstat(filepath.Join(e.root, "hat-keep")); err != nil {
				t.Error("folder removed")
			}
			// Nothing else is refused because of it: the other hat is still removed.
			if _, err := os.Lstat(filepath.Join(e.root, "hat-tmp")); err == nil {
				t.Error("the valid hat was not removed")
			}
			if _, err := os.Lstat(e.root); err != nil {
				t.Error("root removed while a hat remains")
			}
		})
	}
}

func TestUnapply_ForeignRootMarkerRefusesEverything(t *testing.T) {
	for name, mk := range map[string]func(p string){
		"another installation": func(p string) {
			os.Remove(p)
			rh, _ := os.OpenRoot(filepath.Dir(p))
			defer rh.Close()
			writeMarker(rh, filepath.Base(p), marker{Kind: "root"}, Owner{ID: "fedcba9876543210fedcba9876543210"})
		},
		"version 1": func(p string) {
			os.WriteFile(p, []byte(`{"tool":"hats-managed","version":1,"kind":"root"}`+"\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := uaApply(t)
			mk(filepath.Join(e.root, RootMarkerName))
			before := treeHash(t, e.base)
			res := e.unapply(false)
			if !res.Failed() || treeHash(t, e.base) != before {
				t.Errorf("refusal expected, tree must not change: %+v", res)
			}
		})
	}
}

// Entries that point anywhere but at apply's own paths: nothing at all is removed,
// each is named, the run fails.
func TestUnapply_EntriesOutsideTheRootRemoveNothing(t *testing.T) {
	e := uaApply(t)
	outside := filepath.Join(e.base, "Documents")
	os.MkdirAll(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "thesis.txt"), []byte("t"), 0o600)
	os.WriteFile(filepath.Join(outside, ProfileMarkerName), []byte("{}"), 0o600)
	link := filepath.Join(e.root, "hat-link")
	os.Symlink(outside, link)
	deep := filepath.Join(e.root, "hat-keep", "Default")
	os.MkdirAll(deep, 0o700)
	bad := []string{
		"/", e.home, e.base, filepath.Dir(e.root), outside, outside + "/", filepath.Join(e.root, ".."),
		e.root + "/../Documents", "relative/hat-x", "hat-keep", "", "~/x", link, filepath.Join(link, "x"),
		deep, filepath.Join(e.root, "hat-"), filepath.Join(e.root, "hat-a\x00b"), e.root + "-other",
		filepath.Join(e.root, "x", "hat-keep"), filepath.Join(outside, "thesis.txt"),
	}
	badMarkers := []string{
		filepath.Join(outside, ProfileMarkerName), filepath.Join(outside, "thesis.txt"), filepath.Join(link, ProfileMarkerName),
		filepath.Join(e.root, "hat-keep", "Default", ProfileMarkerName), filepath.Join(e.root, "other.json"),
		filepath.Join(e.root, "hat-keep", RootMarkerName), filepath.Join(e.root, ProfileMarkerName), "/etc/passwd", "../x",
	}
	before := treeHash(t, e.base)
	res := Unapply(e.root, bad, badMarkers, testOwner, false, &memJournal{})
	if !res.Failed() {
		t.Error("a bad entry must fail the run")
	}
	if len(res.Removed) != 0 {
		t.Errorf("removed: %v", res.Removed)
	}
	if treeHash(t, e.base) != before {
		t.Error("the tree changed")
	}
	for _, p := range append(append([]string{}, bad...), badMarkers...) {
		if p == "" || strings.ContainsRune(p, 0) {
			continue
		}
		if !uaLeftHas(res, p, "") {
			t.Errorf("entry %q is not named in the output", p)
		}
	}
}

// A hand-edited record that adds entries: none of the extra ones that are not this
// installation's marker alone in a folder is removed; the real ones still are.
func TestUnapply_HandEditedExtraEntries(t *testing.T) {
	e := uaApply(t)
	user := filepath.Join(e.root, "hat-notes")
	os.MkdirAll(user, 0o700)
	os.WriteFile(filepath.Join(user, "a.txt"), []byte("a"), 0o600)
	emptyUser := filepath.Join(e.root, "hat-empty")
	os.MkdirAll(emptyUser, 0o700)
	foreignMarked := filepath.Join(e.root, "hat-keep2")
	os.MkdirAll(foreignMarked, 0o700)
	rh, _ := os.OpenRoot(foreignMarked)
	writeMarker(rh, ProfileMarkerName, marker{Kind: "profile", Hat: "keep2", Class: "durable"}, Owner{ID: "fedcba9876543210fedcba9876543210"})
	rh.Close()
	extra := []string{user, emptyUser, foreignMarked}
	extraM := []string{filepath.Join(user, ProfileMarkerName), filepath.Join(emptyUser, ProfileMarkerName), filepath.Join(foreignMarked, ProfileMarkerName)}
	res := Unapply(e.root, append(append([]string{}, e.j.folders...), extra...), append(append([]string{}, e.j.markers...), extraM...), testOwner, false, e.j)
	for _, p := range extra {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("extra entry %s was removed", p)
		}
	}
	if !res.Failed() {
		t.Error("extra entries must be reported as refused")
	}
	if _, err := os.Lstat(filepath.Join(e.root, "hat-keep")); err == nil {
		t.Error("the genuine hat was not removed")
	}
	if _, err := os.Lstat(e.root); err != nil {
		t.Error("root removed although it holds the extra folders")
	}
}

// A folder swapped after apply: removed only when it carries this installation's
// marker and nothing else.
func TestUnapply_SwappedFolders(t *testing.T) {
	cases := map[string]struct {
		build  func(t *testing.T, dir string)
		remove bool
	}{
		"user data, no marker": {func(t *testing.T, d string) { os.WriteFile(filepath.Join(d, "x"), []byte("x"), 0o600) }, false},
		"empty, no marker":     {func(t *testing.T, d string) {}, false},
		"our marker + data": {func(t *testing.T, d string) {
			replaceMarkerIn(t, d)
			os.WriteFile(filepath.Join(d, "x"), []byte("x"), 0o600)
		}, false},
		"our marker alone (negative control)": {func(t *testing.T, d string) { replaceMarkerIn(t, d) }, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := uaApply(t)
			victim := filepath.Join(e.root, "hat-keep")
			os.RemoveAll(victim)
			os.Mkdir(victim, 0o700)
			c.build(t, victim)
			before := treeHash(t, victim)
			e.unapply(false)
			_, err := os.Lstat(victim)
			gone := err != nil
			if gone != c.remove {
				t.Errorf("removed=%v, want %v", gone, c.remove)
			}
			if !c.remove && treeHash(t, victim) != before {
				t.Error("the swapped folder was changed")
			}
		})
	}
}

func replaceMarkerIn(t *testing.T, dir string) {
	t.Helper()
	rh, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	if err := writeMarker(rh, ProfileMarkerName, marker{Kind: "profile", Hat: "keep", Class: "durable"}, testOwner); err != nil {
		t.Fatal(err)
	}
}

// A hat folder swapped for a link to a folder outside is never followed.
func TestUnapply_LinkInPlaceOfHatIsNotFollowed(t *testing.T) {
	e := uaApply(t)
	outside := filepath.Join(e.base, "Documents")
	os.MkdirAll(outside, 0o700)
	replaceMarkerIn(t, outside)
	victim := filepath.Join(e.root, "hat-keep")
	os.RemoveAll(victim)
	os.Symlink(outside, victim)
	before := treeHash(t, outside)
	res := e.unapply(false)
	if treeHash(t, outside) != before {
		t.Error("the link target was changed")
	}
	if !res.Failed() {
		t.Error("a link must be refused")
	}
	if fi, err := os.Lstat(victim); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was removed or replaced")
	}
}

// The swap between the last check and the removing call: the removing calls cannot
// delete content (a folder that received data survives; a marker replaced by a
// different file is not removed).
func TestUnapply_SwapBetweenCheckAndRemove(t *testing.T) {
	t.Run("data dropped into the folder after the checks", func(t *testing.T) {
		e := uaApply(t)
		victim := filepath.Join(e.root, "hat-keep")
		old := unapplyAfterCheck
		defer func() { unapplyAfterCheck = old }()
		unapplyAfterCheck = func(p string) {
			if p == victim {
				os.WriteFile(filepath.Join(victim, "late"), []byte("x"), 0o600)
			}
		}
		res := e.unapply(false)
		if b, err := os.ReadFile(filepath.Join(victim, "late")); err != nil || string(b) != "x" {
			t.Errorf("late data lost: %v", err)
		}
		// The marker (already removed) is put back and the folder is kept as
		// "kept" (exit 0), not refused: the data is the user's, not a failed check.
		if res.Failed() {
			t.Errorf("a folder that received data is kept, not refused: %+v", res)
		}
		if _, err := readMarker(mustRoot(t, victim), ProfileMarkerName, testOwner); err != nil {
			t.Errorf("the marker was not put back: %v", err)
		}
	})
	t.Run("marker replaced by a different file after the checks", func(t *testing.T) {
		e := uaApply(t)
		mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
		old := unapplyAfterCheck
		defer func() { unapplyAfterCheck = old }()
		unapplyAfterCheck = func(p string) {
			if p == mp {
				os.Remove(mp)
				os.WriteFile(mp, []byte("user file"), 0o600)
			}
		}
		res := e.unapply(false)
		if b, _ := os.ReadFile(mp); string(b) != "user file" {
			t.Errorf("replaced file removed: %q", b)
		}
		if !res.Failed() {
			t.Error("must be reported")
		}
	})
	t.Run("folder replaced by an empty folder of the user's after the checks", func(t *testing.T) {
		e := uaApply(t)
		victim := filepath.Join(e.root, "hat-keep")
		old := unapplyAfterCheck
		defer func() { unapplyAfterCheck = old }()
		unapplyAfterCheck = func(p string) {
			if p == victim {
				os.Rename(victim, victim+"-moved")
				os.Mkdir(victim, 0o700)
				os.WriteFile(filepath.Join(victim, "mine"), []byte("m"), 0o600)
			}
		}
		e.unapply(false)
		if _, err := os.Stat(filepath.Join(victim, "mine")); err != nil {
			t.Error("the user's replacement folder lost its content")
		}
	})
}

// The two later instants in which a marker can be swapped: after it was examined and
// before it was opened, and after its bytes were read and before it was examined again.
// In both a different file with the same text is put at the name; the run reports the
// hat as refused with the sentence for that instant, and the other file stays.
func TestUnapply_MarkerSwappedAfterExamineAndAfterRead(t *testing.T) {
	cases := []struct {
		name string
		set  func(f func(string))
		want string
	}{
		{"after it was examined", func(f func(string)) { unapplyAfterExamine = f }, "the marker is no longer the file that was examined; not removed"},
		{"after it was read", func(f func(string)) { unapplyAfterRead = f }, "the marker was replaced after it was validated; not removed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := uaApply(t)
			mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
			same, err := os.ReadFile(mp)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { unapplyAfterExamine, unapplyAfterRead = func(string) {}, func(string) {} })
			swapped := false
			c.set(func(p string) {
				if p == mp && !swapped {
					swapped = true
					os.Remove(mp)
					os.WriteFile(mp, same, 0o600) // another file, the same bytes
				}
			})
			res := e.unapply(false)
			if !swapped {
				t.Fatal("the hook did not run")
			}
			if !uaLeftHas(res, filepath.Dir(mp), c.want) || !res.Failed() {
				t.Errorf("want a refusal %q for the hat folder, got %+v", c.want, res.Left)
			}
			if b, err := os.ReadFile(mp); err != nil || string(b) != string(same) {
				t.Errorf("the file put at the marker's name was removed or changed: %q %v", b, err)
			}
		})
	}
	// control: the same run with the hooks that change nothing removes the marker
	e := uaApply(t)
	if res := e.unapply(false); res.Failed() {
		t.Errorf("control: %+v", res.Left)
	}
}

// A kill (panic) after any check, or a record write failing at any Drop, leaves a state
// the next run completes without removing anything it should not, and ends at the
// start listing when no foreign thing is involved except the documented one: an empty
// unmarked folder, which is reported and left.
func TestUnapply_KillAtEveryPointThenRerun(t *testing.T) {
	// leftoversOK: after the second run only the documented state may remain: empty,
	// unmarked hat folders (and, because of them, the root with its marker), or the
	// empty unmarked root itself.
	leftoversOK := func(t *testing.T, e *uaEnv, what string) {
		t.Helper()
		if treeHash(t, e.base) == e.before {
			return
		}
		ents, _ := os.ReadDir(e.root)
		empties := 0
		for _, en := range ents {
			if en.Name() == RootMarkerName {
				continue
			}
			sub, _ := os.ReadDir(filepath.Join(e.root, en.Name()))
			if !en.IsDir() || len(sub) != 0 {
				t.Errorf("%s: unexpected leftover %s", what, en.Name())
			}
			empties++
		}
		if empties == 0 && len(ents) != 0 {
			t.Errorf("%s: only the root marker is left; a run must not strand it", what)
		}
	}
	probe := uaApply(t)
	points := 0
	old := unapplyAfterCheck
	unapplyAfterCheck = func(string) { points++ }
	probe.unapply(false)
	unapplyAfterCheck = old
	if points < 5 {
		t.Fatalf("only %d check points", points)
	}
	for k := 1; k <= points; k++ {
		e := uaApply(t)
		n := 0
		unapplyAfterCheck = func(string) {
			n++
			if n == k {
				panic("killed")
			}
		}
		func() {
			defer func() { recover() }()
			e.unapply(false)
		}()
		unapplyAfterCheck = old
		e.unapply(false) // the next run, with the record as the killed run left it
		leftoversOK(t, e, "kill point "+string(rune('0'+k)))
	}
	// A record write failing at any Drop never removes more than it reports.
	for k := 1; k <= 8; k++ {
		e := uaApply(t)
		e.j.failAt = k
		e.unapply(false)
		e.j.failAt = 0
		e.unapply(false)
		leftoversOK(t, e, "drop failure "+string(rune('0'+k)))
	}
}

func TestUnapply_RootThatWasThereBeforeIsKept(t *testing.T) {
	home := tempHome(t)
	_ = home
	base, root := mkRootTree(t)
	os.MkdirAll(root, 0o700) // an existing empty root: apply adopts it, does not make it
	before := treeHash(t, base)
	_ = before
	rp := &recordedPaths{}
	if _, err := EnsureManagedJournaled(root, applyHats, testOwner, rp); err != nil {
		t.Fatal(err)
	}
	for _, f := range rp.folders {
		if f == root {
			t.Fatal("test premise: root must not be recorded")
		}
	}
	j := &memJournal{folders: rp.folders, markers: rp.markers}
	res := Unapply(root, j.folders, j.markers, testOwner, false, j)
	if res.Failed() {
		t.Fatalf("%+v", res)
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		t.Error("a root apply did not make was removed")
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("root should be back to empty: %v", ents)
	}
}

func TestUnapply_NoValidInstallationIDRefuses(t *testing.T) {
	e := uaApply(t)
	before := treeHash(t, e.base)
	res := Unapply(e.root, e.j.folders, e.j.markers, Owner{ID: "x"}, false, e.j)
	if !res.Failed() || treeHash(t, e.base) != before {
		t.Errorf("%+v", res)
	}
}

func TestUnapply_RootLinkRefused(t *testing.T) {
	e := uaApply(t)
	real := e.root + "-real"
	os.Rename(e.root, real)
	os.Symlink(real, e.root)
	before := treeHash(t, real)
	res := e.unapply(false)
	if !res.Failed() || treeHash(t, real) != before {
		t.Errorf("%+v", res)
	}
}

// This installation's own valid marker, but for another hat: the folder is not removed.
func TestUnapply_MarkerOfAnotherHatIsRefused(t *testing.T) {
	e := uaApply(t)
	src, _ := os.ReadFile(filepath.Join(e.root, "hat-tmp", ProfileMarkerName))
	dst := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
	os.Remove(dst)
	os.WriteFile(dst, src, 0o600)
	res := e.unapply(false)
	if !res.Failed() {
		t.Errorf("%+v", res)
	}
	if _, err := os.Lstat(dst); err != nil {
		t.Error("marker of another hat removed")
	}
}

// A hat name that is a link to a folder INSIDE the root (so the handle could follow it)
// that holds this installation's marker: neither the link nor the target is touched.
func TestUnapply_LinkToAFolderInsideTheRootIsNotFollowed(t *testing.T) {
	e := uaApply(t)
	target := filepath.Join(e.root, "hat-target")
	os.Mkdir(target, 0o700)
	rh, _ := os.OpenRoot(target)
	writeMarker(rh, ProfileMarkerName, marker{Kind: "profile", Hat: "keep", Class: "durable"}, testOwner)
	rh.Close()
	victim := filepath.Join(e.root, "hat-keep")
	os.RemoveAll(victim)
	os.Symlink(target, victim)
	res := e.unapply(false)
	if !res.Failed() {
		t.Errorf("%+v", res)
	}
	if fi, err := os.Lstat(victim); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was removed")
	}
	if _, err := os.Lstat(filepath.Join(target, ProfileMarkerName)); err != nil {
		t.Error("the marker behind the link was removed")
	}
}

// The marker rewritten in place (same file) after the checks: not removed.
func TestUnapply_MarkerRewrittenInPlaceAfterTheChecks(t *testing.T) {
	e := uaApply(t)
	mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
	old := unapplyAfterCheck
	defer func() { unapplyAfterCheck = old }()
	unapplyAfterCheck = func(p string) {
		if p == mp {
			os.WriteFile(mp, []byte(`{"user":"data"}`), 0o600) // same inode, new content
		}
	}
	res := e.unapply(false)
	if b, err := os.ReadFile(mp); err != nil || string(b) != `{"user":"data"}` {
		t.Errorf("rewritten file removed: %q %v", b, err)
	}
	if !res.Failed() {
		t.Error("must be reported")
	}
}
