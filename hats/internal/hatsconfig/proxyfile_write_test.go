package hatsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// generatedSize returns the size the generated file has or would have, read from the
// text or from the refusal message that names it.
func generatedSize(t *testing.T, f *File) int {
	t.Helper()
	text, err := f.ProxyFile()
	if err == nil {
		return len(text)
	}
	var n int
	if _, e := fmt.Sscanf(strings.TrimPrefix(err.Error(), "proxy file: the generated file would be "), "%d bytes", &n); e != nil {
		t.Fatalf("not a size refusal: %v", err)
	}
	return n
}

// sizedRules returns a rule list whose generated file is exactly size bytes, found by
// padding one host name; the test fails if none reaches it.
func sizedRules(t *testing.T, size int) *File {
	t.Helper()
	n := 1
	for lo, hi := 1, 3000*3; lo < hi; {
		mid := (lo + hi + 1) / 2
		if generatedSize(t, manyRules(mid)) <= size {
			lo = mid
		} else {
			hi = mid - 1
		}
		n = lo
	}
	for pad := 0; pad < 100; pad++ {
		f := manyRules(n)
		f.Proxy.Direct[0] = "h00000" + strings.Repeat("a", pad) + ".example.test"
		if generatedSize(t, f) == size {
			return f
		}
	}
	t.Fatalf("no rule list gives exactly %d bytes", size)
	return nil
}

// The limit is exact to the byte, in both directions: MaxProxyFileBytes is accepted,
// written, recognised later as this tool's (unchanged, then replaced); one byte more
// is refused at generation.
func TestProxyFile_SizeLimitIsExactToTheByte(t *testing.T) {
	notRoot(t)
	at := sizedRules(t, MaxProxyFileBytes)
	if text, err := at.ProxyFile(); err != nil || len(text) != MaxProxyFileBytes {
		t.Fatalf("the exact limit: %d bytes: %v", len(text), err)
	}
	over := sizedRules(t, MaxProxyFileBytes+1)
	if _, err := over.ProxyFile(); err == nil || !strings.Contains(err.Error(), fmt.Sprint(MaxProxyFileBytes+1)) {
		t.Fatalf("one byte over the limit accepted or wrong message: %v", err)
	}
	if _, _, err := over.WriteProxyFile(hatsDir(t)); err == nil {
		t.Fatal("one byte over was written")
	}
	dir := hatsDir(t)
	if _, st, err := at.WriteProxyFile(dir); err != nil || st != ProxyFileCreated {
		t.Fatalf("%v %v", st, err)
	}
	if _, st, err := at.WriteProxyFile(dir); err != nil || st != ProxyFileUnchanged {
		t.Fatalf("a file of exactly the limit was not recognised as this tool's: %v %v", st, err)
	}
	other := sizedRules(t, MaxProxyFileBytes)
	other.Proxy.Direct[1] = "z00000.example.test"
	if _, st, err := other.WriteProxyFile(dir); err != nil || st != ProxyFileReplaced {
		t.Fatalf("a file of exactly the limit was not replaced: %v %v", st, err)
	}
	// and one byte below
	below := sizedRules(t, MaxProxyFileBytes-1)
	dir = hatsDir(t)
	if _, st, err := below.WriteProxyFile(dir); err != nil || st != ProxyFileCreated {
		t.Fatalf("%v %v", st, err)
	}
	if _, st, err := below.WriteProxyFile(dir); err != nil || st != ProxyFileUnchanged {
		t.Fatalf("%v %v", st, err)
	}
}

// A file replaced by one with the same inode, size and mode but another modification
// time just before the rename is refused (the check compares the time as well).
func TestWriteProxyFile_ChangedModTimeBeforeRenameIsRefused(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	f := proxyFile(goldenProxy())
	path, _, err := f.WriteProxyFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	g := proxyFile(goldenProxy())
	g.Proxy.Direct = append(g.Proxy.Direct, "extra.example.test")
	before, _ := os.ReadFile(path)
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(p string) {
		later := time.Now().Add(time.Hour)
		os.Chtimes(p, later, later)
	}
	if _, _, err := g.WriteProxyFile(dir); err == nil || !strings.Contains(err.Error(), "changed while it was being written") {
		t.Fatalf("a changed modification time was not noticed: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the file was replaced")
	}
	onlyEmptyTemps(t, dir, 1)
}

// Under a umask that removes the owner's write bit the temporary file is still 0600,
// so the mode check and the status are true.
func TestWriteProxyFile_ModeIs0600UnderRestrictiveUmask(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	old := syscall.Umask(0o277)
	defer syscall.Umask(old)
	f := proxyFile(goldenProxy())
	path, st, err := f.WriteProxyFile(dir)
	if err != nil || st != ProxyFileCreated {
		t.Fatalf("%v %v", st, err)
	}
	if fi, _ := os.Stat(path); fi.Mode() != 0o600 {
		t.Fatalf("mode %v, want -rw-------", fi.Mode())
	}
	if _, st, err = f.WriteProxyFile(dir); err != nil || st != ProxyFileUnchanged {
		t.Fatalf("status %v (%v): a mode restore was reported while the mode stayed", st, err)
	}
}

// Two writes by one installation at once: each either succeeds or says that the file
// changed while it was being written; never a bare system error, never a corrupt or
// partial proxy.pac, and no temporary file is left behind.
func TestWriteProxyFile_ConcurrentWritesFailWithAMessage(t *testing.T) {
	notRoot(t)
	for round := 0; round < 60; round++ {
		dir := hatsDir(t)
		a, b := proxyFile(goldenProxy()), proxyFile(goldenProxy())
		b.Proxy.Direct = append(b.Proxy.Direct, "extra.example.test")
		wantA, _ := a.ProxyFile()
		wantB, _ := b.ProxyFile()
		if _, _, err := a.WriteProxyFile(dir); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, f := range []*File{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, errs[i] = f.WriteProxyFile(dir)
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil && !strings.Contains(err.Error(), "changed while it was being written") &&
				!strings.Contains(err.Error(), "run this one again") {
				t.Fatalf("a failure that does not say what happened: %v", err)
			}
		}
		got, _ := os.ReadFile(filepath.Join(dir, "proxy.pac"))
		if string(got) != wantA && string(got) != wantB {
			t.Fatal("proxy.pac is neither complete text")
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 1 {
			t.Fatalf("a temporary file was left: %v", ents)
		}
	}
}

// When the temporary file is gone at the rename (another write removed it), the error
// names the cause and says what to do, not just the system error.
func TestWriteProxyFile_RenameFailureSaysWhatHappened(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(string) {
		tmps, _ := filepath.Glob(filepath.Join(dir, "proxy.pac.tmp-*"))
		for _, p := range tmps {
			os.Remove(p)
		}
	}
	_, _, err := proxyFile(goldenProxy()).WriteProxyFile(dir)
	// A temporary file that is gone is caught by the
	// identity check before the rename, so this message replaces the rename one.
	if err == nil || !strings.Contains(err.Error(), "no longer the file this write created") || !strings.Contains(err.Error(), "nothing was renamed") {
		t.Fatalf("bare or missing error: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("left behind: %v", ents)
	}
}

func TestProxyValidate_TrailingDotMessageSaysAllDots(t *testing.T) {
	err := Proxy{Default: "direct", Direct: []string{"a.example.test."}}.Validate()
	if err == nil || strings.Contains(err.Error(), "one trailing dot") || !strings.Contains(err.Error(), "trailing dots") {
		t.Fatalf("%v", err)
	}
}
