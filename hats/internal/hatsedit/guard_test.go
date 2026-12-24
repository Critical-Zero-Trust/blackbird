package hatsedit

import (
	"errors"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// The final guard compares the result with the intended configuration. A step that
// edits the wrong thing, or more than was asked, is refused and nothing is returned.
func TestGuardRefusesAStepThatEditsTheWrongThing(t *testing.T) {
	data := []byte(head + hatsOK)
	expect := func(f *hatsconfig.File) error { f.DefaultHat = "a"; return nil }
	wrong := []struct {
		name string
		step step
	}{
		{"changes the class", func(d *document) error {
			for i, l := range d.lines {
				if strings.Contains(string(l.text), "class: durable") {
					d.lines[i].text = []rune("    class: throwaway")
				}
			}
			return nil
		}},
		{"changes a label that was not asked for", func(d *document) error {
			for i, l := range d.lines {
				if strings.Contains(string(l.text), "display_name") {
					d.lines[i].text = []rune("    display_name: Sneaky")
				}
			}
			return nil
		}},
		{"breaks the file", func(d *document) error {
			d.lines[0].text = []rune("schema_version: [")
			return nil
		}},
		{"adds an unrequested key", func(d *document) error {
			d.insertAfter(3, []string{"start_page: hats"})
			return nil
		}},
	}
	for _, w := range wrong {
		out, _, err := transform(data, t.TempDir(), expect, w.step)
		if !errors.Is(err, ErrMismatch) || out != nil {
			t.Fatalf("%s: want ErrMismatch and no output, got %v / %q", w.name, err, out)
		}
	}
	// control: a step that does exactly what was asked passes
	out, _, err := transform(data, t.TempDir(), expect, stepSetTop("default_hat", "a", "default_hat"))
	if err != nil || string(out) != string(data) {
		t.Fatalf("control: %v", err)
	}
}
