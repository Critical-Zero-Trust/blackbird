package browser

// inspect.go — durable profile inspect (metadata-only) and flush (wipe) operations.
//
// Guardrails:
//   - Inspect is METADATA ONLY: cookie domain/count/time + login origin/date.
//     Never reads password_value, username_value, or any secret bytes.
//   - All inspect output is scanned with scanSecrets before return.
//   - No new Go dependencies: SQLite access via /usr/bin/sqlite3 -readonly on a
//     COPY of the DB. If sqlite3 is absent or errors, fall back to filesystem
//     metadata (Degraded:true).
//   - Flush refuses when SingletonLock exists (Chrome is running).
//   - ProfileDir is resolved from the hat's name — never from caller-supplied
//     path (no path traversal).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ── Profile directory helpers ─────────────────────────────────────────────────

// ProfileDirFor expands the hat's profile directory (~-expansion at runtime).
func ProfileDirFor(g Hat) string {
	return expandHome(g.ProfileDir)
}

// IsRunning reports whether Chrome currently holds the profile directory's
// SingletonLock (a symlink Chrome creates while it is running).
// Uses os.Lstat so it detects the symlink even if the target is stale.
func IsRunning(profileDir string) bool {
	lockPath := filepath.Join(profileDir, "SingletonLock")
	_, err := os.Lstat(lockPath)
	return err == nil // present → Chrome is (or was recently) running
}

// ── Flush ─────────────────────────────────────────────────────────────────────

// FlushScope enumerates the known flush scopes.
type FlushScope string

const (
	FlushFull    FlushScope = "full"
	FlushCookies FlushScope = "cookies"
	FlushLogins  FlushScope = "logins"
	FlushCache   FlushScope = "cache"
	FlushHistory FlushScope = "history"
)

// ValidFlushScopes is the allowlist of accepted scopes.
var ValidFlushScopes = map[FlushScope]bool{
	FlushFull:    true,
	FlushCookies: true,
	FlushLogins:  true,
	FlushCache:   true,
	FlushHistory: true,
}

// flushPaths maps each selective scope to the paths under <profileDir>/Default/
// (and Default/Network/) that it removes. Missing paths are silently skipped
// (idempotent). Paths are relative to the Default/ subdirectory unless they
// start with "Network/" in which case they are under Default/Network/.
var flushPaths = map[FlushScope][]string{
	FlushCookies: {
		"Cookies",
		"Cookies-journal",
		"Network/Cookies",
		"Network/Cookies-journal",
	},
	FlushLogins: {
		"Login Data",
		"Login Data-journal",
	},
	FlushCache: {
		"Cache",
		"Code Cache",
		"GPUCache",
		"DawnGraphiteCache",
		"DawnWebGPUCache",
	},
	FlushHistory: {
		"History",
		"History-journal",
		"Visited Links",
		"Top Sites",
		"Top Sites-journal",
	},
}

// loginDataAccountGlob covers "Login Data For Account" variants Chrome writes
// (e.g. "Login Data For Account-journal"). They are handled with a glob in
// FlushProfile because the suffix varies.
const loginDataAccountGlob = "Login Data For Account*"

// FlushProfile wipes the profile directory (or a named category within it).
// It refuses if Chrome is running (SingletonLock present).
//
// Before anything is read or removed the folder must pass the purge path guard
// (safeToPurgeFolder) as given and after symbolic links are resolved: an absolute path
// inside the legacy profile folder (Names.LegacyFolder), never the home folder or one above it, with
// no ownership marker at, above or below it. An absolute in-tree folder that does
// not exist is a no-op. This is the legacy guard; FlushProfileIn is the
// marker-based one.
//
// Race, a known limit: a swap of the profile folder itself
// after the check is caught by the identity comparison; a swap of an ancestor
// folder between the check and the open is not, and needs a process at the user's
// own uid renaming folders during a flush.
//
// Scopes:
//   - "full"    — removes all children of profileDir; then re-ensures the 0700 dir.
//   - "cookies" — removes Cookies + Network/Cookies (+ journals).
//   - "logins"  — removes Login Data, Login Data For Account* (+ journals).
//   - "cache"   — removes Cache, Code Cache, GPUCache, Dawn*Cache.
//   - "history" — removes History, Visited Links, Top Sites (+ journals).
//
// The selective scopes refuse a linked Default (or Default/Network for cookies)
// and delete through a handle on the profile folder. Missing paths are not
// errors (idempotent). Marker files are never removed.
func (c Config) FlushProfile(profileDir string, scope FlushScope) error {
	if !ValidFlushScopes[scope] {
		return fmt.Errorf("unknown flush scope %q; valid: full, cookies, logins, cache, history", scope)
	}
	resolved, err := flushGuardResolved(profileDir, c.Names.LegacyFolder)
	if err != nil {
		return err
	}
	if resolved == "" {
		return nil // nothing to flush
	}
	if IsRunning(profileDir) {
		// Determine a human-readable name from the directory for the error message.
		name := filepath.Base(profileDir)
		return fmt.Errorf("Chrome profile %q appears to be running (SingletonLock present) — quit the %s instance first", name, name)
	}

	// Open the folder once, confirm the handle is the folder the guard judged, and
	// remove only through the handle. A swap of the folder itself after the check is
	// caught by the identity comparison below. A swap of an ancestor folder between the
	// check and the open is not caught: it needs a process at the user's own uid
	// renaming folders during a flush, and is a
	// known limit of the same class as the purge race.
	rh, err := os.OpenRoot(profileDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // nothing to flush
		}
		return fmt.Errorf("flush %s: open %s: %w", scope, profileDir, err)
	}
	defer rh.Close()
	hi, err := rh.Stat(".")
	if err != nil {
		return fmt.Errorf("flush %s: stat %s: %w", scope, profileDir, err)
	}
	// The resolved path held no link when the guard ran, so Lstat names the folder
	// the guard judged only if no ancestor was swapped since (see the note above).
	if gi, err := os.Lstat(resolved); err != nil || !os.SameFile(hi, gi) {
		return fmt.Errorf("refusing to flush %q: the folder changed after it was checked", profileDir)
	}

	if scope != FlushFull {
		return flushSelective(rh, profileDir, scope)
	}
	// Remove all children, keeping the folder itself.
	entries, err := fs.ReadDir(rh.FS(), ".")
	if err != nil {
		return fmt.Errorf("flush full: read dir %s: %w", profileDir, err)
	}
	for _, e := range entries {
		if isMarkerName(e.Name()) {
			continue
		}
		if err := rh.RemoveAll(e.Name()); err != nil {
			return fmt.Errorf("flush full: remove %s: %w", filepath.Join(profileDir, e.Name()), err)
		}
	}
	// Re-ensure 0700 through the handle (as EnsureProfileDir does by path).
	if hi.Mode().Perm() != 0o700 {
		if err := rh.Chmod(".", 0o700); err != nil {
			return fmt.Errorf("chmod 0700 %s: %w", profileDir, err)
		}
	}
	return nil
}

// FlushProfileIn is the marker-based flush: dir must be a profile folder directly
// inside the marked profiles root, carrying this installation's own valid profile
// marker (an absent, empty, unmarked or foreign-marked folder, a marker of another
// installation or a version 1 marker is refused: flush never adopts). Scope full
// removes every child except the two marker files and refuses a nested marker;
// the selective scopes run through a handle on the profile folder.
func FlushProfileIn(dir, root string, scope FlushScope, own Owner) error {
	return flushProfileIn(dir, root, scope, own, "", "")
}

// FlushHat flushes one hat's profile folder, choosing the guard exactly as Launch
// does (Config.guardRoot). A hat on the legacy guard goes through FlushProfile
// unchanged. A hat on the marker-based guard is flushed through the marker path for
// its own name and class only: the folder must be <root>/hat-<name>, owned by this
// installation for that name and class, with no marker below it before scope full.
// A folder that does not exist is a no-op, as on the legacy path.
func FlushHat(cfg Config, hat Hat, scope FlushScope) error {
	dir := ProfileDirFor(hat)
	root := cfg.guardRoot(hat)
	if root != "" && hat.Name == "" {
		return fmt.Errorf("refusing to flush %q: the hat has no name", dir)
	}
	if root == "" {
		return cfg.FlushProfile(dir, scope)
	}
	if !ValidFlushScopes[scope] {
		return fmt.Errorf("unknown flush scope %q; valid: full, cookies, logins, cache, history", scope)
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		// Only "does not exist" is absent. The root and the owner are judged as every
		// other operation judges them, so success is not reported for a root or an
		// installation id they refuse.
		if _, err := checkManagedRoot(root, managedHomes(), cfg.owner(false)); err != nil {
			return fmt.Errorf("refusing to flush %q: %w", dir, err)
		}
		if !absentUnderRoot(dir, root, hat.Name) {
			return fmt.Errorf("refusing to flush %q: it is not <profiles root>/%s for the root %q", dir, ManagedProfileDirName(hat.Name), root)
		}
		return nil // nothing to flush
	}
	return flushProfileIn(dir, root, scope, cfg.owner(false), hat.Name, hat.Durability)
}

// absentUnderRoot reports whether the absent folder dir is, by name, <root>/hat-<name>
// (by text, or through links in the parent resolving to the root). Nothing is read
// below dir, so no folder is judged here; it only keeps a stray path from passing as
// a no-op.
func absentUnderRoot(dir, root, hat string) bool {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(root) || hat == "" || filepath.Base(dir) != ManagedProfileDirName(hat) {
		return false
	}
	for _, el := range strings.Split(dir, string(filepath.Separator)) {
		if el == ".." {
			return false
		}
	}
	if filepath.Dir(filepath.Clean(dir)) == filepath.Clean(root) {
		return true
	}
	pr, err1 := resolve(filepath.Dir(dir))
	rr, err2 := resolve(root)
	if err1 != nil || err2 != nil {
		return false
	}
	pfi, err1 := os.Stat(pr)
	rfi, err2 := os.Stat(rr)
	return err1 == nil && err2 == nil && os.SameFile(pfi, rfi)
}

// flushProfileIn is FlushProfileIn for a known hat and class; both empty derives the
// hat from the folder name and accepts either class.
func flushProfileIn(dir, root string, scope FlushScope, own Owner, wantHat, wantClass string) error {
	if !ValidFlushScopes[scope] {
		return fmt.Errorf("unknown flush scope %q; valid: full, cookies, logins, cache, history", scope)
	}
	if root == "" {
		return fmt.Errorf("refusing to flush %q: no profiles root given", dir)
	}
	if !safeToPurgeInFolder(dir, root, "") {
		return fmt.Errorf("refusing to flush %q: it is not a directory directly inside the profiles root %q, or the root is not acceptable", dir, root)
	}
	rh, err := openManagedRoot(root, managedHomes(), false, Owner{ID: own.ID})
	if err != nil {
		return err
	}
	defer rh.Close()
	name := filepath.Base(dir)
	hat := strings.TrimPrefix(name, ProfileDirPrefix)
	if hat == name {
		return fmt.Errorf("refusing to flush %q: not a %s<hat> folder", dir, ProfileDirPrefix)
	}
	classes := []string{"durable", "throwaway"}
	if wantHat != "" {
		hat, classes = wantHat, []string{wantClass}
	}
	if err := profileLocation(rh, dir, hat); err != nil {
		return err
	}
	ph, err := rh.OpenRoot(name)
	if err != nil {
		return err
	}
	defer ph.Close()
	if err := sameProfileFolder(rh, ph, name); err != nil {
		return err
	}
	flushAfterOpen()
	owned := false
	var stErr error
	for _, class := range classes {
		st, err := profileStateIn(ph, rh.own, hat, class)
		if err == nil && st == profOwned {
			owned = true
			break
		}
		if err != nil && stErr == nil {
			stErr = err
		}
	}
	if !owned {
		if stErr != nil {
			return fmt.Errorf("refusing to flush: %w", stErr)
		}
		return fmt.Errorf("refusing to flush profile directory for hat %q: it has no ownership marker", hat)
	}
	// The lock and the process table are judged for the pinned folder ph, not for the
	// name. The process table check is the marker flush's own (a known hat); the old
	// FlushProfileIn entry point keeps its lock-only check and proceeds when ps fails.
	if lockHeld(ph) {
		return fmt.Errorf("Chrome profile %q appears to be running (SingletonLock present) — quit the %s instance first", name, name)
	}
	if wantHat != "" && flushInUse(dir, ph) {
		return fmt.Errorf("Chrome profile %q appears to be running (a process holds it) — quit the %s instance first", name, name)
	}
	// Every scope scans: a selective removal below a nested marked root would delete
	// another installation's data as surely as full does.
	if nested, err := nestedMarkerIn(ph); err != nil {
		return fmt.Errorf("profile directory for hat %q could not be scanned for a nested profiles root; not flushing: %w", hat, err)
	} else if nested != "" {
		return fmt.Errorf("profile directory for hat %q contains another profiles root or profile (%s); not flushing it", hat, nested)
	}
	flushAfterChecks()
	// The checks ran by name; the removal runs through ph. ph was compared with the
	// name before the checks and is compared again now, so the folder checked is the
	// folder acted on.
	if err := sameProfileFolder(rh, ph, name); err != nil {
		return err
	}
	if scope != FlushFull {
		return flushSelectivePinned(ph, dir, scope)
	}
	entries, err := fs.ReadDir(ph.FS(), ".")
	if err != nil {
		return fmt.Errorf("flush full: read dir %s: %w", dir, err)
	}
	for _, e := range entries {
		if isMarkerName(e.Name()) {
			continue
		}
		if err := ph.RemoveAll(e.Name()); err != nil {
			return fmt.Errorf("flush full: remove %s: %w", filepath.Join(dir, e.Name()), err)
		}
	}
	return nil
}

// flushAfterOpen runs after the folder is open and before the ownership checks read
// it. A package-level var so a test can swap the folder at that point.
var flushAfterOpen = func() {}

// flushAfterChecks runs between the by-name checks and the final identity
// comparison. A package-level var so a test can swap the folder at that point.
var flushAfterChecks = func() {}

// sameProfileFolder requires name, looked at without following a link, to be a real
// directory and the very folder ph is open on.
func sameProfileFolder(rh *managedRoot, ph *os.Root, name string) error {
	li, err := rh.Lstat(name)
	if err != nil {
		return fmt.Errorf("refusing to flush %q: %w", name, err)
	}
	if !li.IsDir() || li.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("refusing to flush %q: it is a link or not a directory", name)
	}
	hi, err := ph.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(li, hi) {
		return fmt.Errorf("refusing to flush %q: the folder changed while it was being checked", name)
	}
	return nil
}

// SafeToPurge exposes the purge path rule so that a test outside the
// package can compare verdicts.
func (c Config) SafeToPurge(dir string) bool { return safeToPurgeFolder(dir, c.Names.LegacyFolder) }

func isMarkerName(n string) bool {
	return strings.EqualFold(n, RootMarkerName) || strings.EqualFold(n, ProfileMarkerName)
}

// flushGuardResolved applies the purge path guard to the folder as given and, when
// it exists, to its symbolic-link-resolved path. It runs on the path text before the
// folder is read, so an empty, relative, root, home-folder, too-short or
// out-of-tree value is refused. It also returns the resolved folder, or ""
// when the folder does not exist. A failure to resolve the path, other than "does
// not exist", is a refusal: the guard errs towards refusing.
func flushGuardResolved(dir, folder string) (string, error) {
	refuse := func() error {
		return fmt.Errorf("refusing to flush %q: not a safe profile folder (it must be an absolute path inside a %q folder, not the home folder or one above it, with no ownership marker at, above or below it)", dir, folder)
	}
	// scanFailed gives a failed marker scan its own message. It runs only after the
	// guard has already refused, so it changes the text, never the decision.
	scanFailed := func(p string) error {
		if err := purgeScanError(p, folder); err != nil {
			return fmt.Errorf("refusing to flush %q: could not scan it for ownership markers: %w", dir, err)
		}
		return nil
	}
	if !safeToPurgeFolder(dir, folder) {
		if e := scanFailed(dir); e != nil {
			return "", e
		}
		return "", refuse()
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil || !safeToPurgeFolder(resolved, folder) {
		if err == nil {
			if e := scanFailed(resolved); e != nil {
				return "", e
			}
		}
		return "", refuse()
	}
	return resolved, nil
}

// purgeScanError returns the error of the ownership-marker scan for an absolute
// path inside the legacy profile folder, or nil when the scan succeeds, the path
// is elsewhere, or the folder does not exist. It does not touch safeToPurgeFolder.
func purgeScanError(p, folder string) error {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || !strings.Contains(p, string(filepath.Separator)+folder+string(filepath.Separator)) {
		return nil
	}
	if _, err := ownershipMarkerOnPath(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// lockHeld reports whether the pinned profile folder holds Chrome's SingletonLock (a
// link, so it is looked at without following it).
func lockHeld(ph *os.Root) bool {
	_, err := ph.Lstat("SingletonLock")
	// Only "not there" says nothing: a lock that cannot be looked at counts as held.
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// flushInUse is the process-table check of the marker flush: the text match every
// other operation uses, and the pinned folder under another spelling. A
// package-level var so a test can supply the answer without reading the process table.
var flushInUse = func(dir string, ph *os.Root) bool {
	if held, _ := launchProfileInUse(dir); held {
		return true
	}
	want, err := ph.Stat(".")
	if err != nil {
		return true
	}
	return profileHeldByAliasOf(want)
}

// flushSelective removes the scope's named files under Default/ through the handle
// rh opened on the profile folder, so no path can leave the folder. It refuses a
// linked Default, and a linked Default/Network for the cookies scope.
func flushSelective(rh *os.Root, profileDir string, scope FlushScope) error {
	paths := flushPaths[scope]
	checks := []string{"Default"}
	if scope == FlushCookies {
		checks = append(checks, "Default/Network")
	}
	for _, rel := range checks {
		fi, err := rh.Lstat(rel)
		if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("flush %s: refusing: %s is a symbolic link", scope, filepath.Join(profileDir, filepath.FromSlash(rel)))
		}
	}

	allPaths := make([]string, 0, len(paths)+4)
	allPaths = append(allPaths, paths...)
	if scope == FlushLogins {
		// For logins, also glob the "Login Data For Account*" pattern.
		matches, _ := fs.Glob(rh.FS(), "Default/"+loginDataAccountGlob)
		for _, m := range matches {
			allPaths = append(allPaths, path.Base(m))
		}
	}

	for _, rel := range allPaths {
		// Paths like "Network/Cookies" are under Default/Network/.
		target := path.Join("Default", rel)
		p := filepath.Join(profileDir, filepath.FromSlash(target))
		if err := rh.RemoveAll(target); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("flush %s: remove %s: %w", scope, p, err)
		}
	}
	return nil
}

// flushAfterPin runs once the selective flush holds its directory handles. A
// package-level var so a test can swap a name for a link at that point.
var flushAfterPin = func() {}

// flushSelectivePinned removes the scope's named files under Default/ through handles
// opened on the profile folder's Default (and, for cookies, Default/Network), so no
// path can leave the folder. Each handle is opened first and then compared with
// what its name is, without following a link: a link at either name is refused, and
// a name swapped for a link after the check cannot redirect the removal, since the
// removals run through the handle already open. Only the marker flush uses it; the
// legacy flushSelective is unchanged.
func flushSelectivePinned(rh *os.Root, profileDir string, scope FlushScope) error {
	paths := flushPaths[scope]
	pin := func(parent *os.Root, name, shown string) (*os.Root, error) {
		li, err := parent.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("flush %s: %w", scope, err)
		}
		if li.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("flush %s: refusing: %s is a symbolic link", scope, filepath.Join(profileDir, shown))
		}
		if !li.IsDir() {
			return nil, fmt.Errorf("flush %s: refusing: %s is not a directory", scope, filepath.Join(profileDir, shown))
		}
		h, err := parent.OpenRoot(name)
		if err != nil {
			return nil, fmt.Errorf("flush %s: %w", scope, err)
		}
		hi, err := h.Stat(".")
		li2, err2 := parent.Lstat(name)
		if err != nil || err2 != nil || !os.SameFile(li, hi) || !os.SameFile(li2, hi) {
			h.Close()
			return nil, fmt.Errorf("flush %s: refusing: %s changed while it was being checked", scope, filepath.Join(profileDir, shown))
		}
		return h, nil
	}
	dh, err := pin(rh, "Default", "Default")
	if err != nil {
		return err
	}
	if dh == nil {
		return nil
	}
	defer dh.Close()
	var nh *os.Root
	if scope == FlushCookies {
		if nh, err = pin(dh, "Network", "Default/Network"); err != nil {
			return err
		}
		if nh != nil {
			defer nh.Close()
		}
	}

	flushAfterPin()
	allPaths := make([]string, 0, len(paths)+4)
	allPaths = append(allPaths, paths...)
	if scope == FlushLogins {
		// For logins, also glob the "Login Data For Account*" pattern.
		matches, _ := fs.Glob(dh.FS(), loginDataAccountGlob)
		for _, m := range matches {
			allPaths = append(allPaths, path.Base(m))
		}
	}

	for _, rel := range allPaths {
		// Paths like "Network/Cookies" are under Default/Network/.
		h, leaf := dh, rel
		if d, f := path.Split(rel); d == "Network/" {
			h, leaf = nh, f
		}
		if h == nil {
			continue
		}
		p := filepath.Join(profileDir, "Default", filepath.FromSlash(rel))
		if err := h.RemoveAll(leaf); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("flush %s: remove %s: %w", scope, p, err)
		}
	}
	return nil
}

// ── Inspect ───────────────────────────────────────────────────────────────────

// DomainStat holds aggregate cookie stats for one host_key.
type DomainStat struct {
	HostKey       string `json:"host_key"`
	Count         int    `json:"count"`
	LastAccessUTC string `json:"last_access_utc,omitempty"` // RFC3339 or raw int as string
}

// OriginStat holds the last-used date for one login origin.
type OriginStat struct {
	OriginURL    string `json:"origin_url"`
	DateLastUsed string `json:"date_last_used,omitempty"` // RFC3339 or raw int as string
}

// InspectTotals holds aggregate counts across the whole profile.
type InspectTotals struct {
	CookieDomainCount int `json:"cookie_domain_count"`
	CookieTotal       int `json:"cookie_total"`
	LoginOriginCount  int `json:"login_origin_count"`
}

// InspectResult is returned by InspectProfile.
type InspectResult struct {
	ProfileDir    string        `json:"profile_dir"`
	Exists        bool          `json:"exists"`
	Degraded      bool          `json:"degraded,omitempty"` // true when sqlite3 absent/errored; FS metadata only
	CookieDomains []DomainStat  `json:"cookie_domains,omitempty"`
	LoginOrigins  []OriginStat  `json:"login_origins,omitempty"`
	Totals        InspectTotals `json:"totals"`
}

// sqliteQueryFn is the seam tests replace to avoid exec'ing /usr/bin/sqlite3.
// Signature: (dbPath, query string) → ([]string of "|"-separated rows, error).
var sqliteQueryFn = realSqliteQuery

// realSqliteQuery runs /usr/bin/sqlite3 -readonly on the given DB file and
// returns the output lines. Returns an error if sqlite3 is absent or fails.
func realSqliteQuery(dbPath, query string) ([]string, error) {
	const sqlite3Bin = "/usr/bin/sqlite3"
	if _, err := os.Stat(sqlite3Bin); err != nil {
		return nil, fmt.Errorf("sqlite3 not available at %s", sqlite3Bin)
	}
	out, err := exec.Command(sqlite3Bin, "-readonly", dbPath, query).Output()
	if err != nil {
		return nil, fmt.Errorf("sqlite3 exec: %w", err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// chromeEpochToRFC3339 converts a Chrome timestamp (microseconds since
// 1601-01-01 00:00:00 UTC) to an RFC3339 string. Returns the raw value
// as a string if conversion fails.
func chromeEpochToRFC3339(microsStr string) string {
	microsStr = strings.TrimSpace(microsStr)
	if microsStr == "" || microsStr == "0" {
		return ""
	}
	var micros int64
	if _, err := fmt.Sscanf(microsStr, "%d", &micros); err != nil {
		return microsStr
	}
	// Chrome epoch: Jan 1, 1601 → Jan 1, 1970 is 11644473600 seconds.
	const epochDeltaSec int64 = 11644473600
	sec := micros/1_000_000 - epochDeltaSec
	ns := (micros % 1_000_000) * 1000
	t := time.Unix(sec, ns).UTC()
	return t.Format(time.RFC3339)
}

// cookieDBPath returns the path to the Cookies database, trying Default/Network/Cookies
// first (Chrome 96+) then Default/Cookies (older).
func cookieDBPath(profileDir string) string {
	candidates := []string{
		filepath.Join(profileDir, "Default", "Network", "Cookies"),
		filepath.Join(profileDir, "Default", "Cookies"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// loginDBPath returns the path to the Login Data database.
func loginDBPath(profileDir string) string {
	p := filepath.Join(profileDir, "Default", "Login Data")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// InspectProfile gathers metadata-only stats about a durable profile directory.
// It never reads, decrypts, or returns credential values.
//
// If the directory or DB files are absent, returns Exists:false, no error.
// If sqlite3 is absent or fails, returns Degraded:true with filesystem metadata only.
// The marshaled result is scanned with scanSecrets before return.
func (c Config) InspectProfile(profileDir string) (InspectResult, error) {
	result := InspectResult{ProfileDir: profileDir}

	// Check if the profile directory exists at all.
	if _, err := os.Stat(profileDir); err != nil {
		if os.IsNotExist(err) {
			return result, nil // Exists remains false
		}
		return result, fmt.Errorf("inspect: stat %s: %w", profileDir, err)
	}
	result.Exists = true

	// --- Cookies ---
	cookieDB := cookieDBPath(profileDir)
	if cookieDB != "" {
		rows, err := c.inspectCookieDB(cookieDB)
		if err != nil {
			result.Degraded = true
		} else {
			result.CookieDomains = rows
		}
	}

	// --- Login Data ---
	loginDB := loginDBPath(profileDir)
	if loginDB != "" {
		rows, err := c.inspectLoginDB(loginDB)
		if err != nil {
			result.Degraded = true
		} else {
			result.LoginOrigins = rows
		}
	}

	// --- Totals ---
	total := 0
	for _, d := range result.CookieDomains {
		total += d.Count
	}
	result.Totals = InspectTotals{
		CookieDomainCount: len(result.CookieDomains),
		CookieTotal:       total,
		LoginOriginCount:  len(result.LoginOrigins),
	}

	// --- ScanSecrets defense-in-depth ---
	// Scan only the data rows (domains + origins), not the full result, because
	// the ProfileDir path can contain macOS temp-dir segments that look base64-ish
	// to the pattern scanner. The invariant we enforce is that NO credential value
	// appears in any row — the allowlisted queries select only host_key, COUNT,
	// last_access_utc, origin_url, date_last_used. Those are what we scan.
	type dataOnly struct {
		CookieDomains []DomainStat `json:"cookie_domains,omitempty"`
		LoginOrigins  []OriginStat `json:"login_origins,omitempty"`
	}
	// json.Marshal cannot fail here: the rows hold only strings and ints, and
	// TestInspectRowsHoldOnlyStringsAndInts keeps it so.
	b, _ := json.Marshal(dataOnly{CookieDomains: result.CookieDomains, LoginOrigins: result.LoginOrigins})
	if err := scanSecrets(b); err != nil {
		return InspectResult{}, fmt.Errorf("inspect: %w", err)
	}

	return result, nil
}

// inspectCookieDB queries the Cookies DB for (host_key, COUNT(*), MAX(last_access_utc))
// per domain. Operates on a temp copy to avoid locking the live DB.
func (c Config) inspectCookieDB(dbPath string) ([]DomainStat, error) {
	tmp, err := copyDBToTemp(dbPath, c.inspectTempPattern())
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)

	const q = `SELECT host_key, COUNT(*), MAX(last_access_utc) FROM cookies GROUP BY host_key ORDER BY COUNT(*) DESC LIMIT 200;`
	lines, err := sqliteQueryFn(tmp, q)
	if err != nil {
		return nil, err
	}

	var out []DomainStat
	for _, line := range lines {
		parts := strings.Split(line, "|")
		if len(parts) < 2 {
			continue
		}
		hostKey := parts[0]
		count := 0
		fmt.Sscanf(parts[1], "%d", &count)
		lastAccess := ""
		if len(parts) >= 3 {
			lastAccess = chromeEpochToRFC3339(parts[2])
		}
		out = append(out, DomainStat{
			HostKey:       hostKey,
			Count:         count,
			LastAccessUTC: lastAccess,
		})
	}
	return out, nil
}

// inspectLoginDB queries the Login Data DB for (origin_url, date_last_used).
// NEVER reads password_value or username_value.
func (c Config) inspectLoginDB(dbPath string) ([]OriginStat, error) {
	tmp, err := copyDBToTemp(dbPath, c.inspectTempPattern())
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)

	const q = `SELECT origin_url, date_last_used FROM logins ORDER BY date_last_used DESC LIMIT 200;`
	lines, err := sqliteQueryFn(tmp, q)
	if err != nil {
		return nil, err
	}

	var out []OriginStat
	for _, line := range lines {
		parts := strings.Split(line, "|")
		if len(parts) < 1 {
			continue
		}
		originURL := parts[0]
		dateLastUsed := ""
		if len(parts) >= 2 {
			dateLastUsed = chromeEpochToRFC3339(parts[1])
		}
		out = append(out, OriginStat{
			OriginURL:    originURL,
			DateLastUsed: dateLastUsed,
		})
	}
	return out, nil
}

// closeCopy closes the finished copy; a variable so that a test can make the close fail.
var closeCopy = func(f *os.File) error { return f.Close() }

// copyDBToTemp copies a SQLite DB file to a temp file (for -readonly access
// without locking the original). Returns the temp path; caller must remove.
func copyDBToTemp(src, pattern string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("copy db: open %s: %w", src, err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("copy db: create temp: %w", err)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", fmt.Errorf("copy db: copy: %w", err)
	}
	if err := closeCopy(tmp); err != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("copy db: close: %w", err)
	}
	return tmp.Name(), nil
}

// inspectTempPattern is the temp-file pattern for the database copy.
func (c Config) inspectTempPattern() string {
	if c.Names.InspectTempPattern != "" {
		return c.Names.InspectTempPattern
	}
	return "hats-inspect-*.db"
}
