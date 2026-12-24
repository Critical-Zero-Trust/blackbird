package browser

import (
	"os"
	"path/filepath"
	"strings"
)

// StrongGuardRoot returns root when the rule for strong-guard roots selects the marker-based guard
// for h, and "" (the legacy guard, today's behaviour) otherwise. The rule selects h
// only when all of these hold; it reads, and writes nothing:
//   - root is set and absolute, and h's profile_dir is exactly <root>/hat-<name>;
//   - root equals, holds or lies inside no other group's profile_dir, compared by file
//     identity (see pathsNest), so letter case, links and firmlinks cannot hide a
//     folder that exists today, and a root that could name a folder not yet created
//     (same lowest existing ancestor, both continuing below it) is refused;
//   - the profiles root passes the checks launch applies, and h's folder is absent,
//     empty, or already carries own's marker for h's name and class.
//
// A group created later in the new layout is therefore on markers; an existing
// folder, which is not at that path, never is. all is every group of the configuration.
func StrongGuardRoot(root string, own Owner, h Hat, all []Hat) string {
	if root == "" || h.Name == "" {
		return ""
	}
	root = filepath.Clean(ProfileDirFor(Hat{ProfileDir: root}))
	if !filepath.IsAbs(root) || root == string(filepath.Separator) {
		return ""
	}
	if filepath.Clean(ProfileDirFor(h)) != filepath.Join(root, ManagedProfileDirName(h.Name)) {
		return ""
	}
	if !PlainGroupName(h.Name) {
		return ""
	}
	state, ok := StrongGuardRootUsable(root, own, all)
	if !ok {
		return ""
	}
	for _, o := range all {
		if o.ProfileDir == "" || skippedChild(root, o) {
			continue
		}
		if pathsNest(root, filepath.Clean(ProfileDirFor(o))) {
			return ""
		}
	}
	if state == RootAbsent || state == RootEmpty {
		return root
	}
	if _, err := ProfileOwnership(root, h.Name, h.Durability, own); err != nil {
		return ""
	}
	return root
}

// PlainGroupName reports whether a group name is usable as a directory name: the one
// rule of the package (profileLocation calls it, and so do the marker guard's selection and
// the count), so a group the rule selects is never one every launch then refuses. The
// name is not empty, not "." or "..", does not start with ".", and holds no "/", "\" or
// NUL. Only such a name is trusted to mean the folder <root>/hat-<name> when joined as
// text; any other group is judged by identity.
func PlainGroupName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, `/\`+"\x00")
}

// skippedChild reports whether group o is left out of the root's overlap judgement: its
// folder is exactly <root>/hat-<name> and its name is one path element (no "/", "\" or
// NUL), so that folder is a direct child of the root whatever sits there: nothing, a
// folder, a regular file, or a link, working or dangling. That group alone is refused by
// ProfileOwnership (a link or a file is never one the guard owns) and by the package's own
// name rule (PlainGroupName, for a name such as ".x"); no other group's decision depends
// on it. Any other group is judged by file identity. This is the one place that decides
// a skip by path text.
func skippedChild(root string, o Hat) bool {
	if o.Name == "" || strings.ContainsAny(o.Name, `/\`+"\x00") {
		return false
	}
	return filepath.Clean(ProfileDirFor(o)) == filepath.Join(root, ManagedProfileDirName(o.Name))
}

// StrongGuardRootUsable reports whether root can be judged at all: it is absolute and
// not "/", passes the checks launch applies to a profiles root (the returned state is
// CheckManagedRoot's), and its own path and the path of every group the rule judges by
// identity can be examined: no dangling link, unreadable folder or regular file in the
// way. StrongGuardRoot calls it for every group with the same list. It does not judge
// overlap: StrongGuardRoot does, after it, and the count asks StrongGuardRoot (about a
// probe group) rather than this function, so a root the binary refuses, an overlapping
// one included, never prints a count.
func StrongGuardRootUsable(root string, own Owner, all []Hat) (state string, ok bool) {
	root = filepath.Clean(ProfileDirFor(Hat{ProfileDir: root}))
	if root == "" || !filepath.IsAbs(root) || root == string(filepath.Separator) {
		return "", false
	}
	paths := []string{root}
	for _, o := range all {
		if o.ProfileDir != "" && !skippedChild(root, o) {
			paths = append(paths, filepath.Clean(ProfileDirFor(o)))
		}
	}
	for _, p := range paths {
		// A link whose target does not exist cannot be resolved, so it is refused here
		// and nowhere else; an unreadable folder or a file in the way fails the anchors.
		if _, ok := resolveExisting(p); !ok {
			return "", false
		}
		if _, ok := pathAnchors(p); !ok {
			return "", false
		}
	}
	st, err := CheckManagedRoot(root, own)
	if err != nil {
		return "", false
	}
	return st, true
}

// pathsNest reports whether a equals, holds or lies inside b, or could. File identity
// (os.SameFile) decides wherever a folder exists, so a case variant on a case-insensitive
// volume, a link, or a firmlink path reaches the same answer as the real path. Where the
// tail of a path does not exist yet, no name is compared: the volume alone decides
// which spellings are one name (normalisation, full case folding), so two paths whose
// lowest existing ancestor is the same folder and that both continue below it are
// treated as possibly nesting. A path that cannot be examined (an unreadable folder, a
// regular file in the way) counts as nesting. A dangling link is refused earlier, in
// StrongGuardRootUsable, only. One place decides a skip by path text (skippedChild); the
// other text comparisons only refuse or only choose wording.
func pathsNest(a, b string) bool {
	ra, _ := resolveExisting(a) // callers pass paths StrongGuardRootUsable has examined
	rb, _ := resolveExisting(b)
	for _, x := range []string{filepath.Clean(a), ra} {
		for _, y := range []string{filepath.Clean(b), rb} {
			ax, okx := pathAnchors(x)
			ay, oky := pathAnchors(y)
			if !okx || !oky || anchorsHold(ax, ay) || anchorsHold(ay, ax) {
				return true
			}
		}
	}
	return false
}

// anchor is an existing prefix of a path (its identity) and the number of names that
// follow it.
type anchor struct {
	info os.FileInfo
	rest int
}

// pathAnchors lists the existing prefixes of the absolute path p, shallowest first. The
// last one is the lowest existing ancestor. ok is false when a prefix cannot be examined.
func pathAnchors(p string) (as []anchor, ok bool) {
	if !filepath.IsAbs(p) {
		return nil, false
	}
	names := strings.Split(strings.TrimPrefix(p, string(filepath.Separator)), string(filepath.Separator))
	cur := string(filepath.Separator)
	for i := 0; i <= len(names); i++ {
		if i > 0 {
			cur = filepath.Join(cur, names[i-1])
		}
		fi, err := os.Stat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				break
			}
			return nil, false
		}
		rest := 0
		for _, n := range names[i:] {
			if n != "" {
				rest++
			}
		}
		as = append(as, anchor{info: fi, rest: rest})
	}
	return as, len(as) > 0
}

// anchorsHold reports whether the path behind inner equals, lies inside, or could lie
// inside the path behind outer. When outer exists in full, identity decides. When it does
// not, a prefix of inner that is not inner's lowest existing ancestor continues in a
// name that exists, which differs from outer's missing one; only inner's own lowest
// existing ancestor, when it is outer's and both have names left, is undecidable.
func anchorsHold(inner, outer []anchor) bool {
	low := outer[len(outer)-1]
	for i, a := range inner {
		if !os.SameFile(a.info, low.info) {
			continue
		}
		if low.rest == 0 || (i == len(inner)-1 && a.rest >= low.rest) {
			return true
		}
	}
	return false
}

// resolveExisting resolves links in the longest existing part of p and appends the rest.
// ok is false when a component exists (by Lstat) but cannot be resolved, for example a
// dangling link; StrongGuardRootUsable then refuses the root.
func resolveExisting(p string) (string, bool) {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest), true
		}
		if _, err := os.Lstat(cur); err == nil || cur == filepath.Dir(cur) {
			return "", false
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}
