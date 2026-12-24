package main

import (
	"bytes"
	"strings"
	"testing"
)

func runIt(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestHatsWordPassesTheRestToHats(t *testing.T) {
	code, out, _ := runIt("hats", "version")
	if code != 0 || out != "blackbird hats 0.1.0\n" {
		t.Fatalf("blackbird hats version: code %d out %q", code, out)
	}
}

func TestHatsUnknownCommandExitCodePassedThrough(t *testing.T) {
	code, _, errs := runIt("hats", "nosuchcommand")
	if code != 2 || !strings.Contains(errs, `blackbird hats: unknown command "nosuchcommand"`) {
		t.Fatalf("code %d err %q", code, errs)
	}
}

func TestHatsNoCommandPrintsHatsUsageAndExit2(t *testing.T) {
	code, _, errs := runIt("hats")
	if code != 2 || !strings.HasPrefix(errs, "usage: blackbird hats <command>") {
		t.Fatalf("code %d err %q", code, errs)
	}
}

func TestRuntimeFailureExitCodeOneIsPassedThrough(t *testing.T) {
	// status with a configuration path that is not there reports "not found" and exits 1
	// without touching anything; the code must reach the caller unchanged.
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	code, _, _ := runIt("hats", "status", "--config", dir+"/absent.yaml")
	if code != 1 {
		t.Fatalf("want exit 1 passed through, got %d", code)
	}
}

func TestVersionWord(t *testing.T) {
	code, out, _ := runIt("version")
	if code != 0 || out != "blackbird "+version+"\n" {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestUnknownWordExit2(t *testing.T) {
	code, out, errs := runIt("frobnicate")
	if code != 2 || out != "" || !strings.Contains(errs, `blackbird: unknown word "frobnicate"`) || !strings.Contains(errs, "usage: blackbird") {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
}

func TestNoWordExit2(t *testing.T) {
	code, out, errs := runIt()
	if code != 2 || out != "" || !strings.HasPrefix(errs, "usage: blackbird <word>") {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
}

func TestHatsIsNotACommandOfItsOwnAnyMore(t *testing.T) {
	// the words after "hats" are hats commands: "version" there is hats's own, not blackbird's
	_, out, _ := runIt("hats", "version")
	if strings.HasPrefix(out, "blackbird 0") {
		t.Fatalf("blackbird hats version printed the program version: %q", out)
	}
}

// The word the page's own process is started with reaches the hats code through the
// real program's dispatch: without startup data on standard input it says so.
func TestHatsServePageWordIsDispatched(t *testing.T) {
	code, _, errs := runIt("hats", "serve-page", "--config", "/nonexistent/c.yaml")
	if code != 1 || !strings.Contains(errs, "no startup data") {
		t.Fatalf("code %d err %q", code, errs)
	}
}
