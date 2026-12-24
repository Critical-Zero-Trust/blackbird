package hats

import (
	"os"
	"strings"
	"testing"
)

// A character device that is not a terminal (the null device) must not count as a
// terminal: `hats remove NAME` with stdin from it must say that a terminal or --yes is
// needed, not that a typed name did not match.
func TestReaderIsTerminal_NullDeviceIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if readerIsTerminal(f)() {
		t.Fatal("the null device was taken for a terminal")
	}
}

func TestReaderIsTerminal_PipeAndRegularFileAreNot(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if readerIsTerminal(r)() {
		t.Fatal("a pipe was taken for a terminal")
	}
	if readerIsTerminal(strings.NewReader("x"))() {
		t.Fatal("a non-file reader was taken for a terminal")
	}
}
