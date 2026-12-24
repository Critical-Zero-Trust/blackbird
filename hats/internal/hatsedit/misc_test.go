package hatsedit

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func TestErrorMessageNamesLines(t *testing.T) {
	one := unsafeAt("x", 4).Error()
	many := unsafeAt("x", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10).Error()
	if !strings.Contains(one, "line 4)") || !strings.Contains(many, "lines 1, 2") || !strings.Contains(many, "...") {
		t.Fatalf("%q / %q", one, many)
	}
	if strings.Contains(errf(ErrStale, "").Error(), ": ") {
		t.Fatal("an empty message should not add a separator")
	}
}

func TestReadRefusesBadFiles(t *testing.T) {
	ed := newEditor(t, "not: [valid")
	if _, err := Read(ed.Path); !errors.Is(err, ErrNotLoadable) {
		t.Fatalf("%v", err)
	}
	big := newEditor(t, head+hatsOK+"# "+strings.Repeat("x", hatsconfig.MaxConfigBytes)+"\n")
	if _, err := Read(big.Path); !errors.Is(err, ErrNotLoadable) {
		t.Fatalf("an oversize file: %v", err)
	}
	if _, err := big.SetDefault("", "a"); !errors.Is(err, ErrNotLoadable) {
		t.Fatalf("an oversize file: %v", err)
	}
}

func TestOtherRefusalsOnText(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	before := folderState(t, dirOf(ed.Path))
	for _, f := range []func() error{
		func() error { _, err := ed.SetDefault("", "a\nb"); return err },
		func() error { _, err := ed.Add("", NewHat{Name: "n\x00", Class: "durable"}); return err },
		func() error {
			_, err := ed.Add("", NewHat{Name: "n", Class: "durable", ThemeColor: strings.Repeat("1", 40)})
			return err
		},
		func() error {
			_, err := ed.Edit("", "a", HatChange{ThemeColor: str("12\n3")})
			return err
		},
	} {
		if err := f(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("want ErrInvalid, got %v", err)
		}
	}
	if folderState(t, dirOf(ed.Path)) != before {
		t.Fatal("the folder changed")
	}
}

func TestNothingToChangeWritesNothing(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	before := folderState(t, dirOf(ed.Path))
	if _, err := ed.Edit("", "a", HatChange{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SetDefault("", "a"); err != nil {
		t.Fatal(err)
	}
	if folderState(t, dirOf(ed.Path)) != before {
		t.Fatal("a change that changes nothing wrote files")
	}
}

func TestNoFileLeftBehindOnRefusalAtStaleRevision(t *testing.T) {
	ed := newEditor(t, head+hatsOK)
	if _, err := ed.SetDefault(strings.Repeat("0", 64), "a"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if _, err := os.Stat(ed.Path + PreviousSuffix); err == nil {
		t.Fatal("a previous copy was written")
	}
}

func TestStartPageNeedsDefaultHatLine(t *testing.T) {
	// default_hat is a required key, so a file without it does not load at all
	ed := newEditor(t, strings.Replace(head, "default_hat: a\n", "", 1)+hatsOK)
	if _, err := ed.SetStartPage("", "hats"); !errors.Is(err, ErrNotLoadable) {
		t.Fatal(err)
	}
}
