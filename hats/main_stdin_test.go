package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Main takes its standard input from the caller. Only a terminal counts as a
// terminal for `remove`'s typed confirmation; a reader that is not a file, a regular file or a nil
// file never does.
func TestReaderIsTerminal(t *testing.T) {
	if readerIsTerminal(strings.NewReader("keep\n"))() {
		t.Error("a string reader is not a terminal")
	}
	var nilFile *os.File
	if readerIsTerminal(nilFile)() {
		t.Error("a nil file is not a terminal")
	}
	reg, err := os.Create(filepath.Join(t.TempDir(), "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if readerIsTerminal(reg)() {
		t.Error("a regular file is not a terminal")
	}
	dev, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if readerIsTerminal(dev)() {
		t.Error("the null device is a character device but not a terminal")
	}
}

// Main returns the exit code and writes to the writers it was given; it does not exit the process.
func TestMainReturnsExitCodes(t *testing.T) {
	var out, errb strings.Builder
	if rc := Main([]string{"version"}, strings.NewReader(""), &out, &errb); rc != 0 || out.String() != "blackbird hats "+version+"\n" || errb.Len() != 0 {
		t.Errorf("version: rc=%d out=%q err=%q", rc, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if rc := Main(nil, strings.NewReader(""), &out, &errb); rc != 2 || out.Len() != 0 || !strings.HasPrefix(errb.String(), "usage: blackbird hats <command>") {
		t.Errorf("no command: rc=%d out=%q err=%q", rc, out.String(), errb.String())
	}
}
