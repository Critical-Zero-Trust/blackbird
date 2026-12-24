package browser

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var applyHats = []ManagedHat{{Name: "keep", Class: "durable"}, {Name: "tmp", Class: "throwaway"}}

func TestEnsureManagedCreatesAndPlanAgrees(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	os.MkdirAll(filepath.Dir(root), 0o700) // apply creates no parent of the root
	plan, err := PlanManaged(root, applyHats, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(root); err == nil {
		t.Fatal("PlanManaged wrote")
	}
	got, err := EnsureManaged(root, applyHats, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan, got) {
		t.Errorf("plan %+v != result %+v", plan, got)
	}
	if st, err := CheckManagedRoot(root, testOwner); err != nil || st != RootMarked {
		t.Errorf("root: %q %v", st, err)
	}
	for _, h := range applyHats {
		if st, err := ProfileOwnership(root, h.Name, h.Class, testOwner); err != nil || st != "owned" {
			t.Errorf("%s: %q %v", h.Name, st, err)
		}
	}
	again, err := EnsureManaged(root, applyHats, testOwner)
	if err != nil || len(again.Folders) != 0 || len(again.Markers) != 0 || len(again.Kept) != 3 {
		t.Errorf("second run: %+v %v", again, err)
	}
}

func TestEnsureManagedIgnoresAdoptLegacy(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	os.MkdirAll(filepath.Dir(root), 0o700) // apply creates no parent of the root
	os.MkdirAll(root, 0o700)
	os.WriteFile(filepath.Join(root, RootMarkerName), []byte(`{"tool":"hats-managed","version":1,"kind":"root"}`+"\n"), 0o600)
	own := Owner{ID: testInstallationID, AdoptLegacy: true}
	if _, err := EnsureManaged(root, applyHats, own); err == nil {
		t.Fatal("a version 1 root was adopted by EnsureManaged")
	}
	b, _ := os.ReadFile(filepath.Join(root, RootMarkerName))
	if string(b) != `{"tool":"hats-managed","version":1,"kind":"root"}`+"\n" {
		t.Errorf("marker rewritten: %s", b)
	}
	if _, err := os.Lstat(filepath.Join(root, "hat-keep")); err == nil {
		t.Error("hat folder made under a refused root")
	}
}

func TestEnsureManagedRefusesBeforeAnyWrite(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	os.MkdirAll(filepath.Dir(root), 0o700) // apply creates no parent of the root
	if _, err := EnsureManaged(root, nil, testOwner); err != nil {
		t.Fatal(err)
	}
	// "tmp" folder holds data and no marker: the whole call is refused, "keep" is not made.
	os.MkdirAll(filepath.Join(root, "hat-tmp"), 0o700)
	os.WriteFile(filepath.Join(root, "hat-tmp", "data"), []byte("x"), 0o600)
	res, err := EnsureManaged(root, applyHats, testOwner)
	if err == nil {
		t.Fatal("accepted a folder with data and no marker")
	}
	if len(res.Folders)+len(res.Markers) != 0 {
		t.Errorf("reported creations on refusal: %+v", res)
	}
	if _, err := os.Lstat(filepath.Join(root, "hat-keep")); err == nil {
		t.Error("hat-keep was made although another hat was refused")
	}
}

func TestEnsureManagedCreatesNoParentOfTheRoot(t *testing.T) {
	home := tempHome(t)
	root := filepath.Join(home, "a", "b", "profiles")
	before := snapTree(t, home)
	if _, err := PlanManaged(root, applyHats, testOwner); err == nil || !strings.Contains(err.Error(), filepath.Join(home, "a", "b")) {
		t.Errorf("PlanManaged: %v", err)
	}
	res, err := EnsureManaged(root, applyHats, testOwner)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, "a", "b")) {
		t.Fatalf("a missing parent was not refused by name: %v", err)
	}
	if len(res.Folders)+len(res.Markers) != 0 || snapTree(t, home) != before {
		t.Errorf("a refusal wrote: %+v", res)
	}
}

func TestEnsureManagedAdoptsEmptyFolderOnlyWithMarker(t *testing.T) {
	tempHome(t)
	_, root := mkRootTree(t)
	os.MkdirAll(filepath.Dir(root), 0o700) // apply creates no parent of the root
	os.MkdirAll(root, 0o700)
	os.MkdirAll(filepath.Join(root, "hat-keep"), 0o700)
	// root is empty except for hat-keep => unmarked non-empty: refused.
	if _, err := EnsureManaged(root, applyHats, testOwner); err == nil {
		t.Fatal("non-empty unmarked root accepted")
	}
	// An empty root is adopted: marker listed, folder Kept.
	os.Remove(filepath.Join(root, "hat-keep"))
	res, err := EnsureManaged(root, applyHats[:1], testOwner)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Kept) != 1 || res.Kept[0] != root || len(res.Markers) != 2 {
		t.Errorf("result %+v", res)
	}
}
