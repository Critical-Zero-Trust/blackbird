package hatsconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

// ProxyFileName is the name of the generated proxy auto-configuration (PAC) file in
// the hats folder.
const ProxyFileName = "proxy.pac"

// MaxProxyFileBytes is the one size limit on the proxy file. ProxyFile refuses to
// generate a larger text, and an existing file larger than this is never read as
// "written by this installation", so the tool always recognises what it wrote.
const MaxProxyFileBytes = 256 << 10

// directName is the reserved word for "no proxy" in proxy.default; no proxy may be
// given this name.
const directName = "direct"

// Proxy is the short rule list in the configuration's `proxy:` section. An absent
// section means no proxy file is generated; a section that is present but holds
// nothing (`proxy: {}`, `proxy:`, empty lists) is rejected with a message (see
// File.proxyProblems). A present section must say what a host that no rule names
// does (Default): it is never guessed.
//
//	proxy:
//	  default: direct            # or the name of one of the proxies below
//	  proxies:
//	    - name: work
//	      address: proxy.example.test:3128
//	  direct:
//	    - localhost
//	    - "*.intranet.example.test"
//	  via:
//	    - proxy: work
//	      hosts: ["*.corp.example.test"]
type Proxy struct {
	Default string        `yaml:"default"`
	Proxies []ProxyServer `yaml:"proxies"`
	Direct  []string      `yaml:"direct"`
	Via     []ProxyRoute  `yaml:"via"`
}

// ProxyServer is one named proxy: Address is host:port.
type ProxyServer struct {
	Name    string `yaml:"name"`
	Address string `yaml:"address"`
}

// ProxyRoute sends Hosts through the proxy named Proxy.
type ProxyRoute struct {
	Proxy string   `yaml:"proxy"`
	Hosts []string `yaml:"hosts"`
}

// empty reports whether the section holds nothing at all.
func (p Proxy) empty() bool {
	return p.Default == "" && len(p.Proxies) == 0 && len(p.Direct) == 0 && len(p.Via) == 0
}

var portRe = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)

// checkLabels validates a dotted host name of letters, digits and hyphens and
// returns "" or a problem description.
func checkLabels(h string) string {
	if len(h) > 253 {
		return "is longer than 253 characters"
	}
	for _, l := range strings.Split(h, ".") {
		switch {
		case l == "":
			return "has an empty label (a leading, trailing or doubled dot)"
		case len(l) > 63:
			return "has a label longer than 63 characters"
		case l[0] == '-' || l[len(l)-1] == '-':
			return "has a label that starts or ends with a hyphen"
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return fmt.Sprintf("holds the character %q; only letters, digits, hyphens and dots are allowed", string(rune(c)))
			}
		}
	}
	return ""
}

// checkHostRule validates one host rule and returns its canonical (lower-case) form,
// or "" and a problem description. A rule is an exact host name ("a.example.test") or
// a suffix rule ("*.example.test": any host below that name, not the name itself).
// Nothing is escaped or repaired: a rule that is not plain is rejected.
func checkHostRule(s string) (canon string, problem string) {
	if s == "" {
		return "", "is empty"
	}
	for _, r := range s {
		switch {
		case r > 0x7e || r < 0x21:
			return "", fmt.Sprintf("holds a space, control or non-ASCII character (%q); write a plain host name", r)
		}
	}
	switch {
	case strings.Contains(s, "://"):
		return "", "has a scheme (remove everything up to and including \"://\"); write only the host name"
	case strings.ContainsAny(s, "/?#"):
		return "", "has a path, query or fragment; write only the host name"
	case strings.Contains(s, ":"):
		return "", "has a port or scheme (a colon); a host rule matches the name only; write only the host name"
	case strings.ContainsAny(s, "@\\\"'`;(){}[]<>,=&%$|^~!+"):
		i := strings.IndexAny(s, "@\\\"'`;(){}[]<>,=&%$|^~!+")
		return "", fmt.Sprintf("holds the character %q, which is not allowed in a host name", string(s[i]))
	}
	body := s
	wild := false
	if strings.HasPrefix(body, "*") {
		if !strings.HasPrefix(body, "*.") || len(body) == 2 {
			return "", "uses a wildcard in a form that is not allowed; the only form is \"*.\" followed by a host name, such as \"*.example.test\""
		}
		wild = true
		body = body[2:]
	}
	if strings.Contains(body, "*") {
		return "", "uses a wildcard in a form that is not allowed; the only form is a leading \"*.\" such as \"*.example.test\""
	}
	if strings.HasSuffix(body, ".") {
		return "", "ends with a dot; write the name without the trailing dot (the generated file ignores trailing dots on the host it is asked about)"
	}
	body = strings.ToLower(body)
	if m := checkLabels(body); m != "" {
		return "", m
	}
	if wild && len(body) > 251 {
		return "", "is longer than 253 characters (counting the \"*.\")"
	}
	if wild {
		last := body[strings.LastIndexByte(body, '.')+1:]
		if strings.Trim(last, "0123456789") == "" {
			return "", "puts a wildcard in front of a name that ends in digits, which could match part of an address; write each address as an exact rule"
		}
	}
	if looksLikeAddress(body) && !canonicalIPv4(body) {
		return "", "looks like an IPv4 address but is not written as four decimal numbers from 0 to 255 without leading zeros (such as 192.0.2.1); short, hexadecimal, octal and single-number forms are refused because browsers read them differently"
	}
	if wild {
		return "*." + body, ""
	}
	return body, ""
}

// looksLikeAddress says whether a host (lower case, labels already checked) would be
// read by a browser as an IPv4 address in some spelling: its last label is all
// decimal digits, or is 0x followed by hexadecimal digits.
func looksLikeAddress(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	if strings.Trim(last, "0123456789") == "" {
		return true
	}
	if strings.HasPrefix(last, "0x") {
		return strings.Trim(last[2:], "0123456789abcdef") == ""
	}
	return false
}

// canonicalIPv4 says whether s is four decimal numbers from 0 to 255 joined by dots,
// each without a leading zero (except 0 itself).
func canonicalIPv4(s string) bool {
	_, ok := ipv4Value(s)
	return ok
}

// ipv4Value returns the address s names if it is canonical dotted-decimal.
func ipv4Value(s string) (uint32, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return 0, false
	}
	var addr uint32
	for _, p := range parts {
		if p == "" || len(p) > 3 || strings.Trim(p, "0123456789") != "" || (len(p) > 1 && p[0] == '0') {
			return 0, false
		}
		v, _ := strconv.Atoi(p)
		if v > 255 {
			return 0, false
		}
		addr = addr<<8 | uint32(v)
	}
	return addr, true
}

// browserBypass says whether a host rule (canonical form) names a host that a browser
// sends direct whatever a proxy file answers (From the browser's documentation, not
// tested here): localhost and names below it, and the IPv4 addresses 0.0.0.0,
// 127.0.0.0/8 and 169.254.0.0/16. Addresses reach it only in canonical dotted-decimal
// form (checkHostRule rejects every other spelling of an address). IPv6 cannot be
// written as a rule. It returns a description or "".
func browserBypass(canon string) string {
	name := strings.TrimPrefix(canon, "*.")
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return "localhost or a name below it"
	}
	addr, ok := ipv4Value(name)
	if !ok {
		return ""
	}
	switch {
	case addr == 0:
		return "the address 0.0.0.0"
	case addr>>24 == 127:
		return "an address in 127.0.0.0/8 (loopback)"
	case addr>>16 == 0xA9FE:
		return "an address in 169.254.0.0/16 (link-local)"
	}
	return ""
}

// checkProxyAddress validates host:port and returns a problem or "".
func checkProxyAddress(a string) string {
	i := strings.LastIndexByte(a, ':')
	if i < 0 {
		return "must be host:port (no colon found)"
	}
	h, port := a[:i], a[i+1:]
	if h == "" || strings.ContainsAny(a, " \t\r\n") {
		return "must be host:port with a host name and no whitespace"
	}
	if strings.ContainsAny(h, ":/[]@") {
		return "must be a plain host name or IPv4 address and a port, host:port (no scheme, path, user or IPv6 form)"
	}
	if m := checkLabels(h); m != "" {
		return "host part " + m
	}
	if strings.ToLower(h) != h {
		return "host part must be lower case"
	}
	// The same host rule as the lists: an address must be four canonical decimal
	// numbers, and a name may not end in digits.
	if _, m := checkHostRule(h); m != "" {
		return "host part " + m
	}
	if n, err := strconv.Atoi(port); !portRe.MatchString(port) || err != nil || n > 65535 {
		return "port must be a number from 1 to 65535"
	}
	return ""
}

// emptySectionMessage is the problem for a proxy section that is there but holds nothing.
const emptySectionMessage = "proxy: the section is present but holds nothing (no default, proxies, direct or via); " +
	"remove it, or write proxy.default (\"direct\" or the name of a proxy) and the rules"

// proxyProblems is Proxy.problems plus the problem of a section that Parse saw but
// that holds nothing; it is what File.Validate reports.
func (f *File) proxyProblems() []string {
	if f.proxyPresent && f.Proxy.empty() {
		return []string{emptySectionMessage}
	}
	return f.Proxy.problems()
}

// problems returns every rule problem, each naming the rule; none for an absent
// section.
func (p Proxy) problems() []string {
	if p.empty() {
		return nil
	}
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	defined := map[string]bool{}
	for i, s := range p.Proxies {
		where := fmt.Sprintf("proxy.proxies[%d]", i)
		if s.Name != "" {
			where = fmt.Sprintf("proxy.proxies[%d] (%q)", i, s.Name)
		}
		switch {
		case s.Name == "":
			add("%s: name is required", where)
		case len(s.Name) > maxHatNameBytes || !hatNameRe.MatchString(s.Name):
			add("%s: name must be 1-%d characters of a-z, 0-9, '-' or '_', starting with a letter or digit", where, maxHatNameBytes)
		case s.Name == directName:
			add("%s: %q is reserved for \"no proxy\" and cannot name a proxy", where, directName)
		case defined[s.Name]:
			add("%s: duplicate proxy name", where)
		}
		defined[s.Name] = true
		if m := checkProxyAddress(s.Address); m != "" {
			add("%s: address %q %s", where, s.Address, m)
		}
	}

	switch {
	case p.Default == "":
		add("proxy.default is required when a proxy section is present: write \"direct\" (hosts no rule names go straight out) or the name of a proxy (they go through it); it is never guessed")
	case p.Default != directName && !defined[p.Default]:
		add("proxy.default %q is neither \"direct\" nor a proxy defined under proxy.proxies", p.Default)
	}

	// target per canonical host pattern: "direct" or the proxy name.
	seen := map[string]string{}
	place := func(where, rule, target string) {
		c, m := checkHostRule(rule)
		if m != "" {
			add("%s: host %q %s", where, rule, m)
			return
		}
		if prev, ok := seen[c]; ok {
			if prev == target {
				add("%s: host %q is a duplicate rule (the same host is already listed for %s)", where, rule, target)
			} else {
				add("%s: host %q contradicts an earlier rule (it is already listed for %s, here for %s)", where, rule, prev, target)
			}
			return
		}
		if target != directName {
			if b := browserBypass(c); b != "" {
				add("%s: host %q is %s, which a browser sends direct whatever a proxy file says (from documentation, not tested); it cannot go through proxy %s: list it under proxy.direct or remove it", where, rule, b, target)
				return
			}
		}
		seen[c] = target
	}
	for i, h := range p.Direct {
		place(fmt.Sprintf("proxy.direct[%d]", i), h, directName)
	}
	for i, r := range p.Via {
		where := fmt.Sprintf("proxy.via[%d]", i)
		if r.Proxy == "" {
			add("%s: proxy is required", where)
		} else if !defined[r.Proxy] {
			add("%s: proxy %q is not defined under proxy.proxies", where, r.Proxy)
		}
		if len(r.Hosts) == 0 {
			add("%s: hosts is empty", where)
		}
		for j, h := range r.Hosts {
			place(fmt.Sprintf("%s.hosts[%d]", where, j), h, r.Proxy)
		}
	}
	return out
}

// Validate checks the proxy section alone and returns all problems joined, or nil.
func (p Proxy) Validate() error {
	if pr := p.problems(); len(pr) > 0 {
		return errors.New(strings.Join(pr, "\n"))
	}
	return nil
}

// proxyHeader is the first line of a generated file. It names the installation, and
// is how a later write knows the file is this installation's own.
func proxyHeader(installationID string) string {
	return "// hats proxy file (version 1) for installation " + installationID
}

// literalRe is what any text embedded in a string in the generated file must match:
// the generator checks it again on every literal it writes.
var literalRe = regexp.MustCompile(`^[a-z0-9.:-]+$`)

// quoteLiteral returns s in double quotes for the generated file, or an error when s is
// not a plain literal (not made of the characters of literalRe). A host or an address
// that passed Validate always is one; the check is the second guard behind Validate, so
// that no text that is not plain is ever written into the JavaScript.
func quoteLiteral(s string) (string, error) {
	if !literalRe.MatchString(s) {
		return `""`, fmt.Errorf("proxy file: internal check failed: %q is not a plain literal", s)
	}
	return `"` + s + `"`, nil
}

// ProxyFile returns the text of the proxy auto-configuration file for the rules, as a
// pure function: the same rules (in any order within the lists) and installation id
// always give the same bytes. It is JavaScript, so every host and address in it has
// passed validation and is checked again against a closed character set; a rule
// that is not plain is an error, never escaped. A configuration with no proxy section
// is an error (there is nothing to generate and no default to apply).
//
// Matching, stated in the file's own comment: the host the browser asks about is
// lower-cased and trailing dots are removed; an exact rule ("a.example.test")
// matches only that name; a suffix rule ("*.example.test") matches any host below it
// and not "example.test" itself; exact rules are tried first, then suffix rules with
// the longest suffix first; a host no rule matches gets proxy.default. The text never
// follows a PROXY answer with DIRECT. That is all the file answers: whether and how a
// browser loads it, and what the browser does when it cannot, is outside this
// function (see PROXY-FILE.md).
//
// The text is refused if it is larger than MaxProxyFileBytes, the one size limit
// (the write guard recognises only files up to that size as its own).
func (f *File) ProxyFile() (string, error) {
	if !browser.ValidInstallationID(f.InstallationID) {
		return "", errors.New("proxy file: installation_id must be 32 lowercase hexadecimal characters")
	}
	p := f.Proxy
	if f.proxyPresent && p.empty() {
		return "", errors.New("proxy file: " + emptySectionMessage)
	}
	if p.empty() {
		return "", errors.New("proxy file: the configuration has no proxy section (nothing to generate)")
	}
	if err := p.Validate(); err != nil {
		return "", fmt.Errorf("proxy file: %w", err)
	}
	return generateProxyFile(f.InstallationID, p)
}

// generateProxyFile writes the file for rules that have passed Validate. Every host and
// address is checked again against the closed character set (quoteLiteral) as it is written,
// and the first one that is not plain makes the result an error and an empty text. It is a
// function of its own so that the second check can be tested with a rule Validate would refuse.
func generateProxyFile(installationID string, p Proxy) (string, error) {
	addr := map[string]string{}
	for _, s := range p.Proxies {
		addr[s.Name] = s.Address
	}
	directive := func(target string) string {
		if target == directName {
			return "DIRECT"
		}
		return "PROXY " + addr[target]
	}
	type rule struct{ host, target string }
	var exact, suffix []rule
	collect := func(h, target string) {
		c, _ := checkHostRule(h)
		if strings.HasPrefix(c, "*.") {
			suffix = append(suffix, rule{c[1:], target}) // ".example.test"
		} else {
			exact = append(exact, rule{c, target})
		}
	}
	for _, h := range p.Direct {
		collect(h, directName)
	}
	for _, r := range p.Via {
		for _, h := range r.Hosts {
			collect(h, r.Proxy)
		}
	}
	sort.Slice(exact, func(i, j int) bool { return exact[i].host < exact[j].host })
	sort.Slice(suffix, func(i, j int) bool {
		if len(suffix[i].host) != len(suffix[j].host) {
			return len(suffix[i].host) > len(suffix[j].host)
		}
		return suffix[i].host < suffix[j].host
	})

	var werr error
	lit := func(s string) string {
		q, err := quoteLiteral(s)
		if err != nil && werr == nil {
			werr = err
		}
		return q
	}
	ret := func(target string) string {
		if target == directName {
			return `return "DIRECT";`
		}
		return `return "PROXY ` + strings.Trim(lit(addr[target]), `"`) + `";`
	}

	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("%s\n", proxyHeader(installationID))
	w("// Generated by hats from the proxy section of its configuration. Do not edit:\n")
	w("// hats rewrites this file, and refuses to overwrite one it did not write.\n")
	w("//\n")
	w("// Matching: the host is lower-cased and trailing dots are removed. An exact rule\n")
	w("// matches only that host name. A suffix rule (*.name) matches any host below name\n")
	w("// and not name itself. Exact rules are tried first, then suffix rules with the\n")
	w("// longest suffix first. A host no rule matches gets the default.\n")
	w("// This file never follows a PROXY answer with DIRECT. That is all it answers: how a\n")
	w("// browser is given this file, and what it does when it cannot load it, is not decided\n")
	w("// here (documented: a browser goes direct if it cannot load a proxy file, unless its\n")
	w("// policy marks the file mandatory; from documentation, not tested).\n")
	w("//\n")
	w("// Default for a host no rule names: %s\n", defaultComment(p.Default, directive(p.Default)))
	w("function FindProxyForURL(url, host) {\n")
	w("    var h = host.toLowerCase();\n")
	w("    while (h.length > 0 && h.charAt(h.length - 1) === \".\") {\n")
	w("        h = h.substring(0, h.length - 1);\n")
	w("    }\n")
	for _, r := range exact {
		w("    if (h === %s) { %s }\n", lit(r.host), ret(r.target))
	}
	for _, r := range suffix {
		w("    if (h.length > %d && h.substring(h.length - %d) === %s) { %s }\n", len(r.host), len(r.host), lit(r.host), ret(r.target))
	}
	w("    %s\n", ret(p.Default))
	w("}\n")
	if werr != nil {
		return "", werr
	}
	if b.Len() > MaxProxyFileBytes {
		return "", fmt.Errorf("proxy file: the generated file would be %d bytes, more than the limit of %d; shorten the rule list (the same limit applies when an existing file is recognised as this tool's)", b.Len(), MaxProxyFileBytes)
	}
	return b.String(), nil
}

// defaultComment describes the default for the file's comment. The proxy name has
// passed the name rule (letters, digits, hyphen, underscore), so it cannot end the
// comment line.
func defaultComment(def, directive string) string {
	if def == directName {
		return "DIRECT (stated in the configuration)"
	}
	return directive + " (proxy \"" + def + "\")"
}

// seams for tests.
var (
	proxyEuid         = os.Geteuid
	proxyAfterOpen    = func(string) {}
	proxyBeforeRename = func(string) {}
	proxyRandom       = func(b []byte) error { _, err := rand.Read(b); return err }
)

// ProxyFileStatus says what WriteProxyFile did.
type ProxyFileStatus string

const (
	// ProxyFileCreated: the file was absent and is now written.
	ProxyFileCreated ProxyFileStatus = "created"
	// ProxyFileReplaced: this installation's earlier file was replaced.
	ProxyFileReplaced ProxyFileStatus = "replaced"
	// ProxyFileUnchanged: this installation's file already had exactly this text and mode.
	ProxyFileUnchanged ProxyFileStatus = "unchanged"
	// ProxyFileModeRestored: this installation's file had exactly this text but its mode
	// was not 0600 (it had been loosened); it was rewritten with mode 0600.
	ProxyFileModeRestored ProxyFileStatus = "mode restored"
)

// WriteProxyFile generates the proxy file (ProxyFile) and writes it as
// <dir>/proxy.pac, where dir is the hats folder (the folder of the configuration
// file and the install record). It never runs as root. dir must be an absolute,
// clean path of a real directory with no symbolic link in any component. The folder
// is opened once (an os.Root handle); the check that it has no link in it, and that
// the path names the folder that was opened, is made against that handle, and
// everything after it (reading, the temporary file, the rename) goes
// through the handle with no link followed. Mode 0600.
//
// An existing proxy.pac is replaced only if it is a regular file whose first line is
// this installation's header (the id in it equals installation_id) and it is not
// larger than MaxProxyFileBytes; that header is how it is known this tool wrote it.
// It is a convention, not proof: anyone who can write in dir can forge it, the same as
// an ownership marker. Anything else at that name (another installation's file, a
// hand-written file, a directory, a link) is refused and left untouched. A file with
// the right text but a mode other than 0600 is rewritten with 0600 and reported as
// ProxyFileModeRestored. The file is compared again just before the rename, so one
// swapped in meanwhile is refused; a swap between that last check and the rename
// itself cannot be excluded. Nothing is deleted at all: a write that fails or is
// killed can leave a proxy.pac.tmp-* file (emptied when the failure is seen), which
// is harmless.
func (f *File) WriteProxyFile(dir string) (string, ProxyFileStatus, error) {
	if proxyEuid() == 0 {
		return "", "", errors.New("proxy file: refusing to run as root; it would create a file in your home as root")
	}
	text, err := f.ProxyFile()
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.Count(dir, string(filepath.Separator)) < 2 {
		return "", "", fmt.Errorf("proxy file: the hats folder %q must be an absolute, clean path below the top level", dir)
	}
	path := filepath.Join(dir, ProxyFileName)
	rh, err := os.OpenRoot(dir)
	if err != nil {
		return "", "", fmt.Errorf("proxy file: %w", err)
	}
	defer rh.Close()
	proxyAfterOpen(dir)
	// The path must have no link in any component, and must still name the folder
	// that was opened.
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return "", "", fmt.Errorf("proxy file: the hats folder %s has a symbolic link in its path (a link in any component is refused)", dir)
	}
	pathInfo, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("proxy file: %w", err)
	}
	openInfo, err := rh.Stat(".")
	if err != nil {
		return "", "", fmt.Errorf("proxy file: %w", err)
	}
	if !pathInfo.IsDir() || !os.SameFile(pathInfo, openInfo) {
		return "", "", fmt.Errorf("proxy file: the hats folder %s is not the folder that was opened (it changed, or it is not a plain directory)", dir)
	}

	want := []byte(text)
	status := ProxyFileCreated
	var seen os.FileInfo
	switch fi, err := rh.Lstat(ProxyFileName); {
	case err == nil:
		if !fi.Mode().IsRegular() {
			return "", "", fmt.Errorf("proxy file: %s exists and is not a regular file; left untouched", path)
		}
		cur, err := readOwnProxyFile(rh, f.InstallationID)
		if err != nil {
			return "", "", fmt.Errorf("proxy file: %s %w; left untouched", path, err)
		}
		if bytes.Equal(cur, want) {
			if fi.Mode() == 0o600 {
				return path, ProxyFileUnchanged, nil
			}
			status = ProxyFileModeRestored
		} else {
			status = ProxyFileReplaced
		}
		seen = fi
	case errors.Is(err, os.ErrNotExist):
	default:
		return "", "", fmt.Errorf("proxy file: %w", err)
	}

	var rnd [8]byte
	if err := proxyRandom(rnd[:]); err != nil {
		return "", "", err
	}
	tmp := ProxyFileName + ".tmp-" + hex.EncodeToString(rnd[:])
	tf, err := rh.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", "", fmt.Errorf("proxy file: %w", err)
	}
	// A failed write deletes nothing: the temporary file is left (emptied through
	// the handle this call created), because a name can be swapped for another file
	// at any moment and an unlink works by name.
	fail := func(err error) (string, ProxyFileStatus, error) {
		tf.Truncate(0)
		tf.Close()
		return "", "", fmt.Errorf("proxy file: %w", err)
	}
	if err := tf.Chmod(0o600); err != nil { // not left to the umask
		return fail(err)
	}
	if _, err := tf.Write(want); err != nil {
		return fail(err)
	}
	if err := tf.Sync(); err != nil {
		return fail(err)
	}
	proxyBeforeRename(path)
	// Look again immediately before replacing.
	switch fi, err := rh.Lstat(ProxyFileName); {
	case err == nil:
		if seen == nil || !fi.Mode().IsRegular() || !os.SameFile(seen, fi) || fi.ModTime() != seen.ModTime() || fi.Size() != seen.Size() {
			return fail(fmt.Errorf("%s changed while it was being written; left untouched", path))
		}
	case errors.Is(err, os.ErrNotExist):
		if seen != nil {
			return fail(fmt.Errorf("%s disappeared while it was being written; nothing was replaced", path))
		}
	default:
		return fail(err)
	}
	// The temporary name must still be the file this call created and wrote through
	// its handle. The window that remains is the few instructions between this
	// Lstat and the rename itself.
	mine, err := tf.Stat()
	if err != nil {
		return fail(err)
	}
	named, err := rh.Lstat(tmp)
	if err != nil || !named.Mode().IsRegular() || !os.SameFile(mine, named) {
		return fail(fmt.Errorf("the temporary file %s is no longer the file this write created; nothing was renamed", tmp))
	}
	if err := tf.Close(); err != nil {
		return fail(err)
	}
	if err := rh.Rename(tmp, ProxyFileName); err != nil {
		return "", "", fmt.Errorf("proxy file: the temporary file %s could not be moved into place (%v); if another write was running in this folder at the same moment, run this one again", tmp, err)
	}
	return path, status, nil
}

// readOwnProxyFile reads proxy.pac through rh (no link followed) and returns its
// bytes only if it is this installation's file; otherwise an error that completes
// the sentence "<path> ...".
func readOwnProxyFile(rh *os.Root, installationID string) ([]byte, error) {
	fh, err := rh.OpenFile(ProxyFileName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot be read (%v)", err)
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("is not a regular file")
	}
	if fi.Size() > MaxProxyFileBytes {
		return nil, fmt.Errorf("is larger than %d bytes, so it is not a file this tool wrote", MaxProxyFileBytes)
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxProxyFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot be read (%v)", err)
	}
	first := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		first = data[:i]
	}
	if string(first) != proxyHeader(installationID) {
		return nil, errors.New("was not written by this installation (its first line is not this installation's header)")
	}
	return data, nil
}
