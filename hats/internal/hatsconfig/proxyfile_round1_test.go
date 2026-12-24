package hatsconfig

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- text makes no promise about delivery ----

func TestProxyFile_NoPromiseAboutDelivery(t *testing.T) {
	got, err := proxyFile(goldenProxy()).ProxyFile()
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("PROXY-FILE.md")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("proxyfile.go")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"generated file": got, "PROXY-FILE.md": string(readme), "proxyfile.go": string(src)} {
		low := strings.ToLower(text)
		for _, bad := range []string{"never sent direct", "fails the request instead", "no fall-back"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s still holds %q", name, bad)
			}
		}
	}
	if strings.Contains(got, "file://") {
		t.Error("the generated file advises a file:// address")
	}
	for _, want := range []string{"not decided", "mandatory", "not tested"} {
		if !strings.Contains(got, want) {
			t.Errorf("generated file does not say %q", want)
		}
		if !strings.Contains(string(readme), want) {
			t.Errorf("PROXY-FILE.md does not say %q", want)
		}
	}
	if strings.Contains(string(readme), "file://") && !strings.Contains(string(readme), "unsupported") {
		t.Error("README names file:// without saying it is reported unsupported")
	}
}

// ---- hosts a browser sends direct cannot be routed through a proxy ----

func TestProxyValidate_BypassHostsRefusedUnderProxy(t *testing.T) {
	mk := func(h string, direct bool) Proxy {
		p := Proxy{Default: "direct", Proxies: []ProxyServer{{Name: "work", Address: "proxy.example.test:3128"}}}
		if direct {
			p.Direct = []string{h}
		} else {
			p.Via = []ProxyRoute{{Proxy: "work", Hosts: []string{h}}}
		}
		return p
	}
	refused := []string{"localhost", "LocalHost", "*.localhost", "a.localhost", "*.a.localhost", "127.0.0.1", "127.255.255.254",
		"169.254.169.254", "169.254.0.0", "169.254.1.1", "0.0.0.0"}
	for _, h := range refused {
		err := mk(h, false).Validate()
		if err == nil || !strings.Contains(err.Error(), "proxy.via[0].hosts[0]") || !strings.Contains(err.Error(), "sends direct") {
			t.Errorf("via %q: %v", h, err)
		}
		if err := mk(h, true).Validate(); err != nil {
			t.Errorf("direct %q must be accepted: %v", h, err)
		}
	}
	accepted := []string{"localhost.example.test", "notlocalhost", "localhost2", "a.localhost.example.test", "128.0.0.1", "126.255.255.255",
		privateIP(10, 0, 0, 1), privateIP(172, 16, 0, 1), privateIP(192, 168, 0, 1), "169.253.1.1", "169.255.1.1", "0.0.0.1", "1.0.0.0", "*.example.test", "0x.example.test", "0xg.example.test", "a0x7f.example.test"}
	for _, h := range accepted {
		if err := mk(h, false).Validate(); err != nil {
			t.Errorf("via %q must be accepted: %v", h, err)
		}
	}
}

// ---- a host that is an address is canonical dotted-decimal, or invalid ----

func TestProxyValidate_AddressSpellings(t *testing.T) {
	mk := func(h string, direct bool) Proxy {
		p := Proxy{Default: "direct", Proxies: []ProxyServer{{Name: "work", Address: "proxy.example.test:3128"}}}
		if direct {
			p.Direct = []string{h}
		} else {
			p.Via = []ProxyRoute{{Proxy: "work", Hosts: []string{h}}}
		}
		return p
	}
	invalid := []string{
		// decimal, single number
		"2130706433", "2851995905", "0", "3232235777",
		// hexadecimal
		"0x7f000001", "0X7F000001", "0x7f.0.0.1", "0X7F.1", "169.254.0x1.1", "0xa9fe0101", "0x0", "0x",
		// octal and leading zeros
		"0177.0.0.1", "017700000001", "0251.0376.1.1", "0127.0.0.1", "127.0.0.01", "127.000.000.001", "198.051.100.1",
		// short forms
		"127.1", "127.0.1", "169.254.1", "198.51", "1.2.3", "198.51.100",
		// too many parts, out of range
		"1.2.3.4.5", "256.1.1.1", "1.2.3.256", "999.1.1.1",
		// wildcard in front of an address spelling
		"*.0x7f", "*.127.1",
	}
	for _, h := range invalid {
		for _, direct := range []bool{true, false} {
			err := mk(h, direct).Validate()
			if err == nil {
				t.Errorf("%q (direct=%v) accepted", h, direct)
				continue
			}
			if strings.Contains(err.Error(), "sends direct") {
				t.Errorf("%q (direct=%v): reported as a bypass host, not as an invalid host: %v", h, direct, err)
			}
		}
	}
	valid := []string{"192.0.2.1", privateIP(10, 0, 0, 1), privateIP(172, 16, 0, 1), privateIP(192, 168, 0, 1), "255.255.255.255", "0.0.0.1", "203.0.113.200"}
	for _, h := range valid {
		if err := mk(h, true).Validate(); err != nil {
			t.Errorf("direct %q must be accepted: %v", h, err)
		}
		if err := mk(h, false).Validate(); err != nil {
			t.Errorf("via %q must be accepted: %v", h, err)
		}
	}
	// IPv6 in brackets, with and without a port, in both lists
	for _, h := range []string{"[::1]", "[::]", "[::ffff:0.0.0.0]", "[fe80::1]", "::1", "[::1]:80"} {
		for _, direct := range []bool{true, false} {
			if err := mk(h, direct).Validate(); err == nil {
				t.Errorf("%q (direct=%v) accepted", h, direct)
			}
		}
	}
	// under via, loopback, link-local and 0.0.0.0 are refused as hosts a browser sends direct
	for _, h := range []string{"127.0.0.1", "169.254.1.1", "0.0.0.0"} {
		if err := mk(h, false).Validate(); err == nil || !strings.Contains(err.Error(), "sends direct") {
			t.Errorf("via %q: %v", h, err)
		}
	}
}

// ---- one size limit, enforced at generation ----

func manyRules(n int) *File {
	p := Proxy{Default: "direct"}
	for i := 0; i < n; i++ {
		p.Direct = append(p.Direct, fmt.Sprintf("h%05d.example.test", i))
	}
	return proxyFile(p)
}

func TestProxyFile_OneSizeLimit(t *testing.T) {
	notRoot(t)
	if _, err := manyRules(3000 * 3).ProxyFile(); err == nil || !strings.Contains(err.Error(), "limit of") {
		t.Fatalf("too long accepted or wrong message: %v", err)
	}
	lo, hi := 1, 3000*3
	for lo < hi { // largest n whose text is accepted
		mid := (lo + hi + 1) / 2
		if _, err := manyRules(mid).ProxyFile(); err == nil {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if _, err := manyRules(lo + 1).ProxyFile(); err == nil {
		t.Fatal("not at the boundary")
	}
	text, _ := manyRules(lo).ProxyFile()
	if len(text) > MaxProxyFileBytes || len(text) < MaxProxyFileBytes-200 {
		t.Fatalf("boundary text is %d bytes, limit %d", len(text), MaxProxyFileBytes)
	}
	// whatever is written can be recognised and replaced later
	dir := hatsDir(t)
	if _, st, err := manyRules(lo).WriteProxyFile(dir); err != nil || st != ProxyFileCreated {
		t.Fatalf("%v %v", st, err)
	}
	other := manyRules(lo)
	other.Proxy.Default = "direct"
	other.Proxy.Direct[0] = "z00000.example.test"
	if _, st, err := other.WriteProxyFile(dir); err != nil || st != ProxyFileReplaced {
		t.Fatalf("the file this tool wrote at the limit was refused: %v %v", st, err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("%v", ents)
	}
}

// ---- a present but empty section is rejected ----

func TestParse_EmptyProxySectionRejected(t *testing.T) {
	notRoot(t)
	for name, tail := range map[string]string{
		"empty map":       "\nproxy: {}\n",
		"bare key":        "\nproxy:\n",
		"tilde":           "\nproxy: ~\n",
		"empty default":   "\nproxy:\n  default: \"\"\n",
		"empty lists":     "\nproxy:\n  proxies: []\n  direct: []\n  via: []\n",
		"empty default+l": "\nproxy:\n  default: \"\"\n  direct: []\n",
	} {
		f, err := Parse([]byte(Starter(testID) + tail))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := f.Validate(home); err == nil || !strings.Contains(err.Error(), "present but holds nothing") {
			t.Errorf("%s: Validate: %v", name, err)
		}
		if _, err := f.ProxyFile(); err == nil || !strings.Contains(err.Error(), "present but holds nothing") {
			t.Errorf("%s: ProxyFile: %v", name, err)
		}
		dir := hatsDir(t)
		if _, _, err := f.WriteProxyFile(dir); err == nil {
			t.Errorf("%s: WriteProxyFile accepted", name)
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 0 {
			t.Errorf("%s: wrote %v", name, ents)
		}
	}
	// no section at all is still no section: valid, nothing to generate
	f, err := Parse([]byte(Starter(testID)))
	if err != nil || f.Validate(home) != nil {
		t.Fatal(err)
	}
	if _, err := f.ProxyFile(); err == nil || !strings.Contains(err.Error(), "no proxy section") {
		t.Fatalf("%v", err)
	}
}

// A section that holds only `default: direct` is a section, not an absent one.
func TestProxyFile_DefaultAloneIsASection(t *testing.T) {
	f := proxyFile(Proxy{Default: "direct"})
	if f.Proxy.empty() {
		t.Fatal("a section with only a default was treated as empty")
	}
	text, err := f.ProxyFile()
	if err != nil || !strings.Contains(text, `return "DIRECT";`) {
		t.Fatalf("%v\n%s", err, text)
	}
	if err := (Proxy{}).Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := proxyFile(Proxy{}).ProxyFile(); err == nil {
		t.Fatal("an absent section generated a file")
	}
}

// ---- nothing is cleaned up ----

// A leftover temporary file of an interrupted write is never deleted by a later write,
// whatever it holds (the clean-up was removed: it deleted by name after a check).
func TestWriteProxyFile_LeavesEveryOtherFileAlone(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	header := proxyHeader(testID)
	left := map[string]string{
		"proxy.pac.tmp-0123456789abcdef": header + "\nfunction FindProxyForURL(){}\n",
		"proxy.pac.tmp-fedcba9876543210": "",
		"proxy.pac.tmp-0000000000000001": header,
		"proxy.pac.tmp-1111111111111111": "someone else's data\n",
	}
	for n, b := range left {
		os.WriteFile(filepath.Join(dir, n), []byte(b), 0o600)
	}
	f := proxyFile(goldenProxy())
	for i, want := range []ProxyFileStatus{ProxyFileCreated, ProxyFileUnchanged} {
		if _, st, err := f.WriteProxyFile(dir); err != nil || st != want {
			t.Fatalf("write %d: %v %v", i, st, err)
		}
		for n, b := range left {
			got, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil || string(got) != b {
				t.Errorf("write %d: %s was deleted or changed (%v)", i, n, err)
			}
		}
	}
}

// A refused write leaves the folder exactly as it was.
func TestWriteProxyFile_RefusedWriteRemovesNothing(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	os.WriteFile(filepath.Join(dir, "proxy.pac"), []byte("hand written\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "proxy.pac.tmp-0123456789abcdef"), nil, 0o600)
	before := snapshot(t, dir)
	if _, _, err := proxyFile(goldenProxy()).WriteProxyFile(dir); err == nil {
		t.Fatal("accepted")
	}
	if after := snapshot(t, dir); after != before {
		t.Fatalf("changed:\n%s\n--\n%s", before, after)
	}
}

// ---- a loosened mode is restored and reported ----

func TestWriteProxyFile_LoosenedModeIsRestoredAndReported(t *testing.T) {
	notRoot(t)
	f := proxyFile(goldenProxy())
	for _, mode := range []os.FileMode{0o666, 0o644, 0o640, 0o400, 0o700} {
		dir := hatsDir(t)
		path, _, err := f.WriteProxyFile(dir)
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, mode)
		_, st, err := f.WriteProxyFile(dir)
		if err != nil || st != ProxyFileModeRestored {
			t.Fatalf("mode %v: %v %v", mode, st, err)
		}
		if fi, _ := os.Stat(path); fi.Mode() != 0o600 {
			t.Fatalf("mode %v: now %v", mode, fi.Mode())
		}
		if b, _ := os.ReadFile(path); string(b) != goldenPAC {
			t.Fatal("text changed")
		}
		if _, st, err = f.WriteProxyFile(dir); err != nil || st != ProxyFileUnchanged {
			t.Fatalf("%v %v", st, err)
		}
		if ents, _ := os.ReadDir(dir); len(ents) != 1 {
			t.Fatalf("%v", ents)
		}
	}
}

// ---- the folder is opened once; a link anywhere in the path is refused ----

func TestWriteProxyFile_RefusesALinkInAnyComponent(t *testing.T) {
	notRoot(t)
	f := proxyFile(goldenProxy())
	base := filepath.Dir(hatsDir(t))
	real := filepath.Join(base, "real")
	os.MkdirAll(filepath.Join(real, "deeper", "hats"), 0o700)
	os.Symlink(real, filepath.Join(base, "link"))
	os.Symlink(filepath.Join(real, "deeper"), filepath.Join(real, "deeper-link"))
	for name, d := range map[string]string{
		"parent link":      filepath.Join(base, "link", "deeper", "hats"),
		"grandparent link": filepath.Join(base, "link", "deeper", "hats"),
		"middle link":      filepath.Join(real, "deeper-link", "hats"),
		"last link":        filepath.Join(real, "deeper-link"),
	} {
		_, _, err := f.WriteProxyFile(d)
		if err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, d := range []string{filepath.Join(real, "deeper", "hats"), filepath.Join(real, "deeper")} {
		if ents, _ := os.ReadDir(d); len(ents) != 0 && d == filepath.Join(real, "deeper", "hats") {
			t.Fatalf("written through a link: %v", ents)
		}
	}
	if _, err := os.Lstat(filepath.Join(real, "deeper", "hats", "proxy.pac")); err == nil {
		t.Fatal("written through a link")
	}
	// the same folder by its real path is accepted
	if _, st, err := f.WriteProxyFile(filepath.Join(real, "deeper", "hats")); err != nil || st != ProxyFileCreated {
		t.Fatalf("%v %v", st, err)
	}
}

// The folder is swapped after it was opened: the write goes nowhere.
func TestWriteProxyFile_FolderSwappedAfterOpenIsRefused(t *testing.T) {
	notRoot(t)
	f := proxyFile(goldenProxy())
	old := proxyAfterOpen
	defer func() { proxyAfterOpen = old }()

	// (a) replaced by a different real folder of the same name
	dir := hatsDir(t)
	proxyAfterOpen = func(d string) {
		os.Rename(d, d+".moved")
		os.Mkdir(d, 0o700)
		os.WriteFile(filepath.Join(d, "proxy.pac.tmp-0123456789abcdef"), nil, 0o600)
	}
	_, _, err := f.WriteProxyFile(dir)
	if err == nil || !strings.Contains(err.Error(), "not the folder that was opened") {
		t.Fatalf("got %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 || ents[0].Name() != "proxy.pac.tmp-0123456789abcdef" {
		t.Fatalf("the new folder was touched: %v", ents)
	}
	if ents, _ := os.ReadDir(dir + ".moved"); len(ents) != 0 {
		t.Fatalf("the opened folder was written: %v", ents)
	}

	// (b) replaced by a link to the opened folder
	dir = hatsDir(t)
	proxyAfterOpen = func(d string) {
		os.Rename(d, d+".moved")
		os.Symlink(d+".moved", d)
	}
	if _, _, err := f.WriteProxyFile(dir); err == nil {
		t.Fatal("accepted")
	}
	if ents, _ := os.ReadDir(dir + ".moved"); len(ents) != 0 {
		t.Fatalf("written: %v", ents)
	}
}

// ---- decisions that are pinned here ----

func TestProxyValidate_HostLengthAndHyphenEdges(t *testing.T) {
	label := func(c byte, n int) string { return strings.Repeat(string(c), n) }
	h253 := strings.Join([]string{label('a', 63), label('b', 63), label('c', 63), label('d', 61)}, ".") // 63*3+61+3 = 253
	h254 := strings.Join([]string{label('a', 63), label('b', 63), label('c', 63), label('d', 62)}, ".")
	if len(h253) != 253 || len(h254) != 254 {
		t.Fatalf("test data: %d %d", len(h253), len(h254))
	}
	mk := func(h string) Proxy { return Proxy{Default: "direct", Direct: []string{h}} }
	if err := mk(h253).Validate(); err != nil {
		t.Errorf("253 characters refused: %v", err)
	}
	if err := mk(h254).Validate(); err == nil || !strings.Contains(err.Error(), "longer than 253") {
		t.Errorf("254 characters accepted: %v", err)
	}
	// a suffix rule counts the "*." too: 253 in all is the most
	if err := mk("*." + h253[:251]).Validate(); err != nil {
		t.Errorf("a 253-character suffix rule refused: %v", err)
	}
	for _, h := range []string{"*." + h253[:252], "*." + h253} {
		if err := mk(h).Validate(); err == nil || !strings.Contains(err.Error(), "longer than 253") {
			t.Errorf("a %d-character suffix rule accepted: %v", len(h), err)
		}
	}
	for _, h := range []string{"a-.example.test", "a.example-.test", "example.test-", "-a.example.test"} {
		if err := mk(h).Validate(); err == nil || !strings.Contains(err.Error(), "hyphen") || !strings.Contains(err.Error(), "proxy.direct[0]") {
			t.Errorf("%q: %v", h, err)
		}
	}
	if err := mk("a-b.example-test.test").Validate(); err != nil {
		t.Errorf("inner hyphens refused: %v", err)
	}
}

func TestProxyFile_ChecksTheInstallationIDItself(t *testing.T) {
	// ProxyFile is called without File.Validate here: an id that is not 32 lower-case
	// hexadecimal characters must never reach the header comment.
	for _, id := range []string{"", "0123", testID + "\n// x", strings.ToUpper(testID), "0123456789abcdef0123456789abcdeg", testID + "0"} {
		f := proxyFile(goldenProxy())
		f.InstallationID = id
		if text, err := f.ProxyFile(); err == nil {
			t.Errorf("id %q accepted:\n%s", id, text)
		}
	}
}

func TestWriteProxyFile_FolderPathShapes(t *testing.T) {
	notRoot(t)
	f := proxyFile(goldenProxy())
	// refused before any file system access: none of these needs to exist
	for _, d := range []string{"/", "/hats-test-no-such-top-level-folder", "/hats-test-no-such-top-level-folder/"} {
		_, _, err := f.WriteProxyFile(d)
		if err == nil || !strings.Contains(err.Error(), "absolute, clean path below the top level") {
			t.Errorf("%q: %v", d, err)
		}
	}
	for _, d := range []string{"", "hats", "a/b", "/a/../b/hats", "/a/./b/hats", "/a//b/hats"} {
		if _, _, err := f.WriteProxyFile(d); err == nil || !strings.Contains(err.Error(), "absolute, clean path") {
			t.Errorf("%q: %v", d, err)
		}
	}
}

// The folder swap test above fails on the size when the sizes differ; here the
// file put in its place has the same size and modification time, and only its
// identity differs.
func TestWriteProxyFile_SameSizeSameTimeSwapIsRefused(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	f := proxyFile(goldenProxy())
	path, _, err := f.WriteProxyFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := goldenProxy()
	p.Default = "direct"
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(path string) {
		fi, _ := os.Stat(path)
		b, _ := os.ReadFile(path)
		other := []byte(strings.Repeat("y", len(b)))
		os.Remove(path)
		os.WriteFile(path, other, 0o600)
		os.Chtimes(path, fi.ModTime(), fi.ModTime())
	}
	_, _, err = proxyFile(p).WriteProxyFile(dir)
	if err == nil || !strings.Contains(err.Error(), "changed while it was being written") {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(path); !strings.HasPrefix(string(b), "yyyy") {
		t.Fatal("the swapped-in file was replaced")
	}
}

func TestWriteProxyFile_FileGoneBeforeRenameIsRefused(t *testing.T) {
	notRoot(t)
	dir := hatsDir(t)
	f := proxyFile(goldenProxy())
	path, _, err := f.WriteProxyFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := goldenProxy()
	p.Default = "direct"
	old := proxyBeforeRename
	defer func() { proxyBeforeRename = old }()
	proxyBeforeRename = func(path string) { os.Remove(path) }
	_, _, err = proxyFile(p).WriteProxyFile(dir)
	if err == nil || !strings.Contains(err.Error(), "disappeared while it was being written") {
		t.Fatalf("got %v", err)
	}
	// Nothing is installed; a failed write may leave only its own empty temporary file.
	onlyEmptyTemps(t, dir, 0)
	_ = path
}

// The temporary file is created exclusively: a file already at that name is never
// written through.
func TestWriteProxyFile_TemporaryFileIsExclusive(t *testing.T) {
	notRoot(t)
	oldR := proxyRandom
	defer func() { proxyRandom = oldR }()
	fixed := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	proxyRandom = func(b []byte) error { copy(b, fixed); return nil }
	name := "proxy.pac.tmp-" + hex.EncodeToString(fixed)
	dir := hatsDir(t)
	os.WriteFile(filepath.Join(dir, name), []byte("keep\n"), 0o600) // foreign content
	if _, _, err := proxyFile(goldenProxy()).WriteProxyFile(dir); err == nil {
		t.Fatal("wrote through an existing file")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "keep\n" {
		t.Fatalf("the existing file was overwritten: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(dir, "proxy.pac")); err == nil {
		t.Fatal("proxy.pac written")
	}
}
