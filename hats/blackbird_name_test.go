package hats

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The program is `blackbird`, and hats is its first word. No message, usage line or example that
// a user can read may tell them to run bare `hats <command>`.
var hatsCommandRe = regexp.MustCompile(`(^|[^\w.\-/])hats (init|plan|status|launch|apply|uninstall|remove|prove|doctor|policy|version)\b`)

// bareHatsIn returns the first `hats <command>` in s that is not preceded by "blackbird ", or "".
func bareHatsIn(s string) string {
	for _, m := range hatsCommandRe.FindAllStringSubmatchIndex(s, -1) {
		start := m[0] + len(s[m[0]:m[3]]) // the start of the word hats
		if strings.HasSuffix(s[:start], "blackbird ") {
			continue
		}
		return strings.TrimSpace(s[start:m[1]])
	}
	return ""
}

// bareHatsCommands returns, for every string literal in the non-test Go files of the folders, the
// literals that name a hats command without the word blackbird before it.
func bareHatsCommands(t *testing.T, dirs []string, skip map[string]bool) []string {
	t.Helper()
	var out []string
	fset := token.NewFileSet()
	for _, d := range dirs {
		files, err := filepath.Glob(filepath.Join(d, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no Go files in %s: %v", d, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") || skip[filepath.Base(f)] {
				continue
			}
			af, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(af, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				if m := bareHatsIn(s); m != "" {
					out = append(out, filepath.Base(f)+": "+strconv.Quote(m))
				}
				return true
			})
		}
	}
	return out
}

func TestNoMessageTellsTheUserToRunBareHats(t *testing.T) {
	got := bareHatsCommands(t, []string{".", internalDir("browser"), internalDir("hatsconfig")}, nil)
	if len(got) > 0 {
		t.Fatalf("a string tells the user to run bare `hats <command>`; it must say `blackbird hats <command>`:\n%s", strings.Join(got, "\n"))
	}
}

// The control: the same scan finds a bare command and finds none in the same text with the program name.
func TestBareHatsScanControl(t *testing.T) {
	for _, bad := range []string{"run: hats init", "`hats policy install` needs root", "hats launch: unknown hat", "hats version"} {
		if bareHatsIn(bad) == "" {
			t.Errorf("the scan missed %q", bad)
		}
	}
	for _, ok := range []string{"run: blackbird hats init", "`blackbird hats policy install`", "blackbird hats launch: x", "~/Library/Application Support/blackbird/hats/config.yaml", "the hats of this tool", "hats.agent.", "configured hats: a, b"} {
		if bareHatsIn(ok) != "" {
			t.Errorf("the scan flagged %q", ok)
		}
	}
}

func TestUsageAndVersionNameTheProgram(t *testing.T) {
	if !strings.HasPrefix(usageText, "usage: blackbird hats <command> [options]\n") {
		t.Errorf("usage text begins %q", usageText[:40])
	}
	e := newEnv(t)
	rc, out, _ := e.run("version")
	if rc != 0 || out != "blackbird hats "+version+"\n" {
		t.Errorf("version: rc=%d %q", rc, out)
	}
	rc, _, er := e.run("frobnicate")
	if rc != 2 || !strings.HasPrefix(er, "blackbird hats: unknown command \"frobnicate\"") {
		t.Errorf("unknown command: rc=%d %q", rc, er)
	}
}
