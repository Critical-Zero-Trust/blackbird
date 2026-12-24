package hatsedit

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

const testID = "0123456789abcdef0123456789abcdef"

// newEditor writes content as config.yaml (mode 0644) in a fresh folder and returns an
// editor for it, with a fresh home.
func newEditor(t *testing.T, content string) *Editor {
	t.Helper()
	// The editor resolves links in the path before it writes, and on macOS the usual temporary folder is
	// reached through one (/var is a link to /private/var). Tests compare paths, so they start from the real one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Editor{Path: p, Home: home}
}

func readBytes(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// folderState captures names, modes and contents of every entry in dir.
func folderState(t *testing.T, dir string) string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		fi, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out = append(out, e.Name()+"|"+fi.Mode().String()+"|"+string(b))
	}
	sort.Strings(out)
	return strings.Join(out, "\n--\n")
}

func starter() string { return hatsconfig.Starter(testID) }

func exampleFiles(t *testing.T) map[string]string {
	t.Helper()
	m := map[string]string{}
	paths, _ := filepath.Glob("../../docs/examples/*.yaml")
	if len(paths) < 4 {
		t.Fatalf("example files not found: %v", paths)
	}
	for _, p := range paths {
		m["example/"+filepath.Base(p)] = readBytes(t, p)
	}
	return m
}

func stripEOL(s string) string { return strings.TrimRight(s, "\r\n") }

func splitStripped(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for i := range parts {
		parts[i] = stripEOL(parts[i])
	}
	return parts
}

// lineDiff returns the lines only in a and only in b (line endings ignored), by a
// longest-common-subsequence over lines.
func lineDiff(a, b string) (removed, added []string) {
	x, y := splitStripped(a), splitStripped(b)
	n, m := len(x), len(y)
	l := make([][]int, n+1)
	for i := range l {
		l[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				l[i][j] = l[i+1][j+1] + 1
			} else if l[i+1][j] >= l[i][j+1] {
				l[i][j] = l[i+1][j]
			} else {
				l[i][j] = l[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case x[i] == y[j]:
			i++
			j++
		case l[i+1][j] >= l[i][j+1]:
			removed = append(removed, x[i])
			i++
		default:
			added = append(added, y[j])
			j++
		}
	}
	removed = append(removed, x[i:]...)
	added = append(added, y[j:]...)
	return
}

// eolStyleOK checks that line endings are consistent with the old file: a CRLF file
// stays CRLF throughout, an LF file has no CR, and the final-newline state is kept.
func eolStyleOK(old, new string) (ok bool, why string) {
	oldCRLF := strings.Contains(old, "\r\n")
	if oldCRLF {
		if strings.Count(new, "\n") != strings.Count(new, "\r\n") {
			return false, "a bare LF in a CRLF file"
		}
	} else if strings.Contains(new, "\r") {
		return false, "a CR in an LF file"
	}
	if strings.HasSuffix(old, "\n") != strings.HasSuffix(new, "\n") {
		return false, "the final newline changed"
	}
	return true, ""
}

func variants(name, text string) map[string]string {
	out := map[string]string{name: text}
	out[name+"+crlf"] = strings.ReplaceAll(text, "\n", "\r\n")
	out[name+"+nofinalnewline"] = strings.TrimRight(text, "\n")
	out[name+"+crlf+nofinalnewline"] = strings.TrimRight(strings.ReplaceAll(text, "\n", "\r\n"), "\r\n")
	return out
}

func str(s string) *string { return &s }

func parseFile(t *testing.T, text string) *hatsconfig.File {
	t.Helper()
	f, err := hatsconfig.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func sameFile(a, b *hatsconfig.File) bool { return reflect.DeepEqual(a, b) }
