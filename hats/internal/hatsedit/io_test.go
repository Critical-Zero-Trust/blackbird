package hatsedit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func TestExactBytesStarterLabelAndColour(t *testing.T) {
	ed := newEditor(t, starter())
	if _, err := ed.Edit("", "everyday", HatChange{DisplayName: str("Home"), ThemeColor: str("#112233")}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(starter(), "display_name: Everyday", "display_name: Home", 1)
	want = strings.Replace(want, `theme_color: "#2850C8"`, `theme_color: "#112233"`, 1)
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestExactBytesInlineCommentKept(t *testing.T) {
	text := head + "hats:\n  - name: a\n    class: durable\n    display_name: Old   # keep me\n    theme_color: \"#000000\"  # and me\n"
	ed := newEditor(t, text)
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str("New"), ThemeColor: str("#FFFFFF")}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(text, "Old   # keep me", "New   # keep me", 1), `"#000000"  # and me`, `"#FFFFFF"  # and me`, 1)
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestExactBytesMissingFieldsInsertedInOrder(t *testing.T) {
	text := head + "hats:\n  - name: a\n    class: durable\n    launch_flags:\n      - --lang=en\n"
	ed := newEditor(t, text)
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str("L"), ThemeColor: str("1,2,3")}); err != nil {
		t.Fatal(err)
	}
	want := head + "hats:\n  - name: a\n    class: durable\n    display_name: L\n    theme_color: \"1,2,3\"\n    launch_flags:\n      - --lang=en\n"
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestExactBytesEmptyValueKeepsComment(t *testing.T) {
	text := head + "hats:\n  - name: a\n    class: durable\n    display_name:   # nothing yet\n"
	ed := newEditor(t, text)
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str("Set")}); err != nil {
		t.Fatal(err)
	}
	want := head + "hats:\n  - name: a\n    class: durable\n    display_name: Set   # nothing yet\n"
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestExactBytesAddToStarterAndCRLFAndNoFinalNewline(t *testing.T) {
	ed := newEditor(t, starter())
	if _, err := ed.Add("", NewHat{Name: "bank", Class: "durable", DisplayName: "Bank", ThemeColor: "#005500"}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(starter(), "    theme_color: \"200,40,40\"\n", "    theme_color: \"200,40,40\"\n  - name: bank\n    class: durable\n    display_name: Bank\n    theme_color: \"#005500\"\n", 1)
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s", got)
	}
	// file ends right after the last hat, with no final newline
	text := strings.TrimRight(head+hatsOK, "\n")
	ed = newEditor(t, text)
	if _, err := ed.Add("", NewHat{Name: "b", Class: "throwaway"}); err != nil {
		t.Fatal(err)
	}
	if got, want := readBytes(t, ed.Path), text+"\n  - name: b\n    class: throwaway"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	// CRLF
	crlf := strings.ReplaceAll(head+hatsOK, "\n", "\r\n")
	ed = newEditor(t, crlf)
	if _, err := ed.Add("", NewHat{Name: "b", Class: "throwaway"}); err != nil {
		t.Fatal(err)
	}
	if got, want := readBytes(t, ed.Path), crlf+"  - name: b\r\n    class: throwaway\r\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestStartPageInsertedAfterDefaultHatThenReplaced(t *testing.T) {
	ed := newEditor(t, starter())
	if _, err := ed.SetStartPage("", "hats"); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(starter(), "default_hat: everyday\n", "default_hat: everyday\nstart_page: hats\n", 1)
	if got := readBytes(t, ed.Path); got != want {
		t.Fatalf("got:\n%s", got)
	}
	snap, err := ed.SetStartPage("", "browser")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readBytes(t, ed.Path), strings.Replace(want, "start_page: hats", "start_page: browser", 1); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if snap.File.StartPage != "browser" {
		t.Fatal(snap.File.StartPage)
	}
}

// Text a user can type survives: quoting is correct and the value reads back as typed.
func TestTextValuesRoundTrip(t *testing.T) {
	values := []string{
		`He said "hi"`, `a: b`, `# not a comment`, `- leading dash`, `-`, `trailing #hash`, `x #y`,
		`true`, `null`, `~`, `123`, `1.5`, `2001-01-01`, `0x1F`, `yes`, `'quoted'`, `back\slash`, `a\"b`,
		`Café 日本語`, `🎩 Work`, ` leading space`, `trailing space `, `[flow]`, `{x: y}`,
		`*star`, `&amp`, `!tag`, `%pct`, `@at`, "`tick`", `|pipe`, `>fold`, `a,b`, `it's`, `plain words`, `u`, strings.Repeat("é", 64),
	}
	for _, style := range []string{"plain", "double", "single"} {
		for _, v := range values {
			t.Run(style+"/"+v, func(t *testing.T) {
				label := "Old"
				switch style {
				case "double":
					label = `"Old"`
				case "single":
					label = `'Old'`
				}
				text := head + "hats:\n  - name: a\n    class: durable\n    display_name: " + label + "  # c\n  - name: b\n    class: durable\n"
				ed := newEditor(t, text)
				snap, err := ed.Edit("", "a", HatChange{DisplayName: &v})
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if snap.File.Hats[0].DisplayName != v {
					t.Fatalf("read back %q", snap.File.Hats[0].DisplayName)
				}
				if rb, err := Read(ed.Path); err != nil || rb.File.Hats[0].DisplayName != v || rb.File.Hats[1].DisplayName != "" {
					t.Fatalf("Read: %v %+v", err, rb)
				}
				if !strings.Contains(readBytes(t, ed.Path), "  # c\n") {
					t.Fatal("the inline comment was lost")
				}
			})
		}
	}
	// the same values as a new hat's label
	for _, v := range values {
		ed := newEditor(t, head+hatsOK)
		snap, err := ed.Add("", NewHat{Name: "n", Class: "durable", DisplayName: v})
		if err != nil || snap.File.Hats[1].DisplayName != v {
			t.Fatalf("add %q: %v", v, err)
		}
	}
}

func TestLabelOf64CharactersAccepted65Refused(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str(strings.Repeat("😀", 64))}); err != nil {
		t.Fatalf("64 characters: %v", err)
	}
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str(strings.Repeat("😀", 65))}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("65 characters: %v", err)
	}
}

func TestNameThatReadsAsAnotherTypeIsQuoted(t *testing.T) {
	for _, n := range []string{"null", "true", "yes", "123", "1e3", "off"} {
		ed := newEditor(t, head+hatsOK)
		snap, err := ed.Add("", NewHat{Name: n, Class: "durable"})
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if snap.File.Hats[1].Name != n {
			t.Fatalf("name %q read as %q", n, snap.File.Hats[1].Name)
		}
		if _, err := ed.SetDefault("", n); err != nil {
			t.Fatalf("default %s: %v", n, err)
		}
		if got, _ := Read(ed.Path); got.File.DefaultHat != n {
			t.Fatalf("default %q read as %q", n, got.File.DefaultHat)
		}
	}
}

func TestSymlinkSurvivesAndModeKept(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.MkdirAll(real, 0o755)
	target := filepath.Join(real, "hats.yaml")
	if err := os.WriteFile(target, []byte(starter()), 0o640); err != nil {
		t.Fatal(err)
	}
	os.Chmod(target, 0o640)
	linkDir := filepath.Join(dir, "cfg")
	os.MkdirAll(linkDir, 0o755)
	link := filepath.Join(linkDir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	ed := &Editor{Path: link, Home: t.TempDir()}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", err, fi)
	}
	if dest, _ := os.Readlink(link); dest != target {
		t.Fatalf("link now points at %s", dest)
	}
	if !strings.Contains(readBytes(t, target), "default_hat: scratch") {
		t.Fatal("the target was not changed")
	}
	ti, _ := os.Stat(target)
	if ti.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", ti.Mode().Perm())
	}
	// previous sits beside the target, 0600
	pi, err := os.Stat(target + PreviousSuffix)
	if err != nil || pi.Mode().Perm() != 0o600 {
		t.Fatalf("previous: %v %v", err, pi)
	}
	if _, err := os.Lstat(link + PreviousSuffix); err == nil {
		t.Fatal("a previous copy was written beside the link")
	}
	if rb, err := Read(link); err != nil || rb.File.DefaultHat != "scratch" {
		t.Fatalf("Read through the link: %v", err)
	}
}

func TestModeNeverWiderThanBefore(t *testing.T) {
	for _, m := range []os.FileMode{0o600, 0o644, 0o640, 0o660} {
		ed := newEditor(t, starter())
		os.Chmod(ed.Path, m)
		if _, err := ed.SetDefault("", "scratch"); err != nil {
			t.Fatalf("%v: %v", m, err)
		}
		fi, _ := os.Stat(ed.Path)
		if fi.Mode().Perm() != m {
			t.Fatalf("mode %v became %v", m, fi.Mode().Perm())
		}
	}
}

func TestNotARegularFileRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(dir); err == nil {
		t.Fatal("a directory was read")
	}
	ed := &Editor{Path: filepath.Join(dir, "missing.yaml"), Home: t.TempDir()}
	if _, err := ed.SetDefault("", "x"); err == nil {
		t.Fatal("a missing file was edited")
	}
}

// ---- faults

func TestFaultReplaceOfConfigFails(t *testing.T) {
	for _, mode := range []string{"swap", "plain-rename"} {
		t.Run(mode, func(t *testing.T) {
			ed := newEditor(t, starter())
			dir := filepath.Dir(ed.Path)
			before := folderState(t, dir)
			origSwap, origRename := swapFiles, renameFile
			defer func() { swapFiles, renameFile = origSwap, origRename }()
			if mode == "swap" {
				swapFiles = func(a, b string) error { return errors.New("injected: swap failed") }
			} else {
				swapFiles = func(a, b string) error { return errSwapUnsupported }
				renameFile = func(from, to string) error {
					if to == ed.Path {
						return errors.New("injected: swap failed")
					}
					return origRename(from, to)
				}
			}
			if _, err := ed.SetDefault("", "scratch"); err == nil || !strings.Contains(err.Error(), "injected") {
				t.Fatalf("err: %v", err)
			}
			if mode == "swap" {
				if after := folderState(t, dir); after != before {
					t.Fatalf("folder changed:\n%s\n---\n%s", before, after)
				}
				return
			}
			// the plain fallback places the previous copy first: it then equals the live file
			if readBytes(t, ed.Path) != starter() {
				t.Fatal("the configuration changed")
			}
			if b, err := os.ReadFile(ed.Path + PreviousSuffix); err == nil && string(b) != starter() {
				t.Fatal("previous differs from the live file")
			}
			assertNoTemps(t, dir)
		})
	}
}

// Once the new file is in place the previous copy is best effort: if it cannot be kept
// the edit still stands, no temporary file is left, and an older .previous is not harmed.
func TestFaultKeepingPreviousFailsAfterCommit(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	os.WriteFile(ed.Path+PreviousSuffix, []byte("older"), 0o600)
	orig := renameFile
	defer func() { renameFile = orig }()
	renameFile = func(from, to string) error {
		if strings.HasSuffix(to, PreviousSuffix) {
			return errors.New("injected: previous rename failed")
		}
		return orig(from, to)
	}
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.Contains(readBytes(t, ed.Path), "default_hat: scratch") {
		t.Fatal("the edit was not applied")
	}
	if readBytes(t, ed.Path+PreviousSuffix) != "older" {
		t.Fatal("the older previous copy was damaged")
	}
	assertNoTemps(t, dir)
}

func TestFaultWriteFails(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	before := folderState(t, dir)
	orig := writeAll
	defer func() { writeAll = orig }()
	writeAll = func(f *os.File, b []byte) error {
		f.Write(b[:len(b)/2]) // a partial write
		return errors.New("injected: disk full")
	}
	if _, err := ed.SetDefault("", "scratch"); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err: %v", err)
	}
	if after := folderState(t, dir); after != before {
		t.Fatalf("folder changed:\n%s\n---\n%s", before, after)
	}
}

func TestFaultCannotCreateTemp(t *testing.T) {
	ed := newEditor(t, starter())
	dir := filepath.Dir(ed.Path)
	before := folderState(t, dir)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if _, err := ed.SetDefault("", "scratch"); err == nil {
		t.Skip("the folder is writable anyway (running as a privileged user)")
	}
	os.Chmod(dir, 0o700)
	if after := folderState(t, dir); after != before {
		t.Fatal("folder changed")
	}
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("leftover temporary file %s", e.Name())
		}
	}
}

// ---- concurrency

func TestTwoEditorsWithoutRevisionLoseNothing(t *testing.T) {
	ed := newEditor(t, starter())
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e := &Editor{Path: ed.Path, Home: ed.Home}
			_, errs[i] = e.Add("", NewHat{Name: fmt.Sprintf("h%d", i), Class: "durable", DisplayName: fmt.Sprintf("Hat %d", i)})
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("editor %d: %v", i, e)
		}
	}
	snap, err := Read(ed.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.File.Hats) != 2+n {
		t.Fatalf("lost updates: %d hats", len(snap.File.Hats))
	}
	seen := map[string]bool{}
	for _, h := range snap.File.Hats {
		seen[h.Name] = true
	}
	for i := 0; i < n; i++ {
		if !seen[fmt.Sprintf("h%d", i)] {
			t.Fatalf("hat h%d is missing", i)
		}
	}
	assertNoTemps(t, filepath.Dir(ed.Path))
}

func TestTwoEditorsSameRevisionExactlyOneWins(t *testing.T) {
	ed := newEditor(t, starter())
	snap, _ := Read(ed.Path)
	const n = 6
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e := &Editor{Path: ed.Path, Home: ed.Home}
			_, errs[i] = e.Add(snap.Revision, NewHat{Name: fmt.Sprintf("h%d", i), Class: "durable"})
		}(i)
	}
	wg.Wait()
	won := 0
	for _, e := range errs {
		switch {
		case e == nil:
			won++
		case errors.Is(e, ErrStale):
		default:
			t.Fatalf("unexpected: %v", e)
		}
	}
	if won != 1 {
		t.Fatalf("%d editors won", won)
	}
	if got, _ := Read(ed.Path); len(got.File.Hats) != 3 {
		t.Fatalf("%d hats", len(got.File.Hats))
	}
}

func TestLockedWhenAnotherHoldsTheFolder(t *testing.T) {
	ed := newEditor(t, starter())
	unlock, err := lockDir(filepath.Dir(ed.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	old := lockWait
	lockWait = 50 * time.Millisecond
	defer func() { lockWait = old }()
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.SetDefault("", "scratch"); !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked, got %v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("a locked refusal changed the folder")
	}
	unlock()
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatalf("after the lock was released: %v", err)
	}
}

func TestNoLockFileLeftBehind(t *testing.T) {
	ed := newEditor(t, starter())
	if _, err := ed.SetDefault("", "scratch"); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(filepath.Dir(ed.Path))
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "config.yaml,config.yaml.previous" {
		t.Fatalf("folder holds %v", names)
	}
}

// ---- profile folder conflict

func TestAddRefusedWhenProfileFolderHasAnotherClassMarker(t *testing.T) {
	ed := newEditor(t, starter())
	f := parseFile(t, starter())
	root := f.RootDir(ed.Home)
	own := f.Owner(false)
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := browser.EnsureManaged(root, []browser.ManagedHat{{Name: "bank", Class: "throwaway"}}, own); err != nil {
		t.Fatal(err)
	}
	before := folderState(t, filepath.Dir(ed.Path))
	if _, err := ed.Add("", NewHat{Name: "bank", Class: "durable"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if folderState(t, filepath.Dir(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
	// the same class is fine (the folder is this hat's own)
	if _, err := ed.Add("", NewHat{Name: "bank", Class: "throwaway"}); err != nil {
		t.Fatalf("same class refused: %v", err)
	}
	// an unmarked non-empty folder is refused too
	dir := filepath.Join(root, "hat-stray")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "x"), []byte("x"), 0o600)
	if _, err := ed.Add("", NewHat{Name: "stray", Class: "durable"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict for a foreign folder, got %v", err)
	}
	// a name with no folder is fine
	if _, err := ed.Add("", NewHat{Name: "fresh", Class: "durable"}); err != nil {
		t.Fatal(err)
	}
}

func TestReadReturnsRevisionOfBytes(t *testing.T) {
	ed := newEditor(t, starter())
	s, err := Read(ed.Path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Revision != Revision([]byte(starter())) || len(s.Revision) != 64 {
		t.Fatalf("revision %s", s.Revision)
	}
	var _ = hatsconfig.StartPageHats
}
