package hats

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var importLineRe = regexp.MustCompile(`"([^"\n]+)"`)

// importsOf returns the import paths of the non-test Go files in a folder.
func importsOf(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files in %s (%v)", dir, err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		in := false
		for _, line := range strings.Split(string(b), "\n") {
			s := strings.TrimSpace(line)
			switch {
			case in && strings.HasPrefix(s, ")"):
				in = false
			case in:
				if m := importLineRe.FindStringSubmatch(s); m != nil {
					out = append(out, m[1])
				}
			case strings.HasPrefix(s, "import ("):
				in = true
			case strings.HasPrefix(s, "import "):
				if m := importLineRe.FindStringSubmatch(s); m != nil {
					out = append(out, m[1])
				}
			}
		}
	}
	return out
}

// TestProofProgramIsSeparate keeps the pages' statements about networking true: the proof program is its own
// program, it uses only the standard library, no other code imports it, and neither the installer nor the
// Homebrew recipe builds or installs it.
func TestProofProgramIsSeparate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("proof", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\npackage main\n") {
		t.Error("the proof program is not a main package of its own")
	}
	for _, p := range importsOf(t, "proof") {
		if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") {
			t.Errorf("the proof program imports %s; it may use the standard library only", p)
		}
	}
	for _, dir := range []string{".", blackbirdDir(), internalDir("browser"), internalDir("hatsconfig"), internalDir("hatsedit"), internalDir("hatshome")} {
		for _, p := range importsOf(t, dir) {
			if strings.HasSuffix(p, "/proof") || strings.Contains(p, "/proof/") {
				t.Errorf("%s imports %s; the proof program is not part of the blackbird binary", dir, p)
			}
		}
	}
	for _, f := range []string{installScript(), formulaPath()} {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(text)), "proof") {
			t.Errorf("%s names the proof program; installing it is not part of the install", filepath.Base(f))
		}
		if !strings.Contains(string(text), "./cmd/blackbird") {
			t.Errorf("%s does not build ./cmd/blackbird, the one program it installs", filepath.Base(f))
		}
	}
}
