package hatsedit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// Each kind of refusal is driven through the real editor and the sentence the user
// reads is checked, not only the kind that errors.Is reports.

func TestRefusalSentencesUnsafeInvalidNotLoadable(t *testing.T) {
	// unsafe form: the sentence, the line number and the way out
	ed := newEditor(t, head+"hats:\n  - {name: a, class: durable}\n")
	_, err := ed.Add("", NewHat{Name: "b", Class: "durable"})
	if err == nil || !strings.HasPrefix(err.Error(), "the configuration is in a form that cannot be edited safely: ") ||
		!strings.HasSuffix(err.Error(), "(line 6); edit the file by hand") {
		t.Fatalf("unsafe sentence: %v", err)
	}
	// invalid value
	ed = newEditor(t, starter())
	_, err = ed.Add("", NewHat{Name: "bad name", Class: "durable"})
	if err == nil || !strings.HasPrefix(err.Error(), "invalid value: ") {
		t.Fatalf("invalid sentence: %v", err)
	}
	// a file that does not load
	ed = newEditor(t, "")
	_, err = ed.SetDefault("", "a")
	if err == nil || !strings.HasPrefix(err.Error(), "the configuration does not load: ") {
		t.Fatalf("not-loadable sentence: %v", err)
	}
	// control: the intact file is edited without any of these sentences
	ed = newEditor(t, starter())
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatalf("control: %v", err)
	}
}

func TestRefusalSentenceLocked(t *testing.T) {
	ed := newEditor(t, starter())
	unlock, err := lockDir(filepath.Dir(ed.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	old := lockWait
	lockWait = 50 * time.Millisecond
	defer func() { lockWait = old }()
	_, err = ed.SetDefault("", "scratch")
	if err == nil || !strings.Contains(err.Error(), "the configuration is being edited by another process") {
		t.Fatalf("locked sentence: %v", err)
	}
}

func TestRefusalSentenceConflict(t *testing.T) {
	ed := newEditor(t, starter())
	f := parseFile(t, starter())
	root := f.RootDir(ed.Home)
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := browser.EnsureManaged(root, []browser.ManagedHat{{Name: "bank", Class: "throwaway"}}, f.Owner(false)); err != nil {
		t.Fatal(err)
	}
	_, err := ed.Add("", NewHat{Name: "bank", Class: "durable"})
	if err == nil || !strings.HasPrefix(err.Error(), "a profile folder of that name conflicts: ") {
		t.Fatalf("conflict sentence: %v", err)
	}
}

func TestRefusalSentenceMismatch(t *testing.T) {
	data := []byte(head + hatsOK)
	expect := func(f *hatsconfig.File) error { f.DefaultHat = "a"; return nil }
	_, _, err := transform(data, t.TempDir(), expect, func(d *document) error {
		d.lines[0].text = []rune("schema_version: [")
		return nil
	})
	if !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "the edit would not produce the intended configuration") {
		t.Fatalf("mismatch sentence: %v", err)
	}
}

// The two replace faults and the previous-copy fault name what failed.
func TestReplaceFaultSentences(t *testing.T) {
	ed := newEditor(t, starter())
	origSwap, origRename := swapFiles, renameFile
	defer func() { swapFiles, renameFile = origSwap, origRename }()
	swapFiles = func(a, b string) error { return errors.New("injected: swap failed") }
	if _, err := ed.SetDefault("", "scratch"); err == nil || !strings.Contains(err.Error(), "replace the configuration: injected: swap failed") {
		t.Fatalf("swap fault sentence: %v", err)
	}
	swapFiles = func(a, b string) error { return errSwapUnsupported }
	renameFile = func(from, to string) error {
		if strings.HasSuffix(to, PreviousSuffix) {
			return errors.New("injected: previous failed")
		}
		return origRename(from, to)
	}
	if _, err := ed.SetDefault("", "scratch"); err == nil || !strings.Contains(err.Error(), "keep the previous version: injected: previous failed") {
		t.Fatalf("previous-copy sentence: %v", err)
	}
	renameFile = func(from, to string) error {
		if to == ed.Path {
			return errors.New("injected: rename failed")
		}
		return origRename(from, to)
	}
	if _, err := ed.SetDefault("", "scratch"); err == nil || !strings.Contains(err.Error(), "replace the configuration: injected: rename failed") {
		t.Fatalf("plain replace sentence: %v", err)
	}
}

// When the system has no atomic exchange of two files, the editor replaces the file by a
// plain rename and the change is made. The internal marker value (errSwapUnsupported,
// text "atomic swap not supported") only chooses that path: errors.Is catches it, and it is
// never part of what the user reads, on success or when the plain replace then fails.
func TestSwapUnsupportedMarkerChoosesThePlainReplaceAndIsNeverShown(t *testing.T) {
	origSwap, origRename := swapFiles, renameFile
	t.Cleanup(func() { swapFiles, renameFile = origSwap, origRename })
	if errSwapUnsupported.Error() != "atomic swap not supported" {
		t.Fatalf("marker text changed: %q", errSwapUnsupported)
	}
	swapFiles = func(a, b string) error { return errSwapUnsupported }
	ed := newEditor(t, starter())
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatalf("the plain replace after an unsupported swap: %v", err)
	}
	if b, _ := os.ReadFile(ed.Path); !strings.Contains(string(b), "default_hat: scratch") {
		t.Errorf("the change was not made:\n%s", b)
	}
	// the plain replace fails: the sentence names that failure, not the marker
	renameFile = func(from, to string) error {
		if to == ed.Path {
			return errors.New("injected: rename failed")
		}
		return origRename(from, to)
	}
	_, err := ed.SetDefault("", "everyday")
	if err == nil || strings.Contains(err.Error(), "atomic swap not supported") ||
		!strings.Contains(err.Error(), "replace the configuration: injected: rename failed") {
		t.Errorf("sentence: %v", err)
	}
	// control: any other swap error is not taken for the marker and is shown
	renameFile = origRename
	swapFiles = func(a, b string) error { return errors.New("injected: swap failed") }
	if _, err := ed.SetDefault("", "everyday"); err == nil || !strings.Contains(err.Error(), "replace the configuration: injected: swap failed") {
		t.Errorf("control: %v", err)
	}
}
