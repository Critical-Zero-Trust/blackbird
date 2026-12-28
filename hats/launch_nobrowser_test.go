package hats

// launch looks for the browser before it empties a throwaway hat: with no browser the
// hat's folder is left exactly as it was. Stand-in browser only.

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// hashList lists every entry under dir with its type, mode and, for a file, the
// SHA-256 of its bytes, sorted by path.
func hashList(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		line := rel + " " + fi.Mode().String()
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			line += " " + hex.EncodeToString(sum[:])
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestLaunchWithoutBrowserLeavesThrowawayHatUnchanged(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	if rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("first launch: rc=%d %s", rc, er)
	}
	hat := filepath.Join(e.root, "hat-tmp")
	planted := plant(t, hat)
	if err := os.MkdirAll(filepath.Join(hat, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hat, "Default", "Cookies"), []byte("session data"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := hashList(t, hat)

	// No browser: binary_path names a file that is not there. hats never falls back to
	// another browser for a configured path, so nothing else is started either.
	missing := e.fake + "-not-installed"
	e.rewrite(e.cfgPath, func(s string) string { return strings.Replace(s, "binary_path: "+e.fake, "binary_path: "+missing, 1) })
	rc, out, errs := e.run("launch", "tmp", "--config", e.cfgPath)
	if rc != 1 || out != "" || !strings.Contains(errs, "launch pre-flight failed: preflight") || !strings.Contains(errs, missing) || !strings.Contains(errs, "does not exist") {
		t.Fatalf("launch with no browser: rc=%d stdout %q stderr %q", rc, out, errs)
	}
	if after := hashList(t, hat); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("a launch with no browser changed the throwaway hat:\nbefore:\n%s\nafter:\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}

	// Control: with the stand-in browser back, the same launch empties the hat as before.
	e.rewrite(e.cfgPath, func(s string) string { return strings.Replace(s, "binary_path: "+missing, "binary_path: "+e.fake, 1) })
	if rc, _, er := e.run("launch", "tmp", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("control launch: rc=%d %s", rc, er)
	}
	if exists(planted) || exists(filepath.Join(hat, "Default", "Cookies")) {
		t.Error("control: the throwaway hat was not emptied when the browser was there")
	}
	if after := hashList(t, hat); strings.Join(after, "\n") == strings.Join(before, "\n") {
		t.Error("control: the hash list did not change, so the comparison above cannot fail")
	}
}
