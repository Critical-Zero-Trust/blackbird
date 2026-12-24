package browser

// Installation ids in ownership markers: the package acts only on markers that
// carry its own id; version 1 markers are accepted only by Launch under the explicit
// adoption option; any other version is refused. Every refusal case has a control in
// which the matching id (or the adoption option) succeeds, so a refusal cannot be a
// broken fixture.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const otherInstallationID = "fedcba9876543210fedcba9876543210"

// markerBody is the exact marker file text for a version, installation id (omitted
// when empty), kind and class, for the hat "tmp".
func markerBody(version int, id, kind, class string) string {
	s := fmt.Sprintf(`{"tool":"hats-managed","version":%d,`, version)
	if id != "" {
		s += `"installation":"` + id + `",`
	}
	s += `"kind":"` + kind + `"`
	if kind == "profile" {
		s += `,"hat":"tmp","class":"` + class + `"`
	}
	return s + "}\n"
}

func putMarker(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// idFixture is a profiles root with one profile directory (hat "tmp") holding a victim
// file, with both markers written as raw bytes.
type idFixture struct {
	t                 *testing.T
	root, dir, victim string
	class             string
}

func newIDFixture(t *testing.T, class, rootBody, profBody string) idFixture {
	t.Helper()
	tempHome(t)
	_, root := mkRootTree(t)
	f := idFixture{t: t, root: root, dir: filepath.Join(root, "hat-tmp"), class: class}
	f.victim = filepath.Join(f.dir, "victim")
	putMarker(t, filepath.Join(root, RootMarkerName), rootBody)
	putMarker(t, filepath.Join(f.dir, ProfileMarkerName), profBody)
	plantFile(t, f.victim)
	return f
}

func (f idFixture) cfg(id string, adopt bool) Config {
	fake := filepath.Join(f.t.TempDir(), "chrome")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	return Config{Configured: true, BinaryPath: fake, DefaultHat: "tmp", ManagedRoot: f.root,
		InstallationID: id, AdoptLegacyMarkers: adopt,
		Hats: []Hat{{Name: "tmp", Durability: f.class, ProfileDir: f.dir}}}
}

func stubLaunchSeams(t *testing.T) {
	t.Helper()
	o1, o2, o3 := launchProfileInUse, launchPreFlight, launchExec
	t.Cleanup(func() { launchProfileInUse, launchPreFlight, launchExec = o1, o2, o3 })
	launchProfileInUse = func(string) (bool, string) { return false, "" }
	launchPreFlight = func(context.Context, Config, Hat, Deps) error { return nil }
	launchExec = func(context.Context, string, ...string) error { return nil }
}

var allIDOps = []string{"launch", "purge", "reap", "flush", "check", "ownership"}

// op runs one operation as installation id and reports whether it accepted the
// markers. adopt is Config.AdoptLegacyMarkers for launch and reap and
// Owner.AdoptLegacy for flush; purge, check and ownership never take it here.
func (f idFixture) op(name, id string, adopt bool) bool {
	f.t.Helper()
	own := Owner{ID: id}
	switch name {
	case "launch":
		return Launch(context.Background(), f.cfg(id, adopt), Deps{}, "tmp", "") == nil
	case "purge":
		_, err := purgeManaged(f.dir, f.root, "tmp", own)
		return err == nil
	case "reap":
		return len(ReapThrowaway(f.cfg(id, adopt), Deps{}, func(string) bool { return false })) > 0
	case "flush":
		return FlushProfileIn(f.dir, f.root, FlushFull, Owner{ID: id, AdoptLegacy: adopt}) == nil
	case "check":
		_, err := CheckManagedRoot(f.root, own)
		return err == nil
	case "ownership":
		st, err := ProfileOwnership(f.root, "tmp", f.class, own)
		return err == nil && st == profOwned
	}
	f.t.Fatalf("unknown op %q", name)
	return false
}

// refused asserts that every named op refuses and leaves the whole tree untouched.
func refused(t *testing.T, label, class, rootBody, profBody, id string, adopt bool, ops []string) {
	t.Helper()
	stubLaunchSeams(t)
	for _, name := range ops {
		f := newIDFixture(t, class, rootBody, profBody)
		before := treeHash(t, filepath.Dir(f.root))
		if f.op(name, id, adopt) {
			t.Errorf("%s/%s: accepted", label, name)
		}
		survives(t, f.victim, label+"/"+name)
		if treeHash(t, filepath.Dir(f.root)) != before {
			t.Errorf("%s/%s: the tree changed", label, name)
		}
	}
}

// accepted asserts that every named op accepts; ops that delete must remove the victim.
func accepted(t *testing.T, label, class, rootBody, profBody, id string, adopt bool, ops []string) {
	t.Helper()
	stubLaunchSeams(t)
	deletes := map[string]bool{"purge": true, "reap": true, "flush": true}
	for _, name := range ops {
		f := newIDFixture(t, class, rootBody, profBody)
		if !f.op(name, id, adopt) {
			t.Errorf("%s/%s: refused", label, name)
			continue
		}
		if _, err := os.Stat(f.victim); deletes[name] && err == nil {
			t.Errorf("%s/%s: the victim was not deleted although the markers match", label, name)
		}
	}
}

// (a) root and profile both marked by X: an installation with id Y is refused everywhere.
func TestInstallationID_ForeignCoreRefusedEverywhere(t *testing.T) {
	root := markerBody(2, testInstallationID, "root", "")
	prof := markerBody(2, testInstallationID, "profile", "throwaway")
	refused(t, "id Y on X's root", "throwaway", root, prof, otherInstallationID, false, allIDOps)
	// negative control: the owner of the markers performs every operation.
	accepted(t, "id X on X's root", "throwaway", root, prof, testInstallationID, false, allIDOps)
}

// (b) the root is this installation's but a profile directory is marked by another installation.
func TestInstallationID_ForeignProfileMarkerRefused(t *testing.T) {
	root := markerBody(2, testInstallationID, "root", "")
	foreign := markerBody(2, otherInstallationID, "profile", "throwaway")
	refused(t, "foreign profile", "throwaway", root, foreign, testInstallationID, false,
		[]string{"launch", "purge", "reap", "flush", "ownership"})
	// the root itself is fine for this installation, so the refusal above is the profile's.
	f := newIDFixture(t, "throwaway", root, foreign)
	if !f.op("check", testInstallationID, false) {
		t.Error("check refused a root marked by this installation")
	}
	accepted(t, "own profile", "throwaway", root, markerBody(2, testInstallationID, "profile", "throwaway"),
		testInstallationID, false, allIDOps)
}

// (c) version 1 markers: refused everywhere without adoption; accepted by Launch only
// under the explicit option, which rewrites them; reap and flush never adopt.
func TestInstallationID_Version1Markers(t *testing.T) {
	root1 := markerBody(1, "", "root", "")
	prof1 := markerBody(1, "", "profile", "throwaway")
	if root1 != `{"tool":"hats-managed","version":1,"kind":"root"}`+"\n" ||
		prof1 != `{"tool":"hats-managed","version":1,"kind":"profile","hat":"tmp","class":"throwaway"}`+"\n" {
		t.Fatalf("fixture bytes are not the version 1 format: %q %q", root1, prof1)
	}
	refused(t, "v1 without adoption", "throwaway", root1, prof1, testInstallationID, false, allIDOps)
	refused(t, "v1, reap and flush with the option set", "throwaway", root1, prof1, testInstallationID, true,
		[]string{"reap", "flush"})
	// profile-level only: a version 1 profile marker under an adopted (version 2) root.
	refused(t, "v1 profile only", "throwaway", markerBody(2, testInstallationID, "root", ""), prof1,
		testInstallationID, false, []string{"launch", "purge", "reap", "flush", "ownership"})

	// negative control: Launch with the option accepts and rewrites both markers.
	for _, class := range []string{"throwaway", "durable"} {
		stubLaunchSeams(t)
		f := newIDFixture(t, class, root1, markerBody(1, "", "profile", class))
		if err := Launch(context.Background(), f.cfg(testInstallationID, true), Deps{}, "tmp", ""); err != nil {
			t.Fatalf("%s: adopting launch refused: %v", class, err)
		}
		for path, want := range map[string]string{
			filepath.Join(f.root, RootMarkerName):   markerBody(2, testInstallationID, "root", ""),
			filepath.Join(f.dir, ProfileMarkerName): markerBody(2, testInstallationID, "profile", class),
		} {
			if b, err := os.ReadFile(path); err != nil || string(b) != want {
				t.Errorf("%s: marker %s = %q %v, want %q", class, filepath.Base(path), b, err, want)
			}
		}
		if _, err := os.Stat(f.victim); (class == "durable") != (err == nil) {
			t.Errorf("%s: victim presence after launch is wrong (err=%v)", class, err)
		}
		// the rewritten markers are this installation's now and need no option.
		if !f.op("ownership", testInstallationID, false) || !f.op("check", testInstallationID, false) {
			t.Errorf("%s: rewritten markers are not accepted without the option", class)
		}
	}
}

// A version 1 marker that already names an installation is not a valid marker.
func TestInstallationID_Version1WithInstallationKeyInvalid(t *testing.T) {
	root := markerBody(1, testInstallationID, "root", "")
	prof := markerBody(1, testInstallationID, "profile", "throwaway")
	refused(t, "v1 with installation key, adopt", "throwaway", root, prof, testInstallationID, true, allIDOps)

	// isolated: a valid root, so only the malformed profile marker can cause the refusal.
	validRoot := markerBody(2, testInstallationID, "root", "")
	profileOps := []string{"launch", "purge", "reap", "flush", "ownership"}
	refused(t, "v1 profile with installation key under a valid root", "throwaway", validRoot, prof,
		testInstallationID, true, profileOps)
	// controls: the same shapes without the key are accepted under adoption, and a
	// valid version 2 profile is accepted by every operation.
	stubLaunchSeams(t)
	f := newIDFixture(t, "throwaway", validRoot, markerBody(1, "", "profile", "throwaway"))
	if !f.op("launch", testInstallationID, true) {
		t.Error("control: a plain version 1 profile marker under a valid root is refused by adopting launch")
	}
	accepted(t, "valid profile under the same root", "throwaway", validRoot,
		markerBody(2, testInstallationID, "profile", "throwaway"), testInstallationID, true, profileOps)
}

// (d) a version 3 marker is refused everywhere and left untouched; version 2 is accepted.
func TestInstallationID_Version3Refused(t *testing.T) {
	v2root := markerBody(2, testInstallationID, "root", "")
	v2prof := markerBody(2, testInstallationID, "profile", "throwaway")
	v3root := markerBody(3, testInstallationID, "root", "")
	v3prof := markerBody(3, testInstallationID, "profile", "throwaway")
	refused(t, "v3 root", "throwaway", v3root, v2prof, testInstallationID, true, allIDOps)
	refused(t, "v3 profile", "throwaway", v2root, v3prof, testInstallationID, true,
		[]string{"launch", "purge", "reap", "flush", "ownership"})
	accepted(t, "v2", "throwaway", v2root, v2prof, testInstallationID, true, allIDOps)
}

// (e) an empty or malformed installation id refuses every operation.
func TestInstallationID_InvalidIDRefused(t *testing.T) {
	root := markerBody(2, testInstallationID, "root", "")
	prof := markerBody(2, testInstallationID, "profile", "throwaway")
	for name, id := range map[string]string{
		"empty":      "",
		"upper case": strings.ToUpper(testInstallationID),
		"31 chars":   testInstallationID[:31],
		"33 chars":   testInstallationID + "0",
		"non hex":    testInstallationID[:31] + "g",
	} {
		refused(t, "id "+name, "throwaway", root, prof, id, false, allIDOps)
	}
	// an invalid id must not create or mark a fresh root either.
	stubLaunchSeams(t)
	tempHome(t)
	_, fresh := mkRootTree(t)
	f := idFixture{t: t, root: fresh, dir: filepath.Join(fresh, "hat-tmp"), class: "throwaway"}
	if f.op("launch", "", false) {
		t.Error("launch with no installation id succeeded on an absent root")
	}
	if _, err := os.Lstat(filepath.Join(fresh, RootMarkerName)); err == nil {
		t.Error("a root marker was written without an installation id")
	}
	// control: with a valid id the same launch creates and marks the root.
	if !f.op("launch", testInstallationID, false) {
		t.Fatal("launch with a valid id refused an absent root")
	}
	if b, _ := os.ReadFile(filepath.Join(fresh, RootMarkerName)); string(b) != markerBody(2, testInstallationID, "root", "") {
		t.Errorf("root marker = %q", b)
	}
}

// (f) the exact bytes of a version 2 marker: key order tool, version, installation,
// kind, hat, class.
func TestInstallationID_MarkerBytes(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t, "x")
	markRoot(t, root)
	markProfile(t, root, "x", "durable")
	for path, want := range map[string]string{
		filepath.Join(root, RootMarkerName):             `{"tool":"hats-managed","version":2,"installation":"` + testInstallationID + `","kind":"root"}` + "\n",
		filepath.Join(root, "hat-x", ProfileMarkerName): `{"tool":"hats-managed","version":2,"installation":"` + testInstallationID + `","kind":"profile","hat":"x","class":"durable"}` + "\n",
	} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Errorf("%s = %q %v, want %q", filepath.Base(path), b, err, want)
		}
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", filepath.Base(path), fi.Mode().Perm())
		}
	}
}

// Deleting never adopts: purgeManaged strips AdoptLegacy even when a caller sets it.
func TestInstallationID_PurgeNeverAdopts(t *testing.T) {
	root1 := markerBody(1, "", "root", "")
	prof1 := markerBody(1, "", "profile", "throwaway")
	f := newIDFixture(t, "throwaway", root1, prof1)
	if removed, err := purgeManaged(f.dir, f.root, "tmp", Owner{ID: testInstallationID, AdoptLegacy: true}); removed || err == nil {
		t.Errorf("purge of a version 1 profile with AdoptLegacy: removed=%v err=%v", removed, err)
	}
	survives(t, f.victim, "purge with AdoptLegacy")
	// negative control: the same tree, marked as version 2 with the id, is purged.
	g := newIDFixture(t, "throwaway", markerBody(2, testInstallationID, "root", ""), markerBody(2, testInstallationID, "profile", "throwaway"))
	if removed, err := purgeManaged(g.dir, g.root, "tmp", Owner{ID: testInstallationID, AdoptLegacy: true}); !removed || err != nil {
		t.Errorf("purge of an owned profile: removed=%v err=%v", removed, err)
	}
}

// Refusal messages tell the user how to get back to their own folder.
func TestInstallationID_RootRefusalNamesTheWayBack(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	own := Owner{ID: testInstallationID}

	putMarker(t, filepath.Join(root, RootMarkerName), markerBody(1, "", "root", ""))
	_, err := CheckManagedRoot(root, own)
	if err == nil || !strings.Contains(err.Error(), "--adopt-legacy-markers") || strings.Contains(err.Error(), "Choose a new or empty") {
		t.Errorf("version 1 root: want a message naming the flag and no 'choose a new' advice, got %v", err)
	}
	if _, err := CheckManagedRoot(root, Owner{ID: testInstallationID, AdoptLegacy: true}); err != nil {
		t.Errorf("control: with adoption the root is accepted: %v", err)
	}

	putMarker(t, filepath.Join(root, RootMarkerName), markerBody(2, otherInstallationID, "root", ""))
	_, err = CheckManagedRoot(root, own)
	if err == nil || !strings.Contains(err.Error(), "set installation_id") || strings.Contains(err.Error(), "Choose a new or empty") {
		t.Errorf("foreign root: want the way back and no 'choose a new' advice, got %v", err)
	}

	unmarked := filepath.Join(t.TempDir(), "plain")
	plantFile(t, filepath.Join(unmarked, "x"))
	if _, err := CheckManagedRoot(unmarked, own); err == nil || !strings.Contains(err.Error(), "Choose a new or empty") {
		t.Errorf("control: an unmarked root must be refused with its advice: %v", err)
	}
}

// A leftover .adopt file is not this invocation's: adoption uses its own unique
// temporary name, succeeds, and leaves the leftover alone.
func TestInstallationID_AdoptionSurvivesLeftoverTempFile(t *testing.T) {
	f := newIDFixture(t, "throwaway", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "throwaway"))
	stubLaunchSeams(t)
	putMarker(t, filepath.Join(f.root, RootMarkerName+".adopt"), "stale")
	if err := Launch(context.Background(), f.cfg(testInstallationID, true), Deps{}, "tmp", ""); err != nil {
		t.Fatalf("launch with a leftover .adopt file: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(f.root, RootMarkerName+".adopt")); err != nil || string(b) != "stale" {
		t.Errorf("the pre-existing file was touched: %q %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, RootMarkerName)); !strings.Contains(string(b), `"version":2`) {
		t.Errorf("root marker not adopted: %s", b)
	}
	leftovers, _ := filepath.Glob(filepath.Join(f.root, RootMarkerName+".adopt-*"))
	if len(leftovers) != 0 {
		t.Errorf("own temporary files left behind: %v", leftovers)
	}
}

// Pre-existing entries at the old fixed temporary name (a large file, a symlink, an
// empty directory) are never removed by adoption, which succeeds regardless.
func TestInstallationID_AdoptionNeverRemovesPreexistingEntries(t *testing.T) {
	cases := map[string]func(t *testing.T, path, target string){
		"large file": func(t *testing.T, path, _ string) {
			if err := os.WriteFile(path, make([]byte, 8192), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, path, target string) {
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		},
		"empty directory": func(t *testing.T, path, _ string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, plant := range cases {
		f := newIDFixture(t, "throwaway", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "throwaway"))
		stubLaunchSeams(t)
		path := filepath.Join(f.root, RootMarkerName+".adopt")
		plant(t, path, f.victim)
		before, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := Launch(context.Background(), f.cfg(testInstallationID, true), Deps{}, "tmp", ""); err != nil {
			t.Fatalf("%s: launch: %v", name, err)
		}
		after, err := os.Lstat(path)
		if err != nil || after.Mode() != before.Mode() || after.Size() != before.Size() {
			t.Errorf("%s: the pre-existing entry was removed or changed (%v)", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(f.root, RootMarkerName)); !strings.Contains(string(b), `"version":2`) {
			t.Errorf("%s: root marker not adopted: %s", name, b)
		}
	}
}

// writeMarker never touches an entry that is already there; a failed publish removes
// only the temporary file adoption created itself.
func TestInstallationID_FailedAdoptionCleansOnlyItsOwnTemp(t *testing.T) {
	f := newIDFixture(t, "throwaway", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "throwaway"))
	rh, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	own := Owner{ID: testInstallationID, AdoptLegacy: true}
	existing := filepath.Join(f.root, "existing")
	putMarker(t, existing, "keep me")
	if err := writeMarker(rh, "existing", marker{Kind: "root"}, own); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("writeMarker over an existing file: %v", err)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep me" {
		t.Errorf("writeMarker changed an existing file: %q", b)
	}

	// the publish fails because the marker path becomes a non-empty directory.
	old := adoptBeforePublish
	defer func() { adoptBeforePublish = old }()
	adoptBeforePublish = func(string) {
		marker := filepath.Join(f.root, RootMarkerName)
		os.Remove(marker)
		os.Mkdir(marker, 0o700)
		os.WriteFile(filepath.Join(marker, "x"), []byte("x"), 0o600)
	}
	m, err := readMarker(rh, RootMarkerName, own)
	if err != nil {
		t.Fatal(err)
	}
	if err := adoptMarker(rh, RootMarkerName, m, own); err == nil {
		t.Fatal("adoption into a directory succeeded")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(f.root, RootMarkerName+".adopt-*")); len(leftovers) != 0 {
		t.Errorf("the failed adoption left its temporary file: %v", leftovers)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep me" {
		t.Errorf("an unrelated file was touched: %q", b)
	}
}

// Two installations adopting the same version 1 marker: the second waits for the first
// and then refuses instead of overwriting the first's version 2 marker.
func TestInstallationID_AdoptionsAreSerialized(t *testing.T) {
	f := newIDFixture(t, "throwaway", markerBody(1, "", "root", ""), markerBody(1, "", "profile", "throwaway"))
	rh, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	a := Owner{ID: testInstallationID, AdoptLegacy: true}
	b := Owner{ID: otherInstallationID, AdoptLegacy: true}
	m, err := readMarker(rh, RootMarkerName, a)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := readMarker(rh, RootMarkerName, b)
	if err != nil {
		t.Fatal(err)
	}

	// both read version 1 above; A stops just before it publishes, and B starts.
	old := adoptBeforePublish
	defer func() { adoptBeforePublish = old }()
	bDone := make(chan error, 1)
	var once sync.Once
	var bFinishedEarly bool
	adoptBeforePublish = func(string) {
		once.Do(func() {
			go func() { bDone <- adoptMarker(rh, RootMarkerName, mb, b) }()
			select {
			case <-bDone:
				bFinishedEarly = true
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
	if err := adoptMarker(rh, RootMarkerName, m, a); err != nil {
		t.Fatalf("first adoption: %v", err)
	}
	if bFinishedEarly {
		t.Fatal("the second adoption ran while the first held the lock")
	}
	if err := <-bDone; err == nil {
		t.Error("the second adoption overwrote the first's marker instead of refusing")
	}
	want := markerBody(2, testInstallationID, "root", "")
	if got, _ := os.ReadFile(filepath.Join(f.root, RootMarkerName)); string(got) != want {
		t.Errorf("root marker = %q, want the first installation's %q", got, want)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(f.root, RootMarkerName+".adopt-*")); len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}

	// control: the same installation adopting again is a no-op success.
	if err := adoptMarker(rh, RootMarkerName, m, a); err != nil {
		t.Errorf("repeat adoption by the owner: %v", err)
	}
}
