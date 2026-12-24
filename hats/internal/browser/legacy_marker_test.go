package browser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyPurgeRefusesOwnershipMarkers(t *testing.T) {
	for _, markerName := range []string{RootMarkerName, ProfileMarkerName} {
		for _, location := range []string{"above", "at", "below"} {
			t.Run(markerName+"/"+location, func(t *testing.T) {
				home := tempHome(t)
				target := filepath.Join(home, "Library", "Application Support", "legacy-browser", "legacy")
				victim := filepath.Join(target, "keep")
				plantFile(t, victim)

				var markerPath string
				switch location {
				case "above":
					markerPath = filepath.Join(filepath.Dir(target), markerName)
				case "at":
					markerPath = filepath.Join(target, markerName)
				case "below":
					markerPath = filepath.Join(target, "nested", markerName)
				}
				plantFile(t, markerPath)

				if err := purgeThrowawayProfileIn(target, "", Owner{}); err == nil {
					t.Errorf("legacy purge of %q with marker %s %s target returned nil", target, markerName, location)
				}
				survives(t, victim, "legacy purge with ownership marker "+location)
			})
		}
	}
}

func TestLegacyPurgeStillRemovesUnmarkedDirectory(t *testing.T) {
	home := tempHome(t)
	target := filepath.Join(home, "Library", "Application Support", "legacy-browser", "legacy")
	victim := filepath.Join(target, "keep")
	plantFile(t, victim)

	if err := purgeThrowawayProfileIn(target, "", Owner{}); err != nil {
		t.Fatalf("legacy purge of an unmarked directory: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("unmarked directory survived legacy purge: stat err=%v", err)
	}
}

func TestLegacyPurgeFindsMarkerAboveSymlinkedParent(t *testing.T) {
	home := tempHome(t)
	physicalParent := filepath.Join(home, "physical")
	physicalRoot := filepath.Join(physicalParent, "legacy-browser")
	if err := os.MkdirAll(filepath.Join(physicalRoot, "legacy"), 0o700); err != nil {
		t.Fatal(err)
	}
	plantFile(t, filepath.Join(physicalParent, RootMarkerName))
	alias := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physicalRoot, alias); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(alias, "legacy")
	victim := filepath.Join(target, "keep")
	plantFile(t, victim)

	if err := purgeThrowawayProfileIn(target, "", Owner{}); err == nil {
		t.Error("legacy purge through a symlinked parent ignored the physical ancestor marker")
	}
	survives(t, victim, "physical ancestor marker reached through a symlinked parent")
}

func TestLegacyPurgePurgesUnmarkedDirectoryThroughSymlinkedParent(t *testing.T) {
	home := tempHome(t)
	physicalParent := filepath.Join(home, "physical")
	physicalRoot := filepath.Join(physicalParent, "legacy-browser")
	victim := filepath.Join(physicalRoot, "legacy", "keep")
	plantFile(t, victim)

	alias := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	if err := os.MkdirAll(filepath.Dir(alias), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physicalRoot, alias); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(alias, "legacy")

	if err := purgeThrowawayProfileIn(target, "", Owner{}); err != nil {
		t.Fatalf("legacy purge without a marker through a symlinked parent: %v", err)
	}
	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Errorf("unmarked victim survived legacy purge through a symlinked parent: stat err=%v", err)
	}
}

func TestLegacyPurgeChecksTheRawRemoveAllPath(t *testing.T) {
	home := tempHome(t)
	physicalParent := filepath.Join(home, "physical")
	physicalRoot := filepath.Join(physicalParent, "legacy-browser")
	target := filepath.Join(physicalRoot, "legacy")
	rawParent := filepath.Join(physicalRoot, "branch")
	victim := filepath.Join(rawParent, "legacy", "keep")
	plantFile(t, victim)
	plantFile(t, filepath.Join(rawParent, ProfileMarkerName))

	logicalRoot := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	link := filepath.Join(logicalRoot, "link")
	if err := os.MkdirAll(filepath.Dir(logicalRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physicalRoot, logicalRoot); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(rawParent, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(child, link); err != nil {
		t.Fatal(err)
	}
	rawTarget := link + string(filepath.Separator) + ".." + string(filepath.Separator) + "legacy"
	if filepath.Clean(rawTarget) == target {
		t.Fatal("test setup does not distinguish the raw and cleaned paths")
	}
	rawInfo, err := os.Stat(rawTarget)
	if err != nil {
		t.Fatalf("stat raw target: %v", err)
	}
	decoy := filepath.Join(filepath.Clean(rawTarget), "decoy")
	plantFile(t, decoy)
	cleanInfo, err := os.Stat(filepath.Clean(rawTarget))
	if err != nil || os.SameFile(rawInfo, cleanInfo) {
		t.Fatalf("raw and cleaned paths unexpectedly resolve to the same folder: stat err=%v", err)
	}

	if err := purgeThrowawayProfileIn(rawTarget, "", Owner{}); err == nil {
		t.Error("legacy purge inspected the cleaned decoy path instead of the raw RemoveAll path")
	}
	survives(t, victim, "physical target addressed through symlink/..")
	survives(t, decoy, "cleaned path decoy")
}

func TestLegacyPurgePurgesUnmarkedRawPathThroughSymlinkParent(t *testing.T) {
	home := tempHome(t)
	physicalParent := filepath.Join(home, "physical")
	physicalRoot := filepath.Join(physicalParent, "legacy-browser")
	target := filepath.Join(physicalRoot, "legacy")
	victim := filepath.Join(target, "keep")
	plantFile(t, victim)

	logicalRoot := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	child := filepath.Join(physicalRoot, "child")
	if err := os.MkdirAll(filepath.Dir(logicalRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(physicalRoot, logicalRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(logicalRoot, "link")
	if err := os.Symlink(child, link); err != nil {
		t.Fatal(err)
	}
	rawTarget := link + string(filepath.Separator) + ".." + string(filepath.Separator) + "legacy"

	if err := purgeThrowawayProfileIn(rawTarget, "", Owner{}); err != nil {
		t.Fatalf("legacy purge without a marker through a raw symlink/.. path: %v", err)
	}
	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Errorf("unmarked victim survived legacy purge through a raw symlink/.. path: stat err=%v", err)
	}
}

func TestLegacyPurgeDoesNotFollowFinalSymlink(t *testing.T) {
	home := tempHome(t)
	logicalRoot := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	target := filepath.Join(home, "physical", "marked")
	victim := filepath.Join(target, "keep")
	plantFile(t, victim)
	plantFile(t, filepath.Join(target, RootMarkerName))

	link := filepath.Join(logicalRoot, "legacy")
	if err := os.MkdirAll(logicalRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := purgeThrowawayProfileIn(link, "", Owner{}); err != nil {
		t.Fatalf("purge final symlink: %v", err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("final symlink survived purge: lstat err=%v", err)
	}
	survives(t, victim, "final symlink target")
}

func TestLegacyPurgeAllowsSearchableOnlyAncestor(t *testing.T) {
	home := tempHome(t)
	parent := filepath.Join(home, "Library", "Application Support", "legacy-browser")
	target := filepath.Join(parent, "legacy")
	victim := filepath.Join(target, "keep")
	plantFile(t, victim)

	if err := os.Chmod(parent, 0o311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Errorf("restore parent permissions: %v", err)
		}
	})
	if _, err := os.ReadDir(parent); err == nil {
		t.Skip("the current user can list the execute-only test parent")
	}

	if !safeToPurge(target) {
		t.Fatal("safeToPurge rejected a target below a searchable-only ancestor")
	}
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := purgeThrowawayProfileIn(target, "", Owner{}); err != nil {
		t.Fatalf("legacy purge after restoring parent permissions: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("unmarked directory survived legacy purge: stat err=%v", err)
	}
}
