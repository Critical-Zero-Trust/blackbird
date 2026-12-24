package hatsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckProxyFile(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	const other = "fedcba9876543210fedcba9876543210"
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "hats")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pac := filepath.Join(dir, ProxyFileName)
	snapshot := func() string {
		var b strings.Builder
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			fi, _ := e.Info()
			b.WriteString(e.Name() + " " + fi.Mode().String() + " " + fi.ModTime().String() + "\n")
		}
		return b.String()
	}

	if st, err := CheckProxyFile(dir, id); st != ProxyFileAbsent || err != nil {
		t.Errorf("absent: %q %v", st, err)
	}
	own := proxyHeader(id) + "\nfunction FindProxyForURL(u, h) { return \"DIRECT\"; }\n"
	if err := os.WriteFile(pac, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshot()
	if st, err := CheckProxyFile(dir, id); st != ProxyFileOwn || err != nil {
		t.Errorf("own: %q %v", st, err)
	}
	// Negative control: another installation's id is not this one's.
	if st, err := CheckProxyFile(dir, other); st != ProxyFileForeign || err == nil {
		t.Errorf("another installation: %q %v", st, err)
	}
	if snapshot() != before {
		t.Error("the check changed the folder")
	}
	// A link is foreign and is not followed.
	real := filepath.Join(filepath.Dir(dir), "real.pac")
	if err := os.WriteFile(real, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pac); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, pac); err != nil {
		t.Fatal(err)
	}
	if st, err := CheckProxyFile(dir, id); st != ProxyFileForeign || err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("link: %q %v", st, err)
	}
	// A folder that cannot be opened is unknown, not foreign.
	if st, err := CheckProxyFile(filepath.Join(dir, "nope"), id); st != "" || err == nil {
		t.Errorf("no folder: %q %v", st, err)
	}
}
