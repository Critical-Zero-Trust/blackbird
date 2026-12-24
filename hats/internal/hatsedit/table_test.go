package hatsedit

import (
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func sortedKeys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

type tableOp struct {
	name string
	// run does the operation; it returns the configuration it intends (modelled
	// independently of the editor) and the editor's answer.
	run func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error)
	// check says what the byte diff must look like.
	check func(t *testing.T, removed, added []string)
}

func copyFile(t *testing.T, text string) *hatsconfig.File { return parseFile(t, text) }

func keyOf(l string) string {
	s := strings.TrimLeft(l, " -")
	if i := strings.Index(s, ":"); i >= 0 {
		return s[:i]
	}
	return s
}

func tableOps(t *testing.T) []tableOp {
	return []tableOp{
		{
			name: "set-start-page-hats",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				_, err := ed.SetStartPage("", "hats")
				w := *old
				w.StartPage = "hats"
				return &w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) != 0 || len(added) != 1 || added[0] != "start_page: hats" {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
			},
		},
		{
			name: "set-default-last-hat",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				last := old.Hats[len(old.Hats)-1].Name
				_, err := ed.SetDefault("", last)
				w := *old
				w.DefaultHat = last
				return &w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) > 1 || len(added) > 1 || len(removed) != len(added) {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
				for _, l := range append(append([]string{}, removed...), added...) {
					if keyOf(l) != "default_hat" {
						t.Fatalf("a line other than default_hat changed: -%q +%q", removed, added)
					}
				}
			},
		},
		{
			name: "edit-label-first-hat",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				_, err := ed.Edit("", old.Hats[0].Name, HatChange{DisplayName: str("Renamed label")})
				w := copyHats(old)
				w.Hats[0].DisplayName = "Renamed label"
				return w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) > 1 || len(added) != 1 || keyOf(added[0]) != "display_name" || (len(removed) == 1 && keyOf(removed[0]) != "display_name") {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
			},
		},
		{
			name: "edit-colour-last-hat",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				n := len(old.Hats) - 1
				_, err := ed.Edit("", old.Hats[n].Name, HatChange{ThemeColor: str("#0A0B0C")})
				w := copyHats(old)
				w.Hats[n].ThemeColor = "#0A0B0C"
				return w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) > 1 || len(added) != 1 || keyOf(added[0]) != "theme_color" || (len(removed) == 1 && keyOf(removed[0]) != "theme_color") {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
			},
		},
		{
			name: "edit-both-first-hat",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				_, err := ed.Edit("", old.Hats[0].Name, HatChange{DisplayName: str("Both"), ThemeColor: str("1,2,3")})
				w := copyHats(old)
				w.Hats[0].DisplayName = "Both"
				w.Hats[0].ThemeColor = "1,2,3"
				return w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) > 2 || len(added) != 2 {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
				for _, l := range append(append([]string{}, removed...), added...) {
					if k := keyOf(l); k != "display_name" && k != "theme_color" {
						t.Fatalf("unexpected line: -%q +%q", removed, added)
					}
				}
			},
		},
		{
			name: "add-hat-all-fields",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				_, err := ed.Add("", NewHat{Name: "newhat", Class: "durable", DisplayName: "New Hat", ThemeColor: "#123456"})
				w := copyHats(old)
				w.Hats = append(w.Hats, hatsconfig.Hat{Name: "newhat", Class: "durable", DisplayName: "New Hat", ThemeColor: "#123456"})
				return w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) != 0 || len(added) != 4 {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
				if keyOf(added[0]) != "name" || !strings.Contains(added[0], "- ") || keyOf(added[1]) != "class" || keyOf(added[2]) != "display_name" || keyOf(added[3]) != "theme_color" {
					t.Fatalf("added lines: %q", added)
				}
			},
		},
		{
			name: "add-hat-name-and-class-only",
			run: func(ed *Editor, old *hatsconfig.File) (*hatsconfig.File, error) {
				_, err := ed.Add("", NewHat{Name: "bare", Class: "throwaway"})
				w := copyHats(old)
				w.Hats = append(w.Hats, hatsconfig.Hat{Name: "bare", Class: "throwaway"})
				return w, err
			},
			check: func(t *testing.T, removed, added []string) {
				if len(removed) != 0 || len(added) != 2 || keyOf(added[0]) != "name" || keyOf(added[1]) != "class" {
					t.Fatalf("diff: -%q +%q", removed, added)
				}
			},
		},
	}
}

func copyHats(f *hatsconfig.File) *hatsconfig.File {
	w := *f
	w.Hats = append([]hatsconfig.Hat(nil), f.Hats...)
	return &w
}

// Every operation over every fixture: the byte diff shows only the intended lines and the
// result is the intended configuration; line endings and the final newline are kept.
func TestTableEveryOperationEveryFixture(t *testing.T) {
	fx := fixtures(t)
	ops := tableOps(t)
	for _, fname := range sortedKeys(fx) {
		for _, op := range ops {
			t.Run(fname+"/"+op.name, func(t *testing.T) {
				text := fx[fname]
				ed := newEditor(t, text)
				old := copyFile(t, text)
				want, err := op.run(ed, old)
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				got := readBytes(t, ed.Path)
				if ok, why := eolStyleOK(text, got); !ok {
					t.Fatalf("%s\n%q", why, got)
				}
				removed, added := lineDiff(text, got)
				op.check(t, removed, added)
				if gf := parseFile(t, got); !sameFile(gf, want) {
					t.Fatalf("semantic difference:\n got %+v\nwant %+v", gf, want)
				}
				if err := parseFile(t, got).Validate(ed.Home); err != nil {
					t.Fatalf("result does not validate: %v", err)
				}
				// the old bytes were kept (a change that alters nothing writes nothing)
				if got == text {
					if _, err := os.Stat(ed.Path + PreviousSuffix); err == nil {
						t.Fatalf("a no-change edit wrote a previous copy")
					}
				} else if prev := readBytes(t, ed.Path+PreviousSuffix); prev != text {
					t.Fatalf("previous differs from the old file")
				}
			})
		}
	}
}
