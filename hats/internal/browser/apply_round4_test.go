package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recordedFolders collects every folder and marker the journal was told about.
type recordedPaths struct{ folders, markers []string }

func (r *recordedPaths) Record(f, m []string) error {
	r.folders = append(r.folders, f...)
	r.markers = append(r.markers, m...)
	return nil
}

// replaceWithOwnMarked moves victim away and renames in a folder that carries this
// installation's marker (and, when data is set, a foreign file).
func replaceWithOwnMarked(t *testing.T, victim, scratch string, root bool, data bool) {
	t.Helper()
	os.Rename(victim, scratch+"-moved")
	os.MkdirAll(scratch, 0o700)
	if data {
		foreignData(scratch)
	}
	r, err := os.OpenRoot(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if root {
		writeMarker(r, RootMarkerName, marker{Kind: "root"}, testOwner)
	} else {
		writeMarker(r, ProfileMarkerName, marker{Kind: "profile", Hat: "tmp", Class: "throwaway"}, testOwner)
	}
	r.Close()
	os.Rename(scratch, victim)
}

// A folder this run's Mkdir made is recorded only with this run's own marker create:
// a replacement that carries this installation's marker is not recorded, exit non-zero.
func TestRound4_MadeFolderReplacedByOwnMarkedFolderIsNotRecorded(t *testing.T) {
	for _, target := range []string{"hat", "root"} {
		for _, data := range []bool{true, false} {
			name := target + "/marker-only"
			if data {
				name = target + "/marker+data"
			}
			t.Run(name, func(t *testing.T) {
				home := tempHome(t)
				root := filepath.Join(home, "profiles")
				victim := root
				scratch := filepath.Join(home, "f")
				if target == "hat" {
					if _, err := EnsureManaged(root, nil, testOwner); err != nil {
						t.Fatal(err)
					}
					victim = filepath.Join(root, "hat-tmp")
					scratch = filepath.Join(root, "f")
				}
				old := applyAfterMkdir
				applyAfterMkdir = func(p string) {
					if p == victim {
						replaceWithOwnMarked(t, victim, scratch, target == "root", data)
					}
				}
				t.Cleanup(func() { applyAfterMkdir = old })
				j := &recordedPaths{}
				_, err := EnsureManagedJournaled(root, []ManagedHat{{Name: "tmp", Class: "throwaway"}}, testOwner, j)
				if err == nil {
					t.Fatal("a replacement folder carrying this installation's marker was accepted")
				}
				if !strings.Contains(err.Error(), "NOT recorded") {
					t.Errorf("error does not say not recorded: %v", err)
				}
				if has(j.folders, victim) || len(j.markers) != 0 {
					t.Errorf("recorded folders %v markers %v", j.folders, j.markers)
				}
			})
		}
	}
}

// The root swapped just before the root handle opens, for an own-marked data folder.
func TestRound4_RootSwappedBeforeHandleForOwnMarkedDataFolderIsNotRecorded(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	old := applyBeforeRootHandle
	applyBeforeRootHandle = func(p string) {
		if p == root {
			replaceWithOwnMarked(t, root, filepath.Join(home, "f"), true, true)
		}
	}
	t.Cleanup(func() { applyBeforeRootHandle = old })
	j := &recordedPaths{}
	_, err := EnsureManagedJournaled(root, applyHats, testOwner, j)
	if err == nil || !strings.Contains(err.Error(), "NOT recorded") {
		t.Fatalf("err = %v", err)
	}
	if has(j.folders, root) || len(j.markers) != 0 {
		t.Errorf("recorded folders %v markers %v", j.folders, j.markers)
	}
}

// A hat folder that existed before this run and already carries this installation's
// marker keeps today's behaviour: nothing recorded, no error.
func TestRound4_ExistingOwnMarkedFolderStaysIdempotent(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "profiles")
	if _, err := EnsureManaged(root, applyHats, testOwner); err != nil {
		t.Fatal(err)
	}
	j := &recordedPaths{}
	if _, err := EnsureManagedJournaled(root, applyHats, testOwner, j); err != nil {
		t.Fatal(err)
	}
	if len(j.folders)+len(j.markers) != 0 {
		t.Errorf("second run recorded %v %v", j.folders, j.markers)
	}
}
