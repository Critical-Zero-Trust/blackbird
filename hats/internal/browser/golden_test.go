package browser

// Golden tests pin the output of the browser emitters, so that a refactor can prove "no
// behaviour change". The input is testConfig; the expected output is in testdata/golden-*.
// Regenerate deliberately with BROWSER_GOLDEN_UPDATE=1 go test ./internal/browser -run Golden.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var goldenXMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
var goldenBetweenTags = regexp.MustCompile(`>\s+<`)

// goldenPlistContent reduces a plist to its parsed content: XML comments
// stripped, inter-tag whitespace removed, then split into one token per tag or
// text run (so the golden file is a readable key/value sequence).
func goldenPlistContent(b []byte) string {
	s := goldenXMLComment.ReplaceAllString(string(b), "")
	s = goldenBetweenTags.ReplaceAllString(s, "><")
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "><", ">\n<")
	return s + "\n"
}

func goldenCompare(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("BROWSER_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	if string(want) != string(got) {
		t.Errorf("golden %s mismatch\n--- want ---\n%s\n--- got ---\n%s", name, want, got)
	}
}

func TestGolden_PolicyPlist(t *testing.T) {
	out, err := ChromePlistEmitter(testConfig())
	if err != nil {
		t.Fatalf("ChromePlistEmitter: %v", err)
	}
	goldenCompare(t, "golden-policy.plist.txt", []byte(goldenPlistContent(out)))
}

func TestGolden_BuildLaunchArgs(t *testing.T) {
	cfg := testConfig()
	cfg.LaunchFlags = []string{"--no-first-run", "--disable-sync", "--lang=en-US"}
	group := Hat{
		Name:        "managed-throwaway",
		ProfileDir:  "/tmp/golden-profile",
		LaunchFlags: []string{"--lang=fr", "--proxy-server=socks5://127.0.0.1:1080"},
	}
	args := BuildLaunchArgs(cfg, group, "/tmp/golden-profile", "https://wan.example.invalid/path")
	b, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	goldenCompare(t, "golden-launch-args.json", append(b, '\n'))
}

func TestGolden_KeyDiff(t *testing.T) {
	before, err := ChromePlistEmitter(testConfig())
	if err != nil {
		t.Fatalf("before: %v", err)
	}
	// Drop one key pair from "before" and append an extra one so the diff has
	// both an added and a removed line.
	b := string(before)
	i := strings.Index(b, "<key>")
	j := strings.Index(b[i:], "</key>")
	removed := b[i : i+j+len("</key>")]
	mutated := strings.Replace(b, removed, "<key>GoldenOnlyInBefore</key>", 1)
	got := KeyDiff([]byte(mutated), before)
	goldenCompare(t, "golden-keydiff.txt", []byte(got))
}
