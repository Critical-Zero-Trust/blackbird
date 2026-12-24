package browser

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// The package's import path depends on where it sits in its module, so the path, the
// module and its folder are read from the go tool.
type seamMod struct{ importPath, modPath, modDir string }

// seamModule asks the go tool where this package and its module are.
func seamModule(t *testing.T) seamMod {
	t.Helper()
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}}|{{.Module.Path}}|{{.Module.Dir}}", ".")
	cmd.Env = append(cmd.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	parts := strings.Split(strings.TrimSpace(string(out)), "|")
	if err != nil || len(parts) != 3 {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	return seamMod{parts[0], parts[1], parts[2]}
}

// nonStdDeps lists every package that is not part of the standard library in the
// non-test dependency closure of the package in dir, the package itself included.
func nonStdDeps(t *testing.T, dir string) []string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps in %s: %v\n%s", dir, err, out)
	}
	var found []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			found = append(found, line)
		}
	}
	return found
}

// seamViolations returns what the seam forbids: anything that is neither the
// standard library nor the package itself. It also fails when the package is not
// listed, because then the output cannot be trusted.
func seamViolations(t *testing.T, dir string) []string {
	t.Helper()
	self := seamModule(t).importPath
	var bad []string
	sawSelf := false
	for _, d := range nonStdDeps(t, dir) {
		if d == self {
			sawSelf = true
			continue
		}
		bad = append(bad, d)
	}
	if !sawSelf {
		t.Fatalf("go list -deps in %s did not list %s itself; output unusable", dir, self)
	}
	return bad
}

// TestSeam_StandardLibraryOnly is the seam gate: this package depends, directly or
// transitively, on the standard library and on nothing else: no other package of the
// module and no third-party module.
func TestSeam_StandardLibraryOnly(t *testing.T) {
	for _, d := range seamViolations(t, ".") {
		t.Errorf("internal/browser depends on %s; the seam allows only the standard library and the package itself", d)
	}
}

// TestSeam_NegativeControl copies the package's non-test files to a temporary
// module, plants a third-party import (and, in a second run, a module-local one)
// and requires the check to report it.
func TestSeam_NegativeControl(t *testing.T) {
	src, err := filepath.Glob("*.go")
	if err != nil || len(src) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	m := seamModule(t)
	rel := strings.TrimPrefix(m.importPath, m.modPath+"/") // e.g. internal/browser
	if rel == m.importPath {
		t.Fatalf("package %s is not below module %s", m.importPath, m.modPath)
	}
	sibling := path.Join(path.Dir(rel), "hatsconfig")
	for _, c := range []struct{ name, imp string }{
		{"third-party", "gopkg.in/yaml.v3"},
		{"module-local", m.modPath + "/" + sibling},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"go.mod", "go.sum"} {
				b, err := os.ReadFile(filepath.Join(m.modDir, f))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, f), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			// The module-local control needs the imported package to exist.
			if c.name == "module-local" {
				other := filepath.Join(root, filepath.FromSlash(sibling))
				if err := os.MkdirAll(other, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(other, "x.go"), []byte("package hatsconfig\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range src {
				if strings.HasSuffix(f, "_test.go") {
					continue
				}
				b, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if bad := seamViolations(t, dir); len(bad) != 0 {
				t.Fatalf("the untouched copy already has violations: %v", bad)
			}
			plant := "package browser\n\nimport _ \"" + c.imp + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, "planted.go"), []byte(plant), 0o644); err != nil {
				t.Fatal(err)
			}
			bad := seamViolations(t, dir)
			found := false
			for _, b := range bad {
				if b == c.imp {
					found = true
				}
			}
			if !found {
				t.Fatalf("negative control: planted import %s was not reported (got %v)", c.imp, bad)
			}
		})
	}
}
