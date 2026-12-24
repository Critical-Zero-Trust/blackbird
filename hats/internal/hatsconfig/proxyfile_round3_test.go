package hatsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// onlyEmptyTemps requires that dir holds `others` entries that are not temporary
// files, and that every proxy.pac.tmp-* file is empty (a failed write empties its own).
func onlyEmptyTemps(t *testing.T, dir string, others int) {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	n := 0
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "proxy.pac.tmp-") {
			if fi, err := e.Info(); err != nil || fi.Size() != 0 {
				t.Fatalf("temporary file %s is not empty", e.Name())
			}
			continue
		}
		n++
	}
	if n != others {
		t.Fatalf("unexpected entries: %v", ents)
	}
}

// The error path deletes nothing, whatever sits at the temporary name.
func TestRound3_ErrorPathDeletesNothing(t *testing.T) {
	notRoot(t)
	for name, mk := range map[string]func(p string){
		"user file":    func(p string) { os.WriteFile(p, []byte("user data\n"), 0o600) },
		"empty folder": func(p string) { os.Mkdir(p, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := hatsDir(t)
			f := proxyFile(goldenProxy())
			path, _, err := f.WriteProxyFile(dir)
			if err != nil {
				t.Fatal(err)
			}
			g := goldenProxy()
			g.Direct = append(g.Direct, "extra.example.test")
			old := proxyBeforeRename
			defer func() { proxyBeforeRename = old }()
			proxyBeforeRename = func(p string) {
				tmps, _ := filepath.Glob(filepath.Join(dir, "proxy.pac.tmp-*"))
				if len(tmps) != 1 {
					t.Errorf("expected one temporary file, got %v", tmps)
					return
				}
				os.Remove(tmps[0])
				mk(tmps[0])
				later := time.Now().Add(time.Hour) // trigger the error path
				os.Chtimes(p, later, later)
			}
			if _, _, err := proxyFile(g).WriteProxyFile(dir); err == nil {
				t.Fatal("expected a refusal")
			}
			tmps, _ := filepath.Glob(filepath.Join(dir, "proxy.pac.tmp-*"))
			if len(tmps) != 1 {
				t.Fatalf("the object at the temporary name was deleted: %v", tmps)
			}
			if name == "user file" {
				if b, _ := os.ReadFile(tmps[0]); string(b) != "user data\n" {
					t.Fatalf("user file changed: %q", b)
				}
			}
			_ = path
		})
	}
}

// A proxy address's host follows the host rule; port 1 to 65535.
func TestRound3_ProxyAddressFollowsHostRule(t *testing.T) {
	bad := []string{"999.999.999.999:3128", "1.2.3.4.5:3128", "example.123:3128", "198.051.100.1:3128",
		"127.1:3128", "0x7f000001:3128", "2130706433:3128", "256.1.1.1:3128"}
	good := []string{"proxy.example.test:3128", privateIP(10, 0, 0, 1) + ":3128", privateIP(172, 16, 0, 1) + ":3128", privateIP(192, 168, 0, 1) + ":3128", "192.0.2.255:1", "a-b.example.test:65535"}
	for _, a := range bad {
		if m := checkProxyAddress(a); m == "" || !strings.Contains(m, "host part") {
			t.Errorf("%s: accepted or wrong message %q", a, m)
		}
	}
	for _, a := range good {
		if m := checkProxyAddress(a); m != "" {
			t.Errorf("%s: refused: %s", a, m)
		}
	}
	for _, a := range []string{"x.example.test:0", "x.example.test:65536", "x.example.test:03128"} {
		if checkProxyAddress(a) == "" {
			t.Errorf("%s: accepted", a)
		}
	}
	p := goldenProxy()
	p.Proxies[0].Address = "999.999.999.999:3128"
	if err := p.Validate(); err == nil {
		t.Fatal("Validate accepted it")
	}
}

// A foreign file put at the temporary name is not installed.
func TestRound3_ForeignFileAtTemporaryNameIsRefused(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	path, _, err := proxyFile(goldenProxy()).WriteProxyFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	g := goldenProxy()
	g.Direct = append(g.Direct, "extra.example.test")
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(string) {
		tmps, _ := filepath.Glob(filepath.Join(dir, "proxy.pac.tmp-*"))
		os.Remove(tmps[0])
		os.WriteFile(tmps[0], []byte("foreign\n"), 0o600)
	}
	_, _, err = proxyFile(g).WriteProxyFile(dir)
	if err == nil || !strings.Contains(err.Error(), "no longer the file this write created") {
		t.Fatalf("got %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("proxy.pac was replaced")
	}
	tmps, _ := filepath.Glob(filepath.Join(dir, "proxy.pac.tmp-*"))
	if len(tmps) != 1 {
		t.Fatalf("foreign file not left in place: %v", tmps)
	}
	if b, _ := os.ReadFile(tmps[0]); string(b) != "foreign\n" {
		t.Fatalf("foreign file changed: %q", b)
	}
}

// The pre-rename check pins the size (same file, same time, other size).
func TestRound3_SizeChangeBeforeRenameIsRefused(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	path, _, err := proxyFile(goldenProxy()).WriteProxyFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	g := goldenProxy()
	g.Direct = append(g.Direct, "extra.example.test")
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(p string) {
		os.WriteFile(p, append([]byte("x"), make([]byte, 0)...), 0o600) // same file, other size
		os.Chtimes(p, fi.ModTime(), fi.ModTime())
	}
	if _, _, err := proxyFile(g).WriteProxyFile(dir); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("got %v", err)
	}
}

// The second guard behind Validate: text that is not a plain literal is refused, never
// written into the JavaScript. Validate allows only plain characters, so the guard is
// reached here directly, with the text a hand-built value would carry.
func TestQuoteLiteralRefusesWhatIsNotPlain(t *testing.T) {
	for _, bad := range []string{`a"b`, "a b", "Upper.example", "a;b", "", `a\b`, "a\nb"} {
		q, err := quoteLiteral(bad)
		if err == nil || err.Error() != fmt.Sprintf("proxy file: internal check failed: %q is not a plain literal", bad) {
			t.Errorf("%q: %v", bad, err)
		}
		if strings.Contains(q, bad) && bad != "" {
			t.Errorf("%q: the refused text came back in %q", bad, q)
		}
	}
	for _, good := range []string{"a.example.test", "proxy-1.example.test", "x-9"} {
		if q, err := quoteLiteral(good); err != nil || q != `"`+good+`"` {
			t.Errorf("control %q: %q %v", good, q, err)
		}
	}
}

// The generator checks every host and address again as it writes them. Here it is given rules
// that Validate would refuse (an address with a capital letter, a host with a quote); the result is
// an error and no text, not a file with the text in it.
func TestGenerateProxyFileRefusesARuleThatIsNotPlain(t *testing.T) {
	good := Proxy{Default: "direct", Proxies: []ProxyServer{{Name: "p1", Address: "proxy.example.test:3128"}},
		Via: []ProxyRoute{{Proxy: "p1", Hosts: []string{"a.example.test"}}}}
	if txt, err := generateProxyFile(testID, good); err != nil || !strings.Contains(txt, `"a.example.test"`) {
		t.Fatalf("control: %v\n%s", err, txt)
	}
	badAddr := good
	badAddr.Proxies = []ProxyServer{{Name: "p1", Address: "Proxy.Example.test:3128"}}
	badHost := good
	badHost.Via = []ProxyRoute{{Proxy: "p1", Hosts: []string{`a".example.test`}}}
	for name, p := range map[string]Proxy{"address": badAddr, "host": badHost} {
		txt, err := generateProxyFile(testID, p)
		if err == nil || !strings.HasPrefix(err.Error(), "proxy file: internal check failed: ") {
			t.Errorf("%s: err = %v", name, err)
		}
		if txt != "" {
			t.Errorf("%s: a text was returned with the error:\n%s", name, txt)
		}
	}
}
