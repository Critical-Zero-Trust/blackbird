package browser

// The upgrade test: an older version against a newer marker, and the reverse, on real files. A version that writes marker version 2
// (this package) and a version that reads only version 1 are run against real marker files
// in temporary folders, in both directions.
//
// The version 1 reader is a stand-in built from the version 1 code of an earlier version
// of this package, not an invention: readMarker, marshalMarker and writeMarker below are
// the bodies those three functions had before the installation id was added to the
// ownership markers, with three mechanical
// changes: the names carry a v1 prefix; the constants are inlined; the marker type has
// no Installation field, which is exactly why the version 1 reader's re-encode check
// refuses a version 2 file (an older version refuses a newer marker as
// unexpected content). Nothing else was altered.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type v1Marker struct {
	Tool    string `json:"tool"`
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	Hat     string `json:"hat,omitempty"`
	Class   string `json:"class,omitempty"`
}

const (
	v1Tool    = "hats-managed"
	v1Version = 1
	v1MaxSize = 4096
)

func v1ReadMarker(rh *os.Root, rel string) (v1Marker, error) {
	var m v1Marker
	fi, err := rh.Lstat(rel)
	if err != nil {
		return m, err
	}
	if !fi.Mode().IsRegular() {
		return m, fmt.Errorf("%s is not a regular file", rel)
	}
	if fi.Size() > v1MaxSize {
		return m, fmt.Errorf("%s is not a valid marker: too large", rel)
	}
	f, err := rh.Open(rel)
	if err != nil {
		return m, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, v1MaxSize+1))
	if err != nil {
		return m, err
	}
	if len(b) > v1MaxSize {
		return m, fmt.Errorf("%s is not a valid marker: too large", rel)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return v1Marker{}, fmt.Errorf("%s is not a valid marker: %w", rel, err)
	}
	if want, err := v1MarshalMarker(m); err != nil || !bytes.Equal(want, b) {
		return v1Marker{}, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
	}
	if m.Tool != v1Tool || m.Version != v1Version {
		return v1Marker{}, fmt.Errorf("%s is not a marker written by this tool", rel)
	}
	switch m.Kind {
	case "root":
		if m.Hat != "" || m.Class != "" {
			return v1Marker{}, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
	case "profile":
		if m.Hat == "" || (m.Class != "durable" && m.Class != "throwaway") {
			return v1Marker{}, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
		}
	default:
		return v1Marker{}, fmt.Errorf("%s is not a valid marker: unexpected content", rel)
	}
	return m, nil
}

func v1MarshalMarker(m v1Marker) ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func v1WriteMarker(rh *os.Root, rel string, m v1Marker) error {
	m.Tool = v1Tool
	m.Version = v1Version
	b, err := v1MarshalMarker(m)
	if err != nil {
		return err
	}
	f, err := rh.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// v1CanAct is what the version 1 guard asked of a root before it used or
// deleted anything in it: both markers must read. It reads only.
func v1CanAct(root, hatDir string) error {
	rh, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer rh.Close()
	if _, err := v1ReadMarker(rh, RootMarkerName); err != nil {
		return fmt.Errorf("root: %w", err)
	}
	rel, err := filepath.Rel(root, hatDir)
	if err != nil {
		return err
	}
	if _, err := v1ReadMarker(rh, filepath.Join(rel, ProfileMarkerName)); err != nil {
		return fmt.Errorf("profile: %w", err)
	}
	return nil
}

// v1WriteTree lays down, with the version 1 writer, a root marker and the profile
// marker for hat "tmp" of the given class, plus a victim file in the profile.
func v1WriteTree(t *testing.T, class string) idFixture {
	t.Helper()
	tempHome(t)
	w2RequireTempHome(t)
	_, root := mkRootTree(t)
	dir := filepath.Join(root, "hat-tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rh, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	if err := v1WriteMarker(rh, RootMarkerName, v1Marker{Kind: "root"}); err != nil {
		t.Fatal(err)
	}
	if err := v1WriteMarker(rh, filepath.Join("hat-tmp", ProfileMarkerName), v1Marker{Kind: "profile", Hat: "tmp", Class: class}); err != nil {
		t.Fatal(err)
	}
	f := idFixture{t: t, root: root, dir: dir, class: class, victim: filepath.Join(dir, "victim")}
	plantFile(t, f.victim)
	return f
}

// The stand-in is faithful: the bytes its writer produces are the version 1 marker
// bytes the current tests pin (markerBody), and its reader reads them back.
func TestUpgrade_StandInWritesAndReadsVersion1(t *testing.T) {
	f := v1WriteTree(t, "throwaway")
	for path, want := range map[string]string{
		filepath.Join(f.root, RootMarkerName):   markerBody(1, "", "root", ""),
		filepath.Join(f.dir, ProfileMarkerName): markerBody(1, "", "profile", "throwaway"),
	} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Fatalf("%s = %q %v, want %q", filepath.Base(path), b, err, want)
		}
	}
	if err := v1CanAct(f.root, f.dir); err != nil {
		t.Fatalf("control: the version 1 reader refuses version 1 markers: %v", err)
	}
}

// Direction 1: a version that reads only version 1 meets markers written by the current
// version, through the current version's own write path (Launch on an absent root). It
// refuses them, and every byte of the tree is as it was.
func TestUpgrade_OlderCoreRefusesNewerMarkers(t *testing.T) {
	for _, class := range []string{"throwaway", "durable"} {
		t.Run(class, func(t *testing.T) {
			stubLaunchSeams(t)
			tempHome(t)
			w2RequireTempHome(t)
			_, root := mkRootTree(t)
			f := idFixture{t: t, root: root, dir: filepath.Join(root, "hat-tmp"), class: class,
				victim: filepath.Join(root, "hat-tmp", "victim")}
			if err := Launch(context.Background(), f.cfg(testInstallationID, false), Deps{}, "tmp", ""); err != nil {
				t.Fatalf("the current version could not create and mark the tree: %v", err)
			}
			plantFile(t, f.victim)
			for path, want := range map[string]string{
				filepath.Join(root, RootMarkerName):     markerBody(2, testInstallationID, "root", ""),
				filepath.Join(f.dir, ProfileMarkerName): markerBody(2, testInstallationID, "profile", class),
			} {
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Fatalf("written marker %s = %q %v, want version 2 bytes", filepath.Base(path), b, err)
				}
			}
			before := treeHash(t, filepath.Dir(root))
			err := v1CanAct(root, f.dir)
			if err == nil || !strings.Contains(err.Error(), "unexpected content") {
				t.Fatalf("the version 1 reader did not refuse a version 2 root marker as unexpected content: %v", err)
			}
			// each marker alone, so one cannot hide behind the other.
			rh, _ := os.OpenRoot(root)
			defer rh.Close()
			for _, rel := range []string{RootMarkerName, filepath.Join("hat-tmp", ProfileMarkerName)} {
				if _, err := v1ReadMarker(rh, rel); err == nil {
					t.Errorf("the version 1 reader accepted %s written by the current version", rel)
				}
			}
			survives(t, f.victim, "older version meeting a newer marker")
			if treeHash(t, filepath.Dir(root)) != before {
				t.Error("the tree changed")
			}
		})
	}
}

// Direction 1, continued: a marker of a version no version of the package knows (3) is refused by the
// version 1 reader (the stand-in) and by the current reader, for the same reason: never
// guess at a format. The second half runs the current version on version 3 markers (the
// same cases as TestInstallationID_Version3Refused), so reading version 3 as version 2
// in the real reader fails this test too.
func TestUpgrade_Version3RefusedByStandInAndByCurrentCore(t *testing.T) {
	f := newIDFixture(t, "throwaway", markerBody(3, testInstallationID, "root", ""), markerBody(3, testInstallationID, "profile", "throwaway"))
	w2RequireTempHome(t)
	before := treeHash(t, filepath.Dir(f.root))
	if err := v1CanAct(f.root, f.dir); err == nil {
		t.Fatal("the version 1 reader accepted version 3 markers")
	}
	if treeHash(t, filepath.Dir(f.root)) != before {
		t.Error("the tree changed")
	}
	v2root := markerBody(2, testInstallationID, "root", "")
	v2prof := markerBody(2, testInstallationID, "profile", "throwaway")
	v3root := markerBody(3, testInstallationID, "root", "")
	v3prof := markerBody(3, testInstallationID, "profile", "throwaway")
	refused(t, "current version, v3 root", "throwaway", v3root, v2prof, testInstallationID, true, allIDOps)
	refused(t, "current version, v3 profile", "throwaway", v2root, v3prof, testInstallationID, true,
		[]string{"launch", "purge", "reap", "flush", "ownership"})
}

// Direction 2: the current version meets markers written by the version 1 writer. Without
// the adoption step every operation refuses and the tree is byte for byte unchanged;
// the adopting launch rewrites both markers to version 2; the version 1 reader then
// refuses what it accepted before (the upgrade is one way, and the old version stops
// using the root rather than misreading it).
func TestUpgrade_NewerCoreMeetsVersion1Markers(t *testing.T) {
	for _, class := range []string{"throwaway", "durable"} {
		t.Run(class, func(t *testing.T) {
			stubLaunchSeams(t)
			// refused without adoption, by every operation, tree untouched.
			for _, op := range allIDOps {
				f := v1WriteTree(t, class)
				before := treeHash(t, filepath.Dir(f.root))
				if f.op(op, testInstallationID, false) {
					t.Errorf("%s: the current version accepted version 1 markers without adoption", op)
				}
				survives(t, f.victim, op)
				if treeHash(t, filepath.Dir(f.root)) != before {
					t.Errorf("%s: the tree changed", op)
				}
			}
			// adoption: launch with the option rewrites both markers, keeps the data of a
			// durable profile, and the version 1 reader no longer reads them.
			f := v1WriteTree(t, class)
			if err := v1CanAct(f.root, f.dir); err != nil {
				t.Fatalf("control: the version 1 reader refuses the markers its own writer made: %v", err)
			}
			if err := Launch(context.Background(), f.cfg(testInstallationID, true), Deps{}, "tmp", ""); err != nil {
				t.Fatalf("adopting launch refused: %v", err)
			}
			for path, want := range map[string]string{
				filepath.Join(f.root, RootMarkerName):   markerBody(2, testInstallationID, "root", ""),
				filepath.Join(f.dir, ProfileMarkerName): markerBody(2, testInstallationID, "profile", class),
			} {
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Errorf("after adoption %s = %q %v, want version 2 bytes", filepath.Base(path), b, err)
				}
			}
			if _, err := os.Stat(f.victim); (class == "durable") != (err == nil) {
				t.Errorf("victim presence after launch is wrong for %s (err=%v)", class, err)
			}
			if err := v1CanAct(f.root, f.dir); err == nil {
				t.Error("the version 1 reader still reads the root after the upgrade")
			}
			if !f.op("check", testInstallationID, false) || !f.op("ownership", testInstallationID, false) {
				t.Error("the upgraded markers are not accepted by the current version without the option")
			}
		})
	}
}
