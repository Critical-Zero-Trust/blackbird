package hats

// blackbird hats doctor: read-only diagnostics. This file holds no call that can
// write, create, rename or remove: it only looks (Lstat, ReadDir, and opens for reading
// of regular files, with no blocking open and no link followed).

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// The label prefix that is hats' own, and the plist key that carries the owner (the same
// "hats:<id>" the policy marker carries). This version writes no launch agent; doctor counts
// files that carry the prefix.
const (
	agentLabelPrefix = "hats.agent."
	agentOwnerKey    = "HatsOwner"
)

const (
	doctorSeen = "seen"
	// Bounds, so that a huge folder is not read to its end: past a bound the output says
	// that the rest was not examined.
	maxSeenEntries   = 2000
	maxAgentFileSize = 64 << 10
	maxMarkerFile    = 4096
	maxPolicyRead    = 1 << 20
)

// policyKeysThatDeleteData are the two Chrome policy keys that act on every profile that
// reads the file (the browser package's refusal list).
var policyKeysThatDeleteData = []string{"ForceEphemeralProfiles", "ClearBrowsingDataOnExitList"}

var (
	policyKeyRE   = regexp.MustCompile(`<key>\s*([^<]{1,200}?)\s*</key>`)
	agentLabelRE  = regexp.MustCompile(`<key>Label</key>\s*<string>([^<]{0,256})</string>`)
	agentOwnerRE  = regexp.MustCompile(`<key>` + agentOwnerKey + `</key>\s*<string>([A-Za-z0-9._:-]{1,128})</string>`)
	markerJSONKey = regexp.MustCompile(`"installation"\s*:\s*"([0-9a-f]{32})"`)
)

// seenItem is one line of the "seen elsewhere" section.
// n is how many things that are not this installation's the line stands for (it feeds the
// summary); a line about this installation's own things, or about nothing, has n 0.
type seenItem struct {
	name, status, detail string
	n                    int
}

// safe makes text taken from disk (or from an error that quotes a path) safe to print:
// whitespace collapses to single spaces and every control or format character, and every
// byte that is not valid UTF-8, is shown as an escape. No such byte reaches the terminal.
func safe(s string) string {
	s = oneLine(s)
	var b strings.Builder
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && w == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+w])
		}
		i += w
	}
	return b.String()
}

// errText is an error's own words without the path it quotes (a path may be a foreign name).
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func (a *app) cmdDoctor(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("doctor", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats doctor: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	home, err := a.home()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats doctor: cannot determine the home directory: %v\n", err)
		return 1
	}
	goos := a.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	fmt.Fprintf(stdout, "blackbird hats doctor: blackbird hats %s on %s\n\nthis installation (the checks prove makes):\n", version, goos)

	// Own state: exactly prove's checks, line for line, with prove's exit rule. The one
	// exception is the policy line when the file is a readable regular file that is
	// unmarked or marked by another owner: that file is not this installation's to keep in
	// order, so it is described below and never makes the exit 1.
	checks := a.prove(path, home)
	var f *hatsconfig.File
	if len(checks) > 0 && checks[0].status == provePass {
		if lf, lerr := hatsconfig.Load(path); lerr == nil {
			f = lf
		}
	}
	pass, fail, unknown, exit := 0, 0, 0, 0
	for _, c := range checks {
		if c.name == "policy" && f != nil && a.foreignPolicyLine(c, policyOwner(f), goos) {
			fmt.Fprintf(stdout, "%-11s %-14s %s\n", doctorSeen, c.name, "not this installation's; described below and not counted")
			continue
		}
		fmt.Fprintf(stdout, "%-11s %-14s %s\n", safe(c.status), safe(c.name), safe(c.detail))
		switch {
		case c.ok():
			pass++
		case c.status == proveFail:
			fail++
			exit = 1
		default:
			unknown++
			if !c.neutral {
				exit = 1
			}
		}
	}

	// The hats page and the editing of the configuration: looked at only.
	fmt.Fprint(stdout, "\nthe hats page and editing (looked at only; none of it changes the exit code):\n")
	for _, s := range a.pageNotes(path) {
		fmt.Fprintf(stdout, "%-11s %-14s %s\n", safe(s.status), safe(s.name), safe(s.detail))
	}

	// What is seen that is not this installation's. It needs the configuration's
	// installation id to tell "this installation's" from "another's".
	fmt.Fprint(stdout, "\nseen elsewhere (not this installation's; looked at only, never changed; only a readable policy file that is unmarked or marked by another owner is kept out of the exit code):\n")
	var seen []seenItem
	if f == nil {
		seen = []seenItem{{"all", proveNotChecked, "the configuration is not valid or could not be read, so this installation's id is not known and nothing can be told apart from it", 0}}
	} else {
		seen = a.seenElsewhere(f, home, goos)
	}
	n := 0
	for _, s := range seen {
		fmt.Fprintf(stdout, "%-11s %-14s %s\n", safe(s.status), safe(s.name), safe(s.detail))
		n += s.n
	}
	count := "no other item(s) seen"
	if n > 0 {
		count = fmt.Sprintf("%d other item(s) seen", n)
	}
	fmt.Fprintf(stdout, "\n%d passed, %d failed, %d not checked; %s\n", pass, fail, unknown, count)
	return exit
}

// foreignPolicyLine reports whether prove's policy line is a failure only because the
// machine-wide policy file is a readable regular file that is unmarked or marked by another
// owner. A link, folder, pipe, oversized or unreadable entry, and a malformed marker, are
// not: they stay prove's failure or "not checked".
func (a *app) foreignPolicyLine(c proveCheck, own, goos string) bool {
	if goos != "darwin" || c.status != proveFail {
		return false
	}
	p := a.policyState()
	if p.Err != nil || !p.Exists || p.Malformed || (p.Marked && p.Owner == own) {
		return false
	}
	return c.detail == oneLine("present, "+p.RefusalFor(own)+"; blackbird hats would refuse to overwrite or remove it")
}

// seenElsewhere looks at the machine-wide policy file, launch agents and markers that are
// not this installation's. A foreign thing is described by what it is and how many there
// are; no marker text, label, file name or policy key of another component is printed.
func (a *app) seenElsewhere(f *hatsconfig.File, home, goos string) []seenItem {
	own := policyOwner(f)
	var out []seenItem
	out = append(out, a.seenPolicy(own, goos)...)
	out = append(out, a.seenAgents(own, home)...)
	out = append(out, seenMarkers(f, home)...)
	return out
}

// readSmall reads a regular file of at most max bytes without blocking and without
// following a link. kind is set (and nothing opened) when the path is not a regular file.
func readSmall(lstat func() (fs.FileInfo, error), open func(flag int) (*os.File, error), max int64) (data []byte, kind string, err error) {
	fi, err := lstat()
	if err != nil {
		return nil, "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, "a symbolic link", nil
	}
	if !fi.Mode().IsRegular() {
		return nil, fileKind(fi.Mode()), nil
	}
	if fi.Size() > max {
		return nil, fmt.Sprintf("larger than %d bytes", max), nil
	}
	h, err := open(os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW)
	if err != nil {
		return nil, "", err
	}
	defer h.Close()
	got, err := h.Stat()
	if err != nil {
		return nil, "", err
	}
	if !got.Mode().IsRegular() {
		return nil, fileKind(got.Mode()), nil
	}
	b, err := io.ReadAll(io.LimitReader(h, max+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > max {
		return nil, fmt.Sprintf("larger than %d bytes", max), nil
	}
	return b, "", nil
}

func readSmallPath(p string, max int64) ([]byte, string, error) {
	return readSmall(func() (fs.FileInfo, error) { return os.Lstat(p) },
		func(flag int) (*os.File, error) { return os.OpenFile(p, flag, 0) }, max)
}

// seenPolicy describes the machine-wide policy file. The path is the fixed one (or the test
// seam), never a foreign name; the file's owner text and keys are never printed.
func (a *app) seenPolicy(own, goos string) []seenItem {
	if goos != "darwin" {
		return []seenItem{{"policy", doctorSeen, "no machine-wide policy path on " + goos, 0}}
	}
	p := a.policyPath
	if p == "" {
		p = browser.ManagedPolicyPath
	}
	data, kind, err := readSmallPath(p, maxPolicyRead)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []seenItem{{"policy", doctorSeen, "no machine-wide policy file at " + p, 0}}
	case err != nil:
		return []seenItem{{"policy", proveNotChecked, "cannot read " + p + ": " + errText(err), 1}}
	case kind != "":
		return []seenItem{{"policy", doctorSeen, "a machine-wide policy path that is not a usable file (it is " + kind + "); not opened: " + p, 1}}
	}
	owner, marked, malformed := browser.PolicyOwner(data)
	content := policyContent(data)
	switch {
	case malformed:
		return []seenItem{{"policy", doctorSeen, "a policy file with an unreadable owner marker (malformed or repeated); " + content, 1}}
	case !marked:
		return []seenItem{{"policy", doctorSeen, "a policy file with no owner marker, so not marked as this installation's; " + content, 1}}
	case owner == own:
		return []seenItem{{"policy", doctorSeen, "the policy file is marked as this installation's; " + content, 0}}
	}
	return []seenItem{{"policy", doctorSeen, "a policy file marked by another owner; " + content, 1}}
}

// policyContent says how many keys the file has and whether it sets either of the two
// keys that act on every profile's data. No other key name is ever printed.
func policyContent(data []byte) string {
	keys := policyKeyRE.FindAllSubmatch(data, -1)
	s := fmt.Sprintf("%d key(s)", len(keys))
	var hit []string
	for _, k := range policyKeysThatDeleteData {
		for _, m := range keys {
			if string(m[1]) == k {
				hit = append(hit, k)
				break
			}
		}
	}
	if len(hit) > 0 {
		s += "; it sets " + strings.Join(hit, " and ") + ", which act on every hat's profile data"
	}
	return s
}

// firstEntries reads at most maxSeenEntries entries of a folder (asking for one more only to
// know whether there were more), so that a huge folder is never read to its end.
func firstEntries(h interface {
	ReadDir(n int) ([]fs.DirEntry, error)
}) (ents []fs.DirEntry, more bool, err error) {
	ents, err = h.ReadDir(maxSeenEntries + 1)
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	if more = len(ents) > maxSeenEntries; more {
		ents = ents[:maxSeenEntries]
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	return ents, more, nil
}

// tally counts foreign things by what they are, so a folder of any size prints a bounded
// number of lines and no name.
type tally struct {
	status, text string
}

func printTally(name string, t map[tally]int) []seenItem {
	keys := make([]tally, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].text < keys[j].text })
	var out []seenItem
	for _, k := range keys {
		out = append(out, seenItem{name, k.status, fmt.Sprintf("%d %s", t[k], k.text), t[k]})
	}
	return out
}

func (a *app) seenAgents(own, home string) []seenItem {
	dir := a.agentsDir
	if dir == "" {
		dir = filepath.Join(home, "Library", "LaunchAgents")
	}
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []seenItem{{"agents", doctorSeen, "no launch agents folder at " + dir, 0}}
	case err != nil:
		return []seenItem{{"agents", proveNotChecked, "cannot look at " + dir + ": " + errText(err), 0}}
	case fi.Mode()&os.ModeSymlink != 0:
		return []seenItem{{"agents", doctorSeen, dir + " is a symbolic link (never followed)", 1}}
	case !fi.IsDir():
		return []seenItem{{"agents", doctorSeen, dir + " is not a folder", 1}}
	}
	h, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return []seenItem{{"agents", proveNotChecked, "cannot read " + dir + ": " + errText(err), 0}}
	}
	defer h.Close()
	ents, more, rerr := firstEntries(h)
	if rerr != nil {
		return []seenItem{{"agents", proveNotChecked, "cannot read " + dir + ": " + errText(rerr), 0}}
	}
	t := map[tally]int{}
	mine, others := 0, 0
	for _, en := range ents {
		name := en.Name()
		if !strings.HasPrefix(name, agentLabelPrefix) || !strings.HasSuffix(name, ".plist") {
			others++ // counted by name only; not opened, not described
			continue
		}
		data, kind, rerr := readSmallPath(filepath.Join(dir, name), maxAgentFileSize)
		switch {
		case rerr != nil:
			t[tally{proveNotChecked, "file(s) under hats' prefix that could not be read (" + errText(rerr) + ")"}]++
			continue
		case kind != "":
			t[tally{doctorSeen, "file(s) under hats' prefix that are not usable files (a link, folder, pipe or oversized); not opened"}]++
			continue
		}
		label := ""
		if m := agentLabelRE.FindSubmatch(data); m != nil {
			label = string(m[1])
		}
		o := agentOwnerRE.FindSubmatch(data)
		switch {
		case label != strings.TrimSuffix(name, ".plist"):
			t[tally{doctorSeen, "file(s) under hats' prefix whose label does not match the file name; blackbird hats would not touch them"}]++
		case o == nil:
			t[tally{doctorSeen, "file(s) under hats' prefix with no owner marker; blackbird hats would not touch them"}]++
		case string(o[1]) != own:
			t[tally{doctorSeen, "file(s) under hats' prefix marked by another installation"}]++
		default:
			mine++
		}
	}
	out := printTally("agents", t)
	tail := fmt.Sprintf("%d agent file(s) of this installation; %d other file(s) in %s not under hats' prefix, counted only and not opened", mine, others, dir)
	if more {
		tail += fmt.Sprintf("; only the first %d entries were examined", maxSeenEntries)
	}
	return append(out, seenItem{"agents", doctorSeen, tail, others})
}

// markerText says what a marker file is, by its own content, for a marker that is not this
// installation's (or "" when it is this installation's). It never repeats the marker.
func markerText(data []byte, ownID string) string {
	s := string(data)
	switch {
	case s == "":
		return "an empty marker file"
	case !strings.Contains(s, `"tool":"hats-managed"`):
		return "a marker file that blackbird hats did not write"
	case strings.Contains(s, `"version":1`) && markerJSONKey.FindStringSubmatch(s) == nil:
		return "a marker of an older version, with no installation id"
	}
	m := markerJSONKey.FindStringSubmatch(s)
	switch {
	case m == nil:
		return "a marker file that blackbird hats cannot read"
	case m[1] == ownID:
		return ""
	}
	return "a marker of another installation"
}

func seenMarkers(f *hatsconfig.File, home string) []seenItem {
	root := f.RootDir(home)
	fi, err := os.Lstat(root)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return []seenItem{{"markers", proveNotChecked, "the profiles root is not a usable folder (see root-folder); no marker was looked at", 0}}
	}
	rh, err := os.OpenRoot(root)
	if err != nil {
		return []seenItem{{"markers", proveNotChecked, "cannot open the profiles root: " + errText(err), 0}}
	}
	defer rh.Close()
	d, err := rh.Open(".")
	if err != nil {
		return []seenItem{{"markers", proveNotChecked, "cannot read the profiles root: " + errText(err), 0}}
	}
	defer d.Close()
	ents, more, rerr := firstEntries(d)
	if rerr != nil {
		return []seenItem{{"markers", proveNotChecked, "cannot read the profiles root: " + errText(rerr), 0}}
	}
	declared := map[string]bool{}
	for _, h := range f.Hats {
		declared[browser.ManagedProfileDirName(h.Name)] = true
	}
	// look reads one marker. what is the root or a declared hat's folder (named by the
	// configuration), or "" for an undeclared folder, which is only tallied.
	t := map[tally]int{}
	var out []seenItem
	look := func(rel, what string) {
		data, kind, err := readSmall(func() (fs.FileInfo, error) { return rh.Lstat(rel) },
			func(flag int) (*os.File, error) { return rh.OpenFile(rel, flag, 0) }, maxMarkerFile)
		var status, text string
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return
		case err != nil:
			status, text = proveNotChecked, "a marker that could not be read ("+errText(err)+")"
		case kind != "":
			status, text = doctorSeen, "a marker path that is not a usable file (a link, folder, pipe or oversized); not opened"
		default:
			if text = markerText(data, f.InstallationID); text == "" {
				return
			}
			status = doctorSeen
		}
		if what != "" {
			out = append(out, seenItem{"markers", status, text + " in " + what, 1})
			return
		}
		t[tally{status, "folder(s) under hats' prefix, not declared, with " + text}]++
	}
	look(browser.RootMarkerName, "the profiles root")
	others := 0
	for _, en := range ents {
		name := en.Name()
		if !strings.HasPrefix(name, browser.ProfileDirPrefix) || name == browser.ProfileDirPrefix {
			if name != browser.RootMarkerName {
				others++ // counted only
			}
			continue
		}
		what := ""
		if declared[name] {
			what = filepath.Join(root, name)
		}
		fi, lerr := rh.Lstat(name)
		switch {
		case lerr != nil:
			t[tally{proveNotChecked, "folder(s) under hats' prefix that could not be looked at (" + errText(lerr) + ")"}]++
			continue
		case fi.Mode()&os.ModeSymlink != 0:
			t[tally{doctorSeen, "link(s) under hats' prefix in the profiles root (never followed)"}]++
			continue
		case !fi.IsDir():
			t[tally{doctorSeen, "entr(ies) under hats' prefix in the profiles root that are not folders"}]++
			continue
		}
		look(filepath.Join(name, browser.ProfileMarkerName), what)
	}
	out = append(out, printTally("markers", t)...)
	tail := fmt.Sprintf("%d other entr(ies) in the profiles root not under hats' prefix, counted only and not opened", others)
	if more {
		tail += fmt.Sprintf("; only the first %d entries were examined", maxSeenEntries)
	}
	return append(out, seenItem{"markers", doctorSeen, tail, others})
}
