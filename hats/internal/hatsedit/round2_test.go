package hatsedit

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func swapSupported(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("a"), 0o600)
	os.WriteFile(b, []byte("b"), 0o600)
	if err := swapPaths(a, b); err != nil {
		t.Skipf("no atomic swap here: %v", err)
	}
}

func noTempsLeft(t *testing.T, dir string) {
	t.Helper()
	assertNoTemps(t, dir)
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".other-save-") {
			t.Fatalf("unexpected named copy %s", e.Name())
		}
	}
}

// ---- a save by another program is never lost silently

func TestF1ExternalSaveBeforeReplaceIsStale(t *testing.T) {
	for _, how := range []string{"in place", "by rename"} {
		t.Run(how, func(t *testing.T) {
			ed := newEditor(t, starter())
			dir := filepath.Dir(ed.Path)
			user := starter() + "# saved by another program\n"
			hookBeforeReplace = func() {
				if how == "in place" {
					os.WriteFile(ed.Path, []byte(user), 0o644)
					return
				}
				tmp := filepath.Join(dir, "editor-swapfile")
				os.WriteFile(tmp, []byte(user), 0o644)
				os.Rename(tmp, ed.Path)
			}
			defer func() { hookBeforeReplace = nil }()
			snap, _ := Read(ed.Path)
			_, err := ed.SetDefault(snap.Revision, "scratch")
			if !errors.Is(err, ErrStale) {
				t.Fatalf("want ErrStale, got %v", err)
			}
			if readBytes(t, ed.Path) != user {
				t.Fatal("the other program's save was not left as it was")
			}
			noTempsLeft(t, dir)
			if _, err := os.Stat(ed.Path + PreviousSuffix); err == nil {
				t.Fatal("a previous copy was written")
			}
		})
	}
}

func TestF1ExternalSaveAfterSwapIsUndone(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	user := starter() + "# written into the old file at the last instant\n"
	hookAfterSwap = func(displaced string) { os.WriteFile(displaced, []byte(user), 0o644) }
	defer func() { hookAfterSwap = nil }()
	_, err := ed.SetDefault("", "scratch")
	if !errors.Is(err, ErrStale) {
		t.Fatalf("want ErrStale, got %v", err)
	}
	if readBytes(t, ed.Path) != user {
		t.Fatalf("the other program's bytes were not restored:\n%s", readBytes(t, ed.Path))
	}
	noTempsLeft(t, dir)
}

func TestF1UndoImpossibleKeepsTheDisplacedBytesAndSaysWhere(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	user := starter() + "# the other program's version\n"
	calls := 0
	orig := swapFiles
	swapFiles = func(a, b string) error {
		calls++
		if calls == 2 {
			return errors.New("injected: cannot swap back")
		}
		return orig(a, b)
	}
	hookAfterSwap = func(displaced string) { os.WriteFile(displaced, []byte(user), 0o644) }
	defer func() { swapFiles, hookAfterSwap = orig, nil }()
	_, err := ed.SetDefault("", "scratch")
	if !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), ".other-save-") {
		t.Fatalf("want ErrStale naming the kept file, got %v", err)
	}
	var named string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".other-save-") {
			named = filepath.Join(dir, e.Name())
		}
	}
	if named == "" || readBytes(t, named) != user {
		t.Fatalf("the displaced bytes were not kept: %q", named)
	}
	if !strings.Contains(err.Error(), named) {
		t.Fatalf("the message does not say where: %v", err)
	}
	if !strings.Contains(err.Error(), "or is missing") {
		t.Fatalf("the message must not claim the live file holds the change: %v", err)
	}
	assertNoTemps(t, dir)
}

func TestF1SwapIsUsedAndPreviousIsTheOldFile(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	n := 0
	orig := swapFiles
	swapFiles = func(a, b string) error { n++; return orig(a, b) }
	defer func() { swapFiles = orig }()
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("swap used %d times", n)
	}
	fi, err := os.Stat(ed.Path + PreviousSuffix)
	if err != nil || fi.Mode().Perm() != 0o600 || readBytes(t, ed.Path+PreviousSuffix) != starter() {
		t.Fatalf("previous: %v %v", err, fi)
	}
}

// Without an atomic swap the check is made and a plain rename follows.
func TestF1PlainRenameFallbackStillChecksBeforeReplace(t *testing.T) {
	orig := swapFiles
	swapFiles = func(a, b string) error { return errSwapUnsupported }
	defer func() { swapFiles = orig }()
	ed := newEditor(t, starter())
	user := starter() + "# other\n"
	hookBeforeReplace = func() { os.WriteFile(ed.Path, []byte(user), 0o644) }
	if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrStale) {
		t.Fatalf("%v", err)
	}
	hookBeforeReplace = nil
	if readBytes(t, ed.Path) != user {
		t.Fatal("lost")
	}
	os.WriteFile(ed.Path, []byte(starter()), 0o644)
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	if readBytes(t, ed.Path+PreviousSuffix) != starter() {
		t.Fatal("previous missing in the fallback")
	}
	noTempsLeft(t, filepath.Dir(ed.Path))
}

// ---- the size limit applies to the result

func TestF2ResultOverTheLimitIsRefused(t *testing.T) {
	base := head + hatsOK
	pad := func(total int) string {
		n := total - len(base)
		return base + "#" + strings.Repeat("x", n-2) + "\n"
	}
	text := pad(hatsconfig.MaxConfigBytes)
	if len(text) != hatsconfig.MaxConfigBytes {
		t.Fatalf("setup: %d", len(text))
	}
	ed := newEditor(t, text)
	if _, err := hatsconfig.Load(ed.Path); err != nil {
		t.Fatalf("the file at the limit does not load: %v", err)
	}
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.Add("", NewHat{Name: "zz", Class: "durable"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("want ErrInvalid (size), got %v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
	// control: with room to spare the same edit succeeds and the real loader reads it
	ed2 := newEditor(t, pad(hatsconfig.MaxConfigBytes-200))
	if _, err := ed2.Add("", NewHat{Name: "zz", Class: "durable"}); err != nil {
		t.Fatal(err)
	}
	if f, err := hatsconfig.Load(ed2.Path); err != nil || len(f.Hats) != 2 {
		t.Fatalf("load: %v", err)
	}
}

func TestF2VerifyThroughTheRealLoaderRefusesADifferentReading(t *testing.T) {
	ed := newEditor(t, starter())
	before := folderState(t, filepath.Dir(ed.Path))
	data := []byte(readBytes(t, ed.Path))
	oi, _ := os.Stat(ed.Path)
	_, err := writeAtomic(ed.Path, data, []byte(strings.Replace(string(data), "default_hat: everyday", "default_hat: scratch", 1)), oi, false, func(path string) error {
		got, err := hatsconfig.Load(path)
		if err != nil {
			return err
		}
		if got.DefaultHat == "scratch" {
			return errf(ErrMismatch, "differs")
		}
		return nil
	})
	if !errors.Is(err, ErrMismatch) {
		t.Fatal(err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
}

// ---- file metadata

func TestF3GroupIsKept(t *testing.T) {
	ed := newEditor(t, starter())
	fi, _ := os.Stat(ed.Path)
	cur := int(fi.Sys().(*syscall.Stat_t).Gid)
	gs, _ := os.Getgroups()
	other := -1
	for _, g := range gs {
		if g != cur {
			other = g
			break
		}
	}
	if other < 0 {
		t.Skip("the user has no second group")
	}
	if err := os.Chown(ed.Path, -1, other); err != nil {
		t.Skip(err)
	}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	fi, _ = os.Stat(ed.Path)
	if int(fi.Sys().(*syscall.Stat_t).Gid) != other {
		t.Fatal("the group changed")
	}
}

func TestF3AccessListAndAttributesAreKept(t *testing.T) {
	ed := newEditor(t, starter())
	if out, err := exec.Command("/bin/chmod", "+a", "group:staff allow read", ed.Path).CombinedOutput(); err != nil {
		t.Skipf("no ACLs here: %v %s", err, out)
	}
	if out, err := exec.Command("/usr/bin/xattr", "-w", "com.example.tag", "kept", ed.Path).CombinedOutput(); err != nil {
		t.Skipf("no xattr: %v %s", err, out)
	}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	ls, _ := exec.Command("/bin/ls", "-le", ed.Path).CombinedOutput()
	if !strings.Contains(string(ls), "allow") {
		t.Fatalf("the ACL entry was lost:\n%s", ls)
	}
	xa, _ := exec.Command("/usr/bin/xattr", "-p", "com.example.tag", ed.Path).CombinedOutput()
	if strings.TrimSpace(string(xa)) != "kept" {
		t.Fatalf("the extended attribute was lost: %q", xa)
	}
	// the previous copy is private
	pi, _ := os.Stat(ed.Path + PreviousSuffix)
	if pi.Mode().Perm() != 0o600 {
		t.Fatalf("previous mode %v", pi.Mode().Perm())
	}
}

func TestF4HardLinkedFileIsRefused(t *testing.T) {
	ed := newEditor(t, starter())
	other := filepath.Join(filepath.Dir(ed.Path), "second-name.yaml")
	if err := os.Link(ed.Path, other); err != nil {
		t.Skip(err)
	}
	before := folderState(t, filepath.Dir(ed.Path))
	_, err := ed.SetDefault("", "scratch")
	if !errors.Is(err, ErrUnsafe) || !strings.Contains(err.Error(), "hard link") {
		t.Fatalf("%v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
	os.Remove(other)
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatalf("control: %v", err)
	}
}

// ---- comments under the last hat stay with it

func TestF5CommentsDeeperThanTheDashStayWithTheLastHat(t *testing.T) {
	text := head + "hats:\n  - name: a\n    class: durable\n    # launch_flags: [--x]\n\n    # and another\n  # at the dash\n# at the margin\nbrowser:\n  binary_path: \"\"\n"
	ed := newEditor(t, text)
	if _, err := ed.Add("", NewHat{Name: "zz", Class: "durable"}); err != nil {
		t.Fatal(err)
	}
	want := head + "hats:\n  - name: a\n    class: durable\n    # launch_flags: [--x]\n\n    # and another\n  - name: zz\n    class: durable\n  # at the dash\n# at the margin\nbrowser:\n  binary_path: \"\"\n"
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestF5MultiLineValuesInTheLastHatAreSteppedOver(t *testing.T) {
	for name, tail := range map[string]string{
		"quoted label with a hash line": "    display_name: \"first\n      # not a comment\n      second\"\n",
		"multi-line flow list":          "    launch_flags: [\n      --a,\n      --b]\n",
	} {
		t.Run(name, func(t *testing.T) {
			ed := newEditor(t, head+"hats:\n  - name: a\n    class: durable\n"+tail+"browser:\n  binary_path: \"\"\n")
			snap, err := ed.Add("", NewHat{Name: "zz", Class: "throwaway"})
			if err != nil {
				t.Fatalf("%v", err)
			}
			if len(snap.File.Hats) != 2 || snap.File.Hats[0].Name != "a" || snap.File.Hats[1].Name != "zz" {
				t.Fatalf("%+v", snap.File.Hats)
			}
			if !strings.Contains(readBytes(t, ed.Path), tail+"  - name: zz\n") {
				t.Fatalf("not inserted after the value:\n%s", readBytes(t, ed.Path))
			}
		})
	}
}

// ---- read-only files and other refusals

func TestF7ReadOnlyFileIsRefused(t *testing.T) {
	ed := newEditor(t, starter())
	os.Chmod(ed.Path, 0o444)
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrUnsafe) || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("%v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("changed")
	}
}

func TestF8FailedEditKeepsTheOlderPrevious(t *testing.T) {
	ed := newEditor(t, starter())
	os.WriteFile(ed.Path+PreviousSuffix, []byte("older"), 0o600)
	orig := swapFiles
	swapFiles = func(a, b string) error { return errors.New("injected") }
	defer func() { swapFiles = orig }()
	if _, err := ed.SetDefault("", "scratch"); err == nil {
		t.Fatal("expected failure")
	}
	if readBytes(t, ed.Path+PreviousSuffix) != "older" {
		t.Fatal("the older previous copy was replaced by a failed edit")
	}
}

// Nothing is ever deleted because of its name: files that look like temporary files stay,
// whether the edit succeeds or is refused, and the success says where they are.
func TestR3NothingIsDeletedByName(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	mine := []string{"config.yaml.tmp-my-notes", "config.yaml.tmp-backup.yaml", "config.yaml.previous.tmp-keep", "other.yaml.tmp-1"}
	for _, n := range mine {
		os.WriteFile(filepath.Join(dir, n), []byte("user data "+n), 0o600)
	}
	before := folderState(t, dir)
	if _, err := ed.SetDefault(strings.Repeat("0", 64), "scratch"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if folderState(t, dir) != before {
		t.Fatal("a refused edit changed the folder")
	}
	snap, err := ed.SetDefault("", "scratch")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range mine {
		if readBytes(t, filepath.Join(dir, n)) != "user data "+n {
			t.Fatalf("%s was touched", n)
		}
	}
	if !strings.Contains(snap.Notice, "config.yaml.tmp-my-notes") || strings.Contains(snap.Notice, "other.yaml") {
		t.Fatalf("notice: %q", snap.Notice)
	}
}

// A crash right after the swap leaves the other program's save under a temporary name;
// a later edit, refused or not, never deletes it and says where it is.
func TestR3CrashAfterSwapKeepsTheOutsideSave(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	outside := starter() + "# typed by the user just before the swap\n"
	hookAfterSwap = func(displaced string) {
		os.WriteFile(displaced, []byte(outside), 0o644) // the other program writes into the file it had open
		panic("process exit")
	}
	func() {
		defer func() { recover() }()
		ed.SetDefault("", "scratch")
	}()
	hookAfterSwap = nil
	var where string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "config.yaml.tmp-") {
			where = filepath.Join(dir, e.Name())
		}
	}
	if where == "" {
		t.Fatal("setup: no leftover")
	}
	before := folderState(t, dir)
	if _, err := ed.SetDefault(strings.Repeat("0", 64), "everyday"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if folderState(t, dir) != before {
		t.Fatal("a refused edit changed the folder")
	}
	snap, err := ed.SetDefault("", "everyday")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snap.Notice, where) {
		t.Fatalf("the notice does not say where the file is: %q", snap.Notice)
	}
	if _, err := os.Stat(where); err != nil {
		t.Fatal("the leftover was deleted")
	}
}

func TestR3PreviousCannotBeKeptSoDisplacedBytesAreKept(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	os.Mkdir(ed.Path+PreviousSuffix, 0o755) // a folder in the way
	snap, err := ed.SetDefault("", "scratch")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(snap.Notice, ".displaced-") {
		t.Fatalf("notice: %q", snap.Notice)
	}
	found := false
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".displaced-") && readBytes(t, filepath.Join(dir, e.Name())) == starter() {
			found = true
		}
	}
	if !found {
		t.Fatal("the old bytes are in no file")
	}
	assertNoTemps(t, dir)
}

func TestR3NoSwapAndPreviousBlockedRefusesBeforeReplacing(t *testing.T) {
	orig := swapFiles
	swapFiles = func(a, b string) error { return errSwapUnsupported }
	defer func() { swapFiles = orig }()
	ed := newEditor(t, starter())
	os.Mkdir(ed.Path+PreviousSuffix, 0o755)
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.SetDefault("", "scratch"); err == nil {
		t.Fatal("expected a refusal")
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
}

// A comment at the dash's depth or at the margin between two keys of the last hat belongs to that hat.
func TestR3ShallowCommentBetweenKeysOfTheLastHat(t *testing.T) {
	for _, c := range []string{"# note", "  # note", " # note", "   # note", "    # note"} {
		text := head + "hats:\n  - name: a\n" + c + "\n    class: durable\nbrowser:\n  binary_path: \"\"\n"
		ed := newEditor(t, text)
		if _, err := ed.Add("", NewHat{Name: "zz", Class: "durable"}); err != nil {
			t.Fatalf("%q: %v", c, err)
		}
		want := head + "hats:\n  - name: a\n" + c + "\n    class: durable\n  - name: zz\n    class: durable\nbrowser:\n  binary_path: \"\"\n"
		if got := readBytes(t, ed.Path); got != want {
			t.Fatalf("%q:\n%s", c, got)
		}
	}
}

func TestR3VolumeWithoutCloningKeepsModeAndGroup(t *testing.T) {
	orig, origSwap := cloneFiles, swapFiles
	cloneFiles = func(a, b string) error { return errCloneUnavailable }
	swapFiles = func(a, b string) error { return errSwapUnsupported }
	defer func() { cloneFiles, swapFiles = orig, origSwap }()
	ed := newEditor(t, starter())
	os.Chmod(ed.Path, 0o640)
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(ed.Path)
	if fi.Mode().Perm() != 0o640 || !strings.Contains(readBytes(t, ed.Path), "default_hat: scratch") {
		t.Fatalf("%v", fi.Mode())
	}
	// an access list cannot be copied without cloning: refused with a plain sentence
	ed2 := newEditor(t, starter())
	if out, err := exec.Command("/bin/chmod", "+a", "group:staff allow read", ed2.Path).CombinedOutput(); err != nil {
		t.Skipf("no ACLs here: %v %s", err, out)
	}
	before := folderState(t, filepath.Dir(ed2.Path))
	if _, err := ed2.SetDefault("", "scratch"); !errors.Is(err, ErrUnsafe) || !strings.Contains(err.Error(), "access list") {
		t.Fatalf("%v", err)
	}
	if folderState(t, filepath.Dir(ed2.Path)) != before {
		t.Fatal("the folder changed")
	}
}

func TestR3LockedAndDeleteProtectedFilesAreRefusedBeforeAnythingIsCreated(t *testing.T) {
	cases := map[string]func(p string) (func(), error){
		"uchg": func(p string) (func(), error) {
			err := exec.Command("/usr/bin/chflags", "uchg", p).Run()
			return func() { exec.Command("/usr/bin/chflags", "nouchg", p).Run() }, err
		},
		"uappnd": func(p string) (func(), error) {
			err := exec.Command("/usr/bin/chflags", "uappnd", p).Run()
			return func() { exec.Command("/usr/bin/chflags", "nouappnd", p).Run() }, err
		},
		"deny delete": func(p string) (func(), error) {
			err := exec.Command("/bin/chmod", "+a", "group:everyone deny delete", p).Run()
			return func() { exec.Command("/bin/chmod", "-N", p).Run() }, err
		},
		"deny write,delete": func(p string) (func(), error) {
			err := exec.Command("/bin/chmod", "+a", "group:everyone deny write,delete", p).Run()
			return func() { exec.Command("/bin/chmod", "-N", p).Run() }, err
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			ed := newEditor(t, starter())
			undo, err := set(ed.Path)
			if err != nil {
				t.Skipf("cannot set up: %v", err)
			}
			defer undo()
			before := folderState(t, filepath.Dir(ed.Path))
			for i := 0; i < 2; i++ {
				if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrUnsafe) {
					t.Fatalf("want ErrUnsafe, got %v", err)
				}
			}
			if folderState(t, filepath.Dir(ed.Path)) != before {
				t.Fatal("an attempt left something behind")
			}
		})
	}
}

func TestR3ForeignOwnerIsRefused(t *testing.T) {
	fi, _ := os.Stat(newEditor(t, starter()).Path)
	if foreignOwner(fi) {
		t.Fatal("own file reported foreign")
	}
	fake := fakeInfo{fi, &syscall.Stat_t{Uid: uint32(os.Geteuid()) + 1}}
	if !foreignOwner(fake) {
		t.Fatal("a file of another uid was not reported")
	}
}

type fakeInfo struct {
	os.FileInfo
	sys *syscall.Stat_t
}

func (f fakeInfo) Sys() any { return f.sys }

func TestR3LinkPutInPlaceBeforeTheReplaceIsStale(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	same := filepath.Join(dir, "elsewhere.yaml")
	os.WriteFile(same, []byte(starter()), 0o644)
	hookBeforeReplace = func() {
		os.Remove(ed.Path)
		os.Symlink(same, ed.Path)
	}
	defer func() { hookBeforeReplace = nil }()
	if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if li, err := os.Lstat(ed.Path); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	if readBytes(t, same) != starter() {
		t.Fatal("the linked file changed")
	}
	assertNoTemps(t, dir)
}

func TestR3PreviousHasNoAccessList(t *testing.T) {
	swapSupported(t)
	ed := newEditor(t, starter())
	if out, err := exec.Command("/bin/chmod", "+a", "group:staff allow read", ed.Path).CombinedOutput(); err != nil {
		t.Skipf("no ACLs here: %v %s", err, out)
	}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	ls, _ := exec.Command("/bin/ls", "-le", ed.Path+PreviousSuffix).CombinedOutput()
	if strings.Contains(string(ls), "allow") || readBytes(t, ed.Path+PreviousSuffix) != starter() {
		t.Fatalf("previous: %s", ls)
	}
}

func TestR3SetStartPageRefusesEmptyAndTheClassCheckComesFirst(t *testing.T) {
	ed := newEditor(t, starter())
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.SetStartPage("", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	// a bad class with an existing profile folder is ErrInvalid, not ErrConflict
	f := parseFile(t, starter())
	root := f.RootDir(ed.Home)
	os.MkdirAll(filepath.Dir(root), 0o700)
	if _, err := browser.EnsureManaged(root, []browser.ManagedHat{{Name: "bank", Class: "throwaway"}}, f.Owner(false)); err != nil {
		t.Fatal(err)
	}
	before = folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.Add("", NewHat{Name: "bank", Class: "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("changed")
	}
}

func TestR3NotARegularFileIsNotLoadable(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pipe.yaml")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip(err)
	}
	if _, err := Read(p); !errors.Is(err, ErrNotLoadable) {
		t.Fatalf("%v", err)
	}
}

func TestR3LabelsUseUnicodeCategories(t *testing.T) {
	bad := []string{"a\u2065b", "a\u206ab", "a\u115fb", "a\u1160b", "a\u3164b", "a\uffa0b", "a\U000e0001b", "a\U000e0041b", "a\u180bb", "   ", "\u00a0", "a\u200cb\u200c", "\u200cb", "a\u200d", "a\u200db"}
	for _, s := range bad {
		if err := CheckLabel(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+q accepted", s)
		}
	}
	good := []string{"👨\u200d👩\u200d👧", "❤\ufe0f", "❤\ufe0f\u200d🔥", "می\u200cخواهم", "\u6f22\U000e0100", "🎩 Work", "Café"}
	for _, s := range good {
		if err := CheckLabel(s); err != nil {
			t.Errorf("%+q refused: %v", s, err)
		}
	}
}
func TestF10LinkRepointedWhileWaitingForTheLock(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	os.MkdirAll(a, 0o755)
	os.MkdirAll(b, 0o755)
	os.WriteFile(filepath.Join(a, "c.yaml"), []byte(starter()), 0o644)
	os.WriteFile(filepath.Join(b, "c.yaml"), []byte(starter()), 0o644)
	link := filepath.Join(root, "link.yaml")
	os.Symlink(filepath.Join(a, "c.yaml"), link)
	done := false
	hookAfterLock = func() {
		if !done {
			done = true
			os.Remove(link)
			os.Symlink(filepath.Join(b, "c.yaml"), link)
		}
	}
	defer func() { hookAfterLock = nil }()
	ed := &Editor{Path: link, Home: t.TempDir()}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	if readBytes(t, filepath.Join(a, "c.yaml")) != starter() {
		t.Fatal("the abandoned file was edited")
	}
	if !strings.Contains(readBytes(t, filepath.Join(b, "c.yaml")), "default_hat: scratch") {
		t.Fatal("the new target was not edited")
	}
}

func TestF11GuardRefusalNamesALine(t *testing.T) {
	ed := newEditor(t, starter())
	before := folderState(t, filepath.Dir(ed.Path))
	dl := 0
	for i, l := range strings.Split(starter(), "\n") {
		if strings.HasPrefix(l, "default_hat:") {
			dl = i + 1
		}
	}
	bad := func(d *document) error {
		d.lines[0].text = []rune("schema_version: [")
		return nil
	}
	_, err := ed.run("", focusKey("default_hat"), func(f *hatsconfig.File) error { f.DefaultHat = "scratch"; return nil }, bad)
	var he *Error
	if !errors.Is(err, ErrUnsafe) || !errors.As(err, &he) || len(he.Lines) != 1 || he.Lines[0] != dl {
		t.Fatalf("want ErrUnsafe with the line of default_hat (%d), got %v", dl, err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("changed")
	}
}

func TestF12YesNoLikeWordsAreQuoted(t *testing.T) {
	for _, n := range []string{"yes", "no", "on", "off", "y", "n", "nan", "inf", "null", "true"} {
		ed := newEditor(t, head+hatsOK)
		if _, err := ed.Add("", NewHat{Name: n, Class: "durable", DisplayName: strings.ToUpper(n)}); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		got := readBytes(t, ed.Path)
		if !strings.Contains(got, "name: \""+n+"\"") || !strings.Contains(got, "display_name: \""+strings.ToUpper(n)+"\"") {
			t.Fatalf("%s not quoted:\n%s", n, got)
		}
	}
}

func TestF13InvisibleCharactersRefusedInLabels(t *testing.T) {
	for _, s := range []string{"a‮b", "a​b", "a‍b", "a‎b", "a⁦b", "a؜b", "a⁠b", "a­b", "a᠎b", "a\ufeffb"} {
		if err := CheckLabel(s); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+q accepted by CheckLabel: %v", s, err)
		}
		ed := newEditor(t, head+hatsOK)
		before := folderState(t, filepath.Dir(ed.Path))
		if _, err := ed.Edit("", "a", HatChange{DisplayName: &s}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+q: %v", s, err)
		}
		if _, err := ed.Add("", NewHat{Name: "zz", Class: "durable", DisplayName: s}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+q: %v", s, err)
		}
		if folderState(t, filepath.Dir(ed.Path)) != before {
			t.Fatal("changed")
		}
	}
	for _, s := range []string{"Café", "日本語", "🎩 Work", "a b", strings.Repeat("é", 64)} {
		if err := CheckLabel(s); err != nil {
			t.Fatalf("%q refused: %v", s, err)
		}
	}
	if err := CheckLabel(strings.Repeat("x", 65)); !errors.Is(err, ErrInvalid) {
		t.Fatal("65 characters accepted")
	}
}

func TestF14ByteOrderMarkFilesAreEditedOnTheFirstLineToo(t *testing.T) {
	text := "\ufeffdefault_hat: a\nschema_version: 2\ninstallation_id: " + testID + "\nprofiles_root: ~/Library/Application Support/blackbird/hats/profiles\nhats:\n  - name: a\n    class: durable\n  - name: b\n    class: durable\n"
	ed := newEditor(t, text)
	if _, err := ed.SetDefault("", "b"); err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(text, "default_hat: a", "default_hat: b", 1); readBytes(t, ed.Path) != want {
		t.Fatalf("got %q", readBytes(t, ed.Path))
	}
	if _, err := ed.Add("", NewHat{Name: "c", Class: "durable"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(readBytes(t, ed.Path), "\ufeff") {
		t.Fatal("the BOM was dropped")
	}
	if _, err := hatsconfig.Load(ed.Path); err != nil {
		t.Fatalf("the real loader: %v", err)
	}
}

// ---- limits and labels

func TestAddRefusesALabelOver64Characters(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.Add("", NewHat{Name: "zz", Class: "durable", DisplayName: strings.Repeat("x", 65)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("changed")
	}
}

func TestNewFileIsSyncedBeforeTheReplaceAndTheFolderAfter(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	var synced []string
	origSync, origSwap, origRename := syncFile, swapFiles, renameFile
	defer func() { syncFile, swapFiles, renameFile = origSync, origSwap, origRename }()
	syncFile = func(f *os.File) error { synced = append(synced, f.Name()); return origSync(f) }
	check := func(from string) {
		for _, s := range synced {
			if s == from {
				return
			}
		}
		t.Errorf("%s was not synced before it replaced the configuration (synced: %v)", from, synced)
	}
	swapFiles = func(a, b string) error { check(a); return origSwap(a, b) }
	renameFile = func(a, b string) error {
		if b == ed.Path {
			check(a)
		}
		return origRename(a, b)
	}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	last := synced[len(synced)-1]
	if last != dir {
		t.Fatalf("the folder was not synced last: %v", synced)
	}
}

func TestDiscardNeverRemovesAFileItDidNotCreate(t *testing.T) {
	dir := t.TempDir()
	s, err := stagePlain(dir, "x.tmp-*", []byte("mine"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(s.name)
	os.WriteFile(s.name, []byte("not mine"), 0o600)
	s.discard()
	if readBytes(t, s.name) != "not mine" {
		t.Fatal("discard removed a file it did not create")
	}
}

// valueSpan, directly, with the tree altered in each way the other checks would hide.
func TestValueSpanChecksEachConditionOnItsOwn(t *testing.T) {
	text := head + "hats:\n  - name: a\n    class: durable\n    display_name: \"Lbl\"  # c\n"
	build := func() (*document, *yaml.Node, *yaml.Node) {
		d, _, err := parseDoc([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		_, hv := mapGet(d.root, "hats")
		k, v := mapGet(hv.Content[0], "display_name")
		return d, k, v
	}
	if d, k, v := build(); true {
		if sp, err := d.valueSpan(k, v); err != nil || string(d.lines[k.Line-1].text[sp.start:sp.end]) != `"Lbl"` {
			t.Fatalf("control: %v %+v", err, sp)
		}
	}
	cases := map[string]func(d *document, k, v *yaml.Node){
		"value moved right":       func(d *document, k, v *yaml.Node) { v.Column += 2 },
		"value on another line":   func(d *document, k, v *yaml.Node) { v.Line++ },
		"key moved":               func(d *document, k, v *yaml.Node) { k.Column++ },
		"quoted key":              func(d *document, k, v *yaml.Node) { k.Style = yaml.DoubleQuotedStyle },
		"tagged":                  func(d *document, k, v *yaml.Node) { v.Style |= yaml.TaggedStyle },
		"block scalar":            func(d *document, k, v *yaml.Node) { v.Style |= yaml.LiteralStyle },
		"not a scalar":            func(d *document, k, v *yaml.Node) { v.Kind = yaml.SequenceNode },
		"text after the value":    func(d *document, k, v *yaml.Node) { d.lines[k.Line-1].text = []rune(`    display_name: "Lbl" x`) },
		"value before the colon":  func(d *document, k, v *yaml.Node) { v.Column = 1 },
		"value past the line end": func(d *document, k, v *yaml.Node) { v.Column = 500 },
		"value differs from text": func(d *document, k, v *yaml.Node) { v.Value = "Other" },
		"unterminated quote":      func(d *document, k, v *yaml.Node) { d.lines[k.Line-1].text = []rune(`    display_name: "Lbl`) },
	}
	for name, mut := range cases {
		d, k, v := build()
		mut(d, k, v)
		if _, err := d.valueSpan(k, v); !errors.Is(err, ErrUnsafe) {
			t.Errorf("%s: want ErrUnsafe, got %v", name, err)
		}
	}
	// a plain value whose text and parsed value disagree (a multi-line plain scalar looks like this)
	{
		d, _, err := parseDoc([]byte(head + "hats:\n  - name: a\n    class: durable\n    display_name: Lbl  # c\n"))
		if err != nil {
			t.Fatal(err)
		}
		_, hv := mapGet(d.root, "hats")
		k, v := mapGet(hv.Content[0], "display_name")
		v.Value = "Lbl continued"
		if _, err := d.valueSpan(k, v); !errors.Is(err, ErrUnsafe) {
			t.Errorf("plain value that differs from its text: %v", err)
		}
	}
	// plain, single-quoted and double-quoted forms each give the exact span
	for in, want := range map[string]string{"Lbl  # c": "Lbl", "'It''s'  # c": "'It''s'", "\"a\\\"b\"": "\"a\\\"b\""} {
		d, _, err := parseDoc([]byte(head + "hats:\n  - name: a\n    class: durable\n    display_name: " + in + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		_, hv := mapGet(d.root, "hats")
		k, v := mapGet(hv.Content[0], "display_name")
		sp, err := d.valueSpan(k, v)
		if err != nil || string(d.lines[k.Line-1].text[sp.start:sp.end]) != want {
			t.Fatalf("%q: %v %+v", in, err, sp)
		}
	}
}

func TestR3ForeignOwnerRefusesTheEdit(t *testing.T) {
	ed := newEditor(t, starter())
	ownerIsForeign = func(os.FileInfo) bool { return true }
	defer func() { ownerIsForeign = foreignOwner }()
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrUnsafe) || !strings.Contains(err.Error(), "another account") {
		t.Fatal(err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("changed")
	}
}

func TestR3SocketIsNotLoadable(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "h")
	if err != nil {
		t.Skip(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	if _, err := Read(filepath.Join(dir, "s")); !errors.Is(err, ErrNotLoadable) {
		t.Fatalf("%v", err)
	}
}
