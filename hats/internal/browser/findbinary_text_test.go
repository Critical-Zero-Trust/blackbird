package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A configured browser path is run as it was checked, not as a text cleaner would
// rewrite it. "<base>/link/../chrome" names the parent of the folder the link points to,
// not "<base>" : cleaning it by text gives another file. The stand-ins here are small scripts that
// write a marker, never a browser.

func standIn(t *testing.T, path, marker string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s' " + marker + " > \"$(dirname \"$0\")/ran\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func ranMarker(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ran"))
	if err != nil {
		return ""
	}
	return string(b)
}

// layout: <base>/real/chrome is the browser; <base>/link points to <base>/real/sub, so
// <base>/link/../chrome is <base>/real/chrome by the file system and <base>/chrome by text.
func linkLayout(t *testing.T) (base, path string) {
	t.Helper()
	b, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	standIn(t, filepath.Join(b, "real", "chrome"), "real")
	if err := os.MkdirAll(filepath.Join(b, "real", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(b, "real", "sub"), filepath.Join(b, "link")); err != nil {
		t.Fatal(err)
	}
	return b, b + "/link/../chrome"
}

func strictLinkCfg(p string) Config {
	return Config{Configured: true, BinaryPath: p, StrictBinaryPath: true}
}

func TestFindBinaryStrictReturnsTheCheckedPathUnchanged_LinkedSideOnly(t *testing.T) {
	base, p := linkLayout(t)
	got, err := FindBinary(strictLinkCfg(p))
	if err != nil || got != p {
		t.Fatalf("got %q %v, want the text that was checked, %q", got, err, p)
	}
	if err := PreFlight(context.Background(), strictLinkCfg(p), Hat{Name: "g"}, Deps{}); err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if err := exec.Command(got).Run(); err != nil {
		t.Fatal(err)
	}
	if m := ranMarker(t, filepath.Join(base, "real")); m != "real" {
		t.Errorf("the checked file did not run (marker %q)", m)
	}
}

func TestFindBinaryStrictDoesNotStartAnotherFileAtTheCleanedPath(t *testing.T) {
	base, p := linkLayout(t)
	standIn(t, filepath.Join(base, "chrome"), "other") // what a text cleaner would pick
	got, err := FindBinary(strictLinkCfg(p))
	if err != nil {
		t.Fatal(err)
	}
	if got == filepath.Join(base, "chrome") || strings.Contains(got, "link/../") == false {
		t.Fatalf("the path was rewritten: %q", got)
	}
	if err := exec.Command(got).Run(); err != nil {
		t.Fatal(err)
	}
	if m := ranMarker(t, filepath.Join(base, "real")); m != "real" {
		t.Errorf("the checked file did not run (marker %q)", m)
	}
	if m := ranMarker(t, base); m != "" {
		t.Errorf("the other executable was started (marker %q)", m)
	}
}

func TestFindBinaryStrictRelativePathIsJoinedToTheWorkingFolderNotCleaned(t *testing.T) {
	base, _ := linkLayout(t)
	t.Chdir(base)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	standIn(t, filepath.Join(base, "chrome"), "other")
	rel := "link/../chrome"
	got, err := FindBinary(strictLinkCfg(rel))
	if err != nil || got != wd+"/"+rel {
		t.Fatalf("got %q %v, want %q", got, err, wd+"/"+rel)
	}
	if err := exec.Command(got).Run(); err != nil {
		t.Fatal(err)
	}
	if m := ranMarker(t, filepath.Join(base, "real")); m != "real" || ranMarker(t, base) != "" {
		t.Errorf("markers: real %q, other %q", m, ranMarker(t, base))
	}
}
