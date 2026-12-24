package hatsedit

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const head = "schema_version: 2\ninstallation_id: " + testID + "\nprofiles_root: ~/Library/Application Support/blackbird/hats/profiles\ndefault_hat: a\n"

type refusal struct {
	name    string
	text    string // the file that must be refused
	control string // the same file without the one fault; the operation must succeed on it
	op      func(ed *Editor) error
	kind    error
	lines   []int  // for unsafe forms: the lines that must be reported
	msg     string // text the message must contain
}

func opEditLabel(ed *Editor) error {
	_, err := ed.Edit("", "a", HatChange{DisplayName: str("X")})
	return err
}
func opAdd(ed *Editor) error {
	_, err := ed.Add("", NewHat{Name: "zz", Class: "durable"})
	return err
}
func opDefault(ed *Editor) error { _, err := ed.SetDefault("", "a"); return err }
func opStart(ed *Editor) error   { _, err := ed.SetStartPage("", "hats"); return err }

const hatsOK = "hats:\n  - name: a\n    class: durable\n    display_name: A\n"

func refusals() []refusal {
	return []refusal{
		{name: "flow hat mapping", text: head + "hats:\n  - {name: a, class: durable, display_name: A}\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{6}, msg: "flow style"},
		{name: "flow hat mapping, add", text: head + "hats:\n  - {name: a, class: durable}\n", control: head + hatsOK, op: opAdd, kind: ErrUnsafe, lines: []int{6}, msg: "flow style"},
		{name: "flow hats list", text: head + "hats: [{name: a, class: durable}]\n", control: head + hatsOK, op: opAdd, kind: ErrUnsafe, lines: []int{5}, msg: "hats list is in flow style"},
		{name: "flow top level", text: "{schema_version: 2, installation_id: " + testID + ", profiles_root: ~/Library/Application Support/blackbird/hats/profiles, default_hat: a, hats: [{name: a, class: durable}]}\n", control: head + hatsOK, op: opDefault, kind: ErrUnsafe, lines: []int{1}, msg: "flow style"},
		{name: "anchor", text: head + "hats:\n  - &h\n    name: a\n    class: durable\n    display_name: A\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{6}},
		{name: "alias", text: head + "browser:\n  launch_flags: &f [--lang=en]\nhats:\n  - name: a\n    class: durable\n    launch_flags: *f\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe},
		{name: "tab in indentation", text: head + "hats:\n  - name: a\n\tclass: durable\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{7}},
		{name: "tab-indented comment", text: head + hatsOK + "\t# comment\n", control: head + hatsOK + "# comment\n", op: opEditLabel, kind: ErrUnsafe, lines: []int{9}},
		{name: "duplicate key at top", text: head + "default_hat: a\n" + hatsOK, control: head + hatsOK, op: opDefault, kind: ErrNotLoadable},
		{name: "duplicate key in hat", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: A\n    display_name: B\n", control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "two documents", text: head + hatsOK + "---\nschema_version: 2\n", control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "lone CR", text: head + "hats:\r  - name: a\r    class: durable\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{5}},
		{name: "NEL line break", text: head + hatsOK + "# a\u0085b\n", control: head + hatsOK + "# ab\n", op: opEditLabel, kind: ErrUnsafe, lines: []int{9}},
		{name: "multi-line plain label", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: First\n      second\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{8}},
		{name: "multi-line quoted label", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: \"First\n      second\"\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{8}},
		{name: "block scalar label", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: |\n      Text\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{8}},
		{name: "label on the next line", text: head + "hats:\n  - name: a\n    class: durable\n    display_name:\n      Label\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{8}},
		{name: "tagged label", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: !!str A\n", control: head + hatsOK, op: opEditLabel, kind: ErrUnsafe, lines: []int{8}},
		{name: "text after quoted label", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: \"A\" x\n", control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "block scalar in last hat, add", text: head + "hats:\n  - name: a\n    class: durable\n    display_name: |\n      # not a comment\n", control: head + hatsOK, op: opAdd, kind: ErrUnsafe, lines: []int{6}},
		{name: "dash on its own line, add", text: head + "hats:\n  -\n    name: a\n    class: durable\n", control: head + hatsOK, op: opAdd, kind: ErrUnsafe, lines: []int{7}},
		{name: "unknown hat", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "nobody", HatChange{DisplayName: str("X")})
			return err
		}, kind: ErrUnknownHat},
		{name: "default is an unknown hat", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error { _, err := ed.SetDefault("", "nobody"); return err }, kind: ErrUnknownHat},
		{name: "hat exists", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Add("", NewHat{Name: "a", Class: "durable"})
			return err
		}, kind: ErrExists},
		{name: "name differs only by case", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Add("", NewHat{Name: "A", Class: "durable"})
			return err
		}, kind: ErrInvalid},
		{name: "bad hat name", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Add("", NewHat{Name: "bad name", Class: "durable"})
			return err
		}, kind: ErrInvalid},
		{name: "bad class", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Add("", NewHat{Name: "zz", Class: "Durable"})
			return err
		}, kind: ErrInvalid},
		{name: "bad colour", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{ThemeColor: str("red")})
			return err
		}, kind: ErrInvalid},
		{name: "colour out of range", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{ThemeColor: str("256,0,0")})
			return err
		}, kind: ErrInvalid},
		{name: "label over 64 characters", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{DisplayName: str(strings.Repeat("x", 65))})
			return err
		}, kind: ErrInvalid},
		{name: "label with a line break", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{DisplayName: str("one\ntwo")})
			return err
		}, kind: ErrInvalid},
		{name: "label with a control character", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{DisplayName: str("one\x07two")})
			return err
		}, kind: ErrInvalid},
		{name: "label with a unicode line separator", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{DisplayName: str("one two")})
			return err
		}, kind: ErrInvalid},
		{name: "label that is not UTF-8", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error {
			_, err := ed.Edit("", "a", HatChange{DisplayName: str("one\xfftwo")})
			return err
		}, kind: ErrInvalid},
		{name: "start page unknown value", text: head + hatsOK, control: head + hatsOK, op: func(ed *Editor) error { _, err := ed.SetStartPage("", "Hats"); return err }, kind: ErrInvalid},
		{name: "file already invalid (no hats default)", text: strings.Replace(head, "default_hat: a", "default_hat: zzz", 1) + hatsOK, control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "file already invalid (bad schema)", text: strings.Replace(head, "schema_version: 2", "schema_version: 1", 1) + hatsOK, control: head + hatsOK, op: opStart, kind: ErrNotLoadable},
		{name: "unknown key", text: head + hatsOK + "surprise: 1\n", control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "empty file", text: "", control: head + hatsOK, op: opEditLabel, kind: ErrNotLoadable},
		{name: "start page: default_hat is not a single-line scalar", text: strings.Replace(head, "default_hat: a\n", "default_hat: \"a\n  \"\n", 1) + hatsOK, control: head + hatsOK, op: opStart, kind: ErrNotLoadable},
	}
}

// Every refusal leaves the file and its folder byte-identical, reports the right kind and
// (for unsafe forms) the right lines; its control, the same file without the fault, succeeds.
func TestRefusalsLeaveFolderUntouchedAndControlsSucceed(t *testing.T) {
	for _, r := range refusals() {
		t.Run(r.name, func(t *testing.T) {
			ed := newEditor(t, r.text)
			dir := dirOf(ed.Path)
			before := folderState(t, dir)
			err := r.op(ed)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if !errors.Is(err, r.kind) {
				t.Fatalf("kind: want %v, got %v", r.kind, err)
			}
			var he *Error
			if !errors.As(err, &he) {
				t.Fatalf("not an *Error: %T", err)
			}
			if r.msg != "" && !strings.Contains(err.Error(), r.msg) {
				t.Fatalf("the message should mention %q: %v", r.msg, err)
			}
			if r.lines != nil {
				if len(he.Lines) != len(r.lines) {
					t.Fatalf("lines: want %v got %v (%v)", r.lines, he.Lines, err)
				}
				for i := range r.lines {
					if he.Lines[i] != r.lines[i] {
						t.Fatalf("lines: want %v got %v (%v)", r.lines, he.Lines, err)
					}
				}
				if !strings.Contains(err.Error(), "line") {
					t.Fatalf("message does not name lines: %v", err)
				}
			}
			if after := folderState(t, dir); after != before {
				t.Fatalf("the folder changed:\nbefore %q\nafter  %q", before, after)
			}
			// control
			ed2 := newEditor(t, r.control)
			if err := r.op(ed2); err != nil {
				// "hat exists" / "unknown" style controls use identical text on purpose:
				// they are controlled by the operation, see the *Succeeds tests.
				if r.text != r.control {
					t.Fatalf("the control (same file without the fault) was refused: %v", err)
				}
			}
		})
	}
}

func dirOf(p string) string { return p[:strings.LastIndexByte(p, '/')] }

// Controls for the refusals whose text equals their control: the same operation with a
// valid argument succeeds.
func TestRefusalControlsWithValidArguments(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	if _, err := ed.Edit("", "a", HatChange{DisplayName: str("Fine"), ThemeColor: str("255,0,0")}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Add("", NewHat{Name: "b_2", Class: "throwaway", DisplayName: strings.Repeat("é", 64)}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SetDefault("", "b_2"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SetStartPage("", "hats"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SetStartPage("", "browser"); err != nil {
		t.Fatal(err)
	}
}

func TestStaleRevisionRefusedAndFreshAccepted(t *testing.T) {
	ed := newEditor(t, starter())
	snap, err := Read(ed.Path)
	if err != nil {
		t.Fatal(err)
	}
	// someone else changes the file after the read
	b := []byte(readBytes(t, ed.Path) + "\n# changed elsewhere\n")
	if err := os.WriteFile(ed.Path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	before := folderState(t, dirOf(ed.Path))
	if _, err := ed.SetDefault(snap.Revision, "scratch"); !errors.Is(err, ErrStale) {
		t.Fatalf("want ErrStale, got %v", err)
	}
	if after := folderState(t, dirOf(ed.Path)); after != before {
		t.Fatal("a stale refusal changed the folder")
	}
	fresh, err := Read(ed.Path)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ed.SetDefault(fresh.Revision, "scratch")
	if err != nil {
		t.Fatalf("fresh revision refused: %v", err)
	}
	if next.File.DefaultHat != "scratch" || next.Revision != Revision([]byte(readBytes(t, ed.Path))) {
		t.Fatalf("snapshot after the change: %+v", next.File.DefaultHat)
	}
	// and the returned revision is accepted by the next change; the old one is not
	if _, err := ed.SetDefault(next.Revision, "everyday"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SetDefault(next.Revision, "scratch"); !errors.Is(err, ErrStale) {
		t.Fatalf("a used revision should be stale: %v", err)
	}
}

func TestUnsafeErrorCarriesLinesForCaller(t *testing.T) {
	ed := newEditor(t, head+"hats:\n  - {name: a, class: durable}\n")
	_, err := ed.Add("", NewHat{Name: "b", Class: "durable"})
	var he *Error
	if !errors.As(err, &he) || !errors.Is(err, ErrUnsafe) || len(he.Lines) != 1 || he.Lines[0] != 6 {
		t.Fatalf("%v", err)
	}
	for _, other := range []error{ErrStale, ErrInvalid, ErrUnknownHat, ErrLocked, ErrExists, ErrNotLoadable} {
		if errors.Is(err, other) {
			t.Fatalf("an unsafe form also matches %v", other)
		}
	}
}
