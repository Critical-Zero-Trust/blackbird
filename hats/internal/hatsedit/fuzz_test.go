package hatsedit

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

var (
	fuzzOnce sync.Once
	fuzzDir  string
	fuzzHome string
)

func fuzzDirs(t testing.TB) (string, string) {
	fuzzOnce.Do(func() {
		// Durability is not what the fuzz target checks, and a full flush per write makes
		// ten workers wait on the disk instead of testing.
		syncFile = func(*os.File) error { return nil }
		var err error
		if fuzzDir, err = os.MkdirTemp("", "hatsedit-fuzz-"); err != nil {
			panic(err)
		}
		if fuzzHome, err = os.MkdirTemp("", "hatsedit-fuzzhome-"); err != nil {
			panic(err)
		}
	})
	return fuzzDir, fuzzHome
}

// FuzzEdit property: for any file and any operation, either the operation is refused and
// the folder is byte-identical, or the result parses strictly, validates, equals the
// intended configuration, and differs from the old text only in the intended lines.
func FuzzEdit(f *testing.F) {
	for _, text := range []string{starter(), head + hatsOK, head + "hats:\n- name: a\n  class: durable\n", "", "{", "a: &x 1\nb: *x\n"} {
		for op := uint8(0); op < 5; op++ {
			f.Add([]byte(text), op, "a", "Label")
		}
	}
	for _, p := range []string{"three-hats.yaml", "minimal.yaml", "proxy.yaml"} {
		if b, err := os.ReadFile(filepath.Join("../../docs/examples", p)); err == nil {
			for op := uint8(0); op < 5; op++ {
				f.Add(b, op, "work", "Work 日本")
			}
		}
	}
	f.Add([]byte(starter()[:len(starter())-1]), uint8(0), "x", "y")
	f.Add([]byte("\xef\xbb\xbf"+starter()), uint8(2), "everyday", "#x")
	f.Fuzz(func(t *testing.T, data []byte, op uint8, a, b string) {
		// the line diff below is quadratic; keep inputs to a size where it is cheap
		if len(data) > 3000 || bytes.Count(data, []byte("\n")) > 150 {
			return
		}
		dir, home := fuzzDirs(t)
		// A mutated profiles_root would make the validation look at real folders of the
		// machine (slow, and not what is being tested): keep it under the fake home.
		if pre, e := hatsconfig.Parse(data); e == nil && !strings.HasPrefix(pre.ProfilesRoot, "~/Library/Application Support/blackbird/hats") {
			return
		}
		path := filepath.Join(dir, "config.yaml")
		os.Remove(path + PreviousSuffix)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		ed := &Editor{Path: path, Home: home}
		var err error
		var want *hatsconfig.File
		old, perr := hatsconfig.Parse(data)
		model := func(m func(w *hatsconfig.File)) {
			if perr == nil {
				w := *old
				w.Hats = append([]hatsconfig.Hat(nil), old.Hats...)
				m(&w)
				want = &w
			}
		}
		maxRemoved, minAdded, maxAdded := 1, 1, 1
		switch op % 5 {
		case 0:
			model(func(w *hatsconfig.File) { w.DefaultHat = a })
			_, err = ed.SetDefault("", a)
		case 1:
			model(func(w *hatsconfig.File) { w.StartPage = a })
			_, err = ed.SetStartPage("", a)
		case 2:
			model(func(w *hatsconfig.File) {
				if i := findHat(w, a); i >= 0 {
					w.Hats[i].DisplayName = b
				}
			})
			_, err = ed.Edit("", a, HatChange{DisplayName: &b})
		case 3:
			model(func(w *hatsconfig.File) {
				if i := findHat(w, a); i >= 0 {
					w.Hats[i].ThemeColor = b
				}
			})
			_, err = ed.Edit("", a, HatChange{ThemeColor: &b})
		default:
			model(func(w *hatsconfig.File) {
				w.Hats = append(w.Hats, hatsconfig.Hat{Name: a, Class: "durable", DisplayName: b})
			})
			_, err = ed.Add("", NewHat{Name: a, Class: "durable", DisplayName: b})
			maxRemoved, minAdded, maxAdded = 0, 2, 3
		}
		after, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if err != nil {
			if string(after) != string(data) {
				t.Fatalf("a refused operation changed the file (%v)", err)
			}
			if _, e := os.Stat(path + PreviousSuffix); e == nil {
				t.Fatalf("a refused operation wrote a previous copy (%v)", err)
			}
			return
		}
		got, perr2 := hatsconfig.Parse(after)
		if perr2 != nil {
			t.Fatalf("the result does not parse: %v\n%q", perr2, after)
		}
		if verr := got.Validate(home); verr != nil {
			t.Fatalf("the result does not validate: %v", verr)
		}
		if want != nil && !sameFile(got, want) {
			t.Fatalf("the result is not the intended configuration:\n got %+v\nwant %+v", got, want)
		}
		if string(after) == string(data) {
			return
		}
		removed, added := lineDiff(string(data), string(after))
		if len(removed) > maxRemoved || len(added) < minAdded || len(added) > maxAdded {
			t.Fatalf("the diff is wider than intended: -%q +%q", removed, added)
		}
	})
}
