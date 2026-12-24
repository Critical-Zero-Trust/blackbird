package browser

// One writer, structurally. A syntactic scan of the module's non-test
// sources: nothing outside policy.go may mention the machine-wide policy path or the
// temporary name except the files listed below, which only read it, and no file may
// pass the path (or a variable assigned from it) to a call that writes, renames,
// removes, links, copies or changes it, or to a command. It reads source only.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// policyReaders are the files that name the policy path to read, print or stat it.
// Each is also scanned for writing calls.
var policyReaders = map[string]bool{
	"main.go":                    true, // prints the path in the effect line
	"doctor.go":                  true, // read-only: the default path handed to the shared reader
	"internal/browser/plan.go":   true, // os.Stat
	"internal/browser/launch.go": true, // reads the path for the launch gate
}

// extraPolicyReaders are further files, for when the package sits in a larger module,
// that read the path.
var extraPolicyReaders = map[string]bool{}

var writeishCall = regexp.MustCompile(`(?i)write|rename|remove|unlink|create|link|copy|install|chmod|chown|chflags|move|truncate|save|put|open|mkdir|command|exec|run|start|output|touch|set`)

func isPolicyRef(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.Ident:
		return x.Name == "ManagedPolicyPath" || x.Name == "installedPolicyPath"
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return false
		}
		v, err := strconv.Unquote(x.Value)
		if err != nil {
			v = x.Value
		}
		return strings.Contains(v, "Managed Preferences/") || strings.Contains(v, "com.google.Chrome.plist") ||
			v == "Managed Preferences" || v == "/Library/Managed Preferences"
	}
	return false
}

func containsRef(n ast.Node, tainted map[string]bool) bool {
	found := false
	ast.Inspect(n, func(m ast.Node) bool {
		if isPolicyRef(m) {
			found = true
		}
		if id, ok := m.(*ast.Ident); ok && tainted[id.Name] {
			found = true
		}
		return !found
	})
	return found
}

func callName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

// readOnlyCommand: `defaults read ...` only reads.
func readOnlyCommand(c *ast.CallExpr) bool {
	if n := callName(c); n != "Command" && n != "CommandContext" {
		return false
	}
	var lits []string
	for _, a := range c.Args {
		if bl, ok := a.(*ast.BasicLit); ok && bl.Kind == token.STRING {
			v, _ := strconv.Unquote(bl.Value)
			lits = append(lits, v)
		}
	}
	return len(lits) >= 2 && lits[0] == "defaults" && lits[1] == "read"
}

// taintOf returns the names assigned, inside root, from the policy path or from a name
// already tainted; seed is the tainted set it starts from.
func taintOf(root ast.Node, seed map[string]bool) map[string]bool {
	tainted := map[string]bool{}
	for k := range seed {
		tainted[k] = true
	}
	for changed := true; changed; {
		changed = false
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for _, r := range x.Rhs {
					if containsRef(r, tainted) {
						for _, l := range x.Lhs {
							if id, ok := l.(*ast.Ident); ok && !tainted[id.Name] {
								tainted[id.Name] = true
								changed = true
							}
						}
					}
				}
			case *ast.ValueSpec:
				for _, v := range x.Values {
					if containsRef(v, tainted) {
						for _, id := range x.Names {
							if !tainted[id.Name] {
								tainted[id.Name] = true
								changed = true
							}
						}
					}
				}
			}
			return true
		})
	}
	return tainted
}

// policyWriterFindings returns what in one source file references the policy path.
// refs: it mentions the path or the temporary name at all; writes: a call whose name
// says it changes something, or runs a command other than `defaults read`, is given
// the path or a variable assigned from it (taint is followed inside one top-level
// declaration, starting from the package-level variables assigned from the path).
func policyWriterFindings(src string) (refs bool, writes []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0) // comments are not parsed into the tree
	if err != nil {
		return true, []string{"unparsable: " + err.Error()}
	}
	global := map[string]bool{}
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok {
			for k := range taintOf(g, nil) {
				global[k] = true
			}
		}
	}
	for _, d := range f.Decls {
		tainted := taintOf(d, global)
		ast.Inspect(d, func(n ast.Node) bool {
			if isPolicyRef(n) {
				refs = true
			}
			if c, ok := n.(*ast.CallExpr); ok && writeishCall.MatchString(callName(c)) && !readOnlyCommand(c) {
				for _, a := range c.Args {
					if containsRef(a, tainted) {
						writes = append(writes, callName(c)+" at "+fset.Position(c.Pos()).String())
						break
					}
				}
			}
			return true
		})
	}
	return refs, writes
}

func policyWritersIn(root string) (writers, unlisted []string) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == "internal/browser/policy.go" {
			return nil
		}
		b, _ := os.ReadFile(p)
		refs, writes := policyWriterFindings(string(b))
		if len(writes) > 0 {
			writers = append(writers, rel+": "+strings.Join(writes, "; "))
		}
		if refs && !policyReaders[rel] && !extraPolicyReaders[rel] {
			unlisted = append(unlisted, rel)
		}
		return nil
	})
	sort.Strings(writers)
	sort.Strings(unlisted)
	return
}

func TestPolicyWriter_OnlyPolicyGoWrites(t *testing.T) {
	writers, unlisted := policyWritersIn(filepath.Join("..", ".."))
	if len(writers) != 0 {
		t.Errorf("sources that pass the machine-wide policy path to a writing call: %v", writers)
	}
	if len(unlisted) != 0 {
		t.Errorf("sources outside policy.go that name the policy path and are not on the reader list: %v", unlisted)
	}
}

// Negative control: every spelling of a second writer that is known, and the
// obvious ones, is found; a plain read is not.
func TestPolicyWriter_ScanFindsEverySpelling(t *testing.T) {
	cases := map[string]string{
		"rename":              `func f() { _ = os.Rename(tmp, ManagedPolicyPath) }`,
		"nested remove":       `func f() { _ = os.Remove(filepath.Clean(browser.ManagedPolicyPath)) }`,
		"atomicWrite helper":  `func f() { _ = atomicWrite(other.ManagedPolicyPath, b, 0o644) }`,
		"variable":            `func f() { p := browser.ManagedPolicyPath; _ = os.WriteFile(p, b, 0o644) }`,
		"path from parts":     `func f() { p := "/Library/" + "Managed Preferences"; _ = os.WriteFile(p, b, 0o644) }`,
		"literal path":        `func f() { _ = os.WriteFile("/Library/Managed Preferences/com.google.Chrome.plist", b, 0o644) }`,
		"cp command":          `func f() { _ = exec.Command("cp", "x", ManagedPolicyPath).Run() }`,
		"chflags command":     `func f() { _ = exec.Command("chflags", "nouchg", ManagedPolicyPath).Run() }`,
		"os.Create":           `func f() { _, _ = os.Create(ManagedPolicyPath) }`,
		"os.OpenFile":         `func f() { _, _ = os.OpenFile(ManagedPolicyPath, os.O_WRONLY, 0) }`,
		"temporary literal":   `func f() { _ = os.WriteFile(dir + "/.com.google.Chrome.plist.tmp", b, 0o644) }`,
		"seam variable":       `func f() { _ = os.Remove(installedPolicyPath) }`,
		"assigned then moved": `func f() { var q string; q = ManagedPolicyPath; _ = os.Rename(a, q) }`,
	}
	for name, src := range cases {
		refs, writes := policyWriterFindings("package x\n" + src + "\n")
		if !refs || len(writes) == 0 {
			t.Errorf("%s: not found (refs=%v writes=%v)", name, refs, writes)
		}
	}
	for name, src := range map[string]string{
		"stat":           `func f() { _, _ = os.Stat(ManagedPolicyPath) }`,
		"print":          `func f() { fmt.Fprintf(w, "%s", browser.ManagedPolicyPath) }`,
		"unrelated file": `func f() { _ = os.Remove(other) }`,
	} {
		if _, writes := policyWriterFindings("package x\n" + src + "\n"); len(writes) != 0 {
			t.Errorf("%s: read reported as a write: %v", name, writes)
		}
	}
}
