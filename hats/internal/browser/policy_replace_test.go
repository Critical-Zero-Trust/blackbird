package browser

// The replacing writer (ReplaceOwned) and the remover
// (RemoveInstalled) of the machine-wide policy file. Every test points the install
// seams at a temporary path (policySeams); none reads or writes under /Library.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const integrationOwner = "integration"

// installedStates are the states of the installed file the rules distinguish.
var installedStates = map[string]string{
	"unmarked (the integration's legacy file)": "<dict>\n    <key>Legacy</key>\n    <true/>\n</dict>\n",
	"marked by the integration":                "<dict>\n    <!-- policy-owner: integration -->\n    <key>Old</key>\n    <true/>\n</dict>\n",
	"marked by hats":                           "<dict>\n    <!-- policy-owner: hats:abc -->\n    <key>Old</key>\n    <true/>\n</dict>\n",
	"marked by another owner":                  "<dict>\n    <!-- policy-owner: other-tool -->\n    <key>Old</key>\n    <true/>\n</dict>\n",
	"malformed marker":                         "<dict>\n    <!-- policy-owner: hats:abc \n    <key>Old</key>\n</dict>\n",
	"two markers":                              "<!-- policy-owner: hats:abc -->\n<!-- policy-owner: hats:abc -->\n",
}

// ReplaceOwned replaces the file in every one of those states, writing its
// own marker, and prints the difference first. Negative control, in the same loop:
// the hats rule (InstallOwned) refuses every state but its own.
func TestReplaceOwned_ReplacesEveryInstalledState(t *testing.T) {
	for name, existing := range installedStates {
		path, _ := policySeams(t, 0)
		put(t, path, []byte(existing))
		// Negative control: the hats rule refuses the file (it is none of its own).
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:zzz"); err == nil {
			t.Errorf("%s: the hats writer replaced a file that is not its own", name)
		}
		if got := read(t, path); string(got) != existing {
			t.Errorf("%s: the hats writer's refusal changed the file", name)
		}
		var out bytes.Buffer
		_, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, &out)
		if err != nil {
			t.Errorf("%s: ReplaceOwned refused: %v", name, err)
			continue
		}
		want, _ := MarkedPolicy([]byte(bodyPlist), integrationOwner)
		if got := read(t, path); !bytes.Equal(got, want) {
			t.Errorf("%s: installed bytes are not the new policy with the integration's marker:\n%s", name, got)
		}
		if o, ok, bad := PolicyOwner(read(t, path)); !ok || bad || o != integrationOwner {
			t.Errorf("%s: owner after = %q %v %v", name, o, ok, bad)
		}
		if !strings.Contains(out.String(), "policy difference") {
			t.Errorf("%s: no difference was printed:\n%s", name, out.String())
		}
		if strings.Contains(existing, "<key>Old</key>") && !strings.Contains(out.String(), "  - Old") {
			t.Errorf("%s: the difference does not name the dropped key:\n%s", name, out.String())
		}
		if !strings.Contains(out.String(), "  + A") {
			t.Errorf("%s: the difference does not name the added key:\n%s", name, out.String())
		}
	}
}

// The difference is printed before anything is written: when the writer sees the
// output, the installed file still has its old bytes.
func TestReplaceOwned_DifferenceIsPrintedBeforeTheWrite(t *testing.T) {
	path, _ := policySeams(t, 0)
	old := installedStates["marked by hats"]
	put(t, path, []byte(old))
	var sawOld bool
	w := writerFunc(func(p []byte) (int, error) {
		if string(read(t, path)) == old {
			sawOld = true
		}
		return len(p), nil
	})
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, w); err != nil {
		t.Fatal(err)
	}
	if !sawOld {
		t.Error("the difference was printed after the file was replaced, or not at all")
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Negative control: a file already identical to the new bytes prints no difference.
func TestReplaceOwned_IdenticalFilePrintsNoDifference(t *testing.T) {
	path, _ := policySeams(t, 0)
	same, _ := MarkedPolicy([]byte(bodyPlist), integrationOwner)
	put(t, path, same)
	var out bytes.Buffer
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, &out); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); strings.Contains(s, "policy difference") || strings.Contains(s, "  + ") || strings.Contains(s, "  - ") || !strings.Contains(s, "already has exactly this content") {
		t.Errorf("an identical file printed a difference: %q", s)
	}
	// And a different file does (the control for the control).
	put(t, path, []byte(installedStates["marked by hats"]))
	out.Reset()
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "policy difference") {
		t.Errorf("a different file printed no difference: %q", out.String())
	}
}

// No installed file: nothing to compare, the writer says so and writes.
func TestReplaceOwned_AbsentFile(t *testing.T) {
	path, _ := policySeams(t, 0)
	var out bytes.Buffer
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "installed policy: none") {
		t.Errorf("output = %q", out.String())
	}
	if _, ok, _ := PolicyOwner(read(t, path)); !ok {
		t.Error("no marker written")
	}
}

// A nil writer prints nothing and still writes.
func TestReplaceOwned_NilWriter(t *testing.T) {
	path, _ := policySeams(t, 0)
	put(t, path, []byte("legacy"))
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, nil); err != nil {
		t.Fatal(err)
	}
	if o, _, _ := PolicyOwner(read(t, path)); o != integrationOwner {
		t.Errorf("owner = %q", o)
	}
}

// The immutable flag is cleared on the old file and set on the new one through
// descriptors, once each, and a failed install puts the old file's flag back.
func TestReplaceOwned_FlagsThroughDescriptors(t *testing.T) {
	path, ran := policySeams(t, 0)
	put(t, path, []byte(installedStates["marked by hats"]))
	policyImmutable = func(os.FileInfo) bool { return true }
	t.Cleanup(func() { policyImmutable = fileImmutable })
	old, _ := os.Lstat(path)
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, nil); err != nil {
		t.Fatal(err)
	}
	now, _ := os.Lstat(path)
	if setOn(old, false) != 1 || setOn(now, true) != 1 || len(*ran) != 0 {
		t.Errorf("flag changes = %v, by-path commands = %v", flagSets, *ran)
	}
}

// A failure after the check leaves the old file in place, with its flag back.
func TestReplaceOwned_FailureKeepsOldFile(t *testing.T) {
	path, _ := policySeams(t, 0)
	old := installedStates["marked by hats"]
	put(t, path, []byte(old))
	policyImmutable = func(os.FileInfo) bool { return true }
	t.Cleanup(func() { policyImmutable = fileImmutable })
	installChown = func(*os.File, int, int) error { return os.ErrPermission }
	fi, _ := os.Lstat(path)
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, nil); err == nil {
		t.Fatal("want the chown failure")
	}
	if string(read(t, path)) != old {
		t.Error("the old file was changed")
	}
	if setOn(fi, false) != 1 || setOn(fi, true) != 1 {
		t.Errorf("want one clear and one restore on the old file, got %v", flagSets)
	}
}

// Root requirement, with the refusal naming the command the caller configured.
func TestReplaceOwned_NonRootRefused(t *testing.T) {
	path, _ := policySeams(t, 501)
	cfg := Config{Names: Names{InstallCommand: "sudo example install"}}
	_, err := ReplaceOwned(cfg, []byte(bodyPlist), integrationOwner, nil)
	if err == nil || err.Error() != "--install requires root: run `sudo example install`" {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Error("a refused install left a file")
	}
	if _, err := RemoveInstalled(Config{Names: Names{RemoveCommand: "sudo example remove"}}); err == nil || err.Error() != "--remove requires root: run `sudo example remove`" {
		t.Errorf("remove err = %v", err)
	}
}

// The remover removes the file in every state the writer replaces, and an absent file
// is not an error. Negative control: the hats remover still refuses all but its own.
func TestRemoveInstalled_RemovesEveryState(t *testing.T) {
	for name, existing := range installedStates {
		path, _ := policySeams(t, 0)
		put(t, path, []byte(existing))
		msg, err := RemoveInstalled(Config{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s: file still there", name)
		}
		if msg != "removed "+path+" (flag cleared + deleted). Fully quit + reopen Chrome to clear the policy." {
			t.Errorf("%s: message = %q", name, msg)
		}
		put(t, path, []byte(existing))
		if _, err := Remove("hats:zzz"); err == nil {
			t.Errorf("%s: the hats remover removed a file that is not its own", name)
		}
	}
	path, _ := policySeams(t, 0)
	msg, err := RemoveInstalled(Config{})
	if err != nil || msg != path+" not present — nothing to remove" {
		t.Errorf("absent: %q %v", msg, err)
	}
}

// One lock: while any writer or remover holds it, every other one is refused with the
// file unchanged.
func TestPolicyLock_OneLockForEveryWriter(t *testing.T) {
	path, _ := policySeams(t, 0)
	old := installedStates["marked by hats"]
	put(t, path, []byte(old))
	unlock, err := lockPolicyDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]func() error{
		"ReplaceOwned":    func() error { _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, nil); return err },
		"InstallOwned":    func() error { _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); return err },
		"RemoveInstalled": func() error { _, err := RemoveInstalled(Config{}); return err },
		"Remove (hats)":   func() error { _, err := Remove("hats:abc"); return err },
		"the lock itself": func() error { _, err := lockPolicyDir(filepath.Dir(path)); return err },
	}
	for name, op := range ops {
		if err := op(); err == nil || !strings.Contains(err.Error(), "another policy install or remove is running") {
			t.Errorf("%s while the lock was held: %v", name, err)
		}
	}
	if string(read(t, path)) != old {
		t.Error("the file changed while the lock was held")
	}
	unlock()
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, io.Discard); err != nil {
		t.Errorf("after the lock was released: %v", err)
	}
}

// Concurrent runs use a unique temporary name each (no shared fixed name): the old
// writers both used ".com.google.Chrome.plist.tmp", so two runs collided.
func TestPolicyWriters_NoFixedTemporaryName(t *testing.T) {
	path, _ := policySeams(t, 0)
	var temps []string
	installChown = func(tmpf *os.File, _, _ int) error {
		temps = append(temps, filepath.Base(tmpf.Name()))
		return nil
	}
	for i := 0; i < 2; i++ {
		if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(temps) != 2 || temps[0] == temps[1] || temps[0] == ".com.google.Chrome.plist.tmp" {
		t.Errorf("temporary names = %v", temps)
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Errorf("leftover files: %v", ents)
	}
}
