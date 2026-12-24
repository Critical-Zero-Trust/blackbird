package browser

// reap.go — throwaway reaper. Closes the "throwaway data sits on disk between
// the prior session and the next browser launch" gap by proactively purging
// idle throwaway profile dirs:
//   - at login / after a reboot (LaunchAgent RunAtLoad) → nothing is running yet, so
//     every throwaway profile is wiped before it can be reopened;
//   - periodically (StartInterval) → a throwaway profile is purged within one interval
//     of its Chrome being closed (wipe-on-close).
//
// SAFETY: a throwaway dir is purged ONLY when (a) it is safeToPurge (under the managed
// legacy profile folder, Names.LegacyFolder — the same guard launch uses) AND (b) no running Chrome holds it
// as a --user-data-dir. Durable groups are NEVER touched. If liveness can't be
// determined, the profile is treated as in-use (NOT purged) — we never wipe an active
// session.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ReapThrowaway purges every throwaway browser_group profile dir that is safe to purge
// and not currently in use. Returns the dirs purged (in configuration order). inUse may be
// nil (defaults to a `ps`-based check); it is injectable for tests. d.Log is nil-safe.
func ReapThrowaway(cfg Config, d Deps, inUse func(string) bool) []string {
	log := safeLogger(d.Log)
	var heldFn func(string) (bool, string)
	if inUse != nil {
		heldFn = func(dir string) (bool, string) { return inUse(dir), heldRunning }
	} else {
		heldFn = profileHeld
		inUse = func(dir string) bool { held, _ := profileHeld(dir); return held }
	}
	var purged []string
	for _, g := range cfg.Hats {
		if g.Durability != "throwaway" {
			continue // durable groups are persistent by design — never reaped
		}
		dir := expandHome(g.ProfileDir)
		if dir == "" {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			continue // absent → nothing to reap (not an error)
		}
		if root := cfg.guardRoot(g); root != "" {
			// Managed root: identity containment + ownership marker, via purgeManaged.
			if inUse(dir) {
				log.Info(cfg.event("reap.skip_in_use"), map[string]any{"group": g.Name})
				continue
			}
			removed, err := purgeManagedLog(dir, root, g.Name, cfg.owner(false), logSweep(cfg, log), heldFn)
			if err != nil {
				if errors.Is(err, errHeldAfterRename) {
					log.Warn(cfg.event("reap.skip_held_after_rename"), map[string]any{"group": g.Name, "detail": err.Error()})
					continue
				}
				log.Warn(cfg.event("reap.skip_unsafe"), map[string]any{
					"group": g.Name, "profile_dir": dir, "detail": err.Error(),
				})
				continue
			}
			if removed {
				purged = append(purged, dir)
				log.Info(cfg.event("reap.purged"), map[string]any{
					"group": g.Name, "profile_dir": dir,
				})
			}
			continue
		}
		// Hard guard: never RemoveAll anything outside the managed-profile tree.
		if !safeToPurgeFolder(dir, cfg.Names.LegacyFolder) {
			log.Warn(cfg.event("reap.skip_unsafe"), map[string]any{
				"group": g.Name, "profile_dir": dir,
			})
			continue
		}
		// Never wipe a live session.
		if inUse(dir) {
			log.Info(cfg.event("reap.skip_in_use"), map[string]any{"group": g.Name})
			continue
		}
		if err := removeLegacyProfile(dir, func() error {
			if !safeToPurgeFolder(dir, cfg.Names.LegacyFolder) {
				return fmt.Errorf("profile_dir %q is no longer a safe purge target", dir)
			}
			return nil
		}, heldFn); err != nil {
			if errors.Is(err, errHeldAfterRename) {
				log.Warn(cfg.event("reap.skip_held_after_rename"), map[string]any{"group": g.Name, "detail": err.Error()})
				continue
			}
			log.Error(cfg.event("reap.error"), map[string]any{
				"group": g.Name, "detail": err.Error(),
			})
			continue
		}
		purged = append(purged, dir)
		log.Info(cfg.event("reap.purged"), map[string]any{
			"group": g.Name, "profile_dir": dir,
		})
	}
	return purged
}

// psExec runs the process listing, by full path. A package-level var so a test can
// replace the raw output (see checkedTable for what counts as a usable table).
var psExec = func() (string, error) {
	out, err := exec.Command("/bin/ps", "awwx", "-o", "command=").Output()
	return string(out), err
}

// checkedTable turns the raw listing into a table or "cannot tell": a failed call, a
// listing with no line, and a listing that does not show this process with its
// arguments (program names only, or another format) are all errors, so that nothing is
// deleted on a table that proves nothing. The own-process check applies when every
// argument is printable ASCII (ps escapes the rest).
func checkedTable(out string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "", errors.New("the process table is empty")
	}
	self := strings.Join(os.Args, " ")
	plain := true
	for i := 0; i < len(self); i++ {
		if self[i] < 0x20 || self[i] > 0x7e {
			plain = false
		}
	}
	if plain && !strings.Contains(out, self) {
		return "", errors.New("the process table does not show this process with its arguments")
	}
	return out, nil
}

// psCommandLines returns the process table's command lines. A package-level var so
// a test can supply a table without running ps.
var psCommandLines = func() (string, error) {
	out, err := psExec()
	return checkedTable(out, err)
}

// SetProcessTable replaces the process table for tests of other packages and returns
// the function that restores it. Never called by the product.
func SetProcessTable(f func() (string, error)) (restore func()) {
	old := psCommandLines
	psCommandLines = f
	return func() { psCommandLines = old }
}

// profileInUse is the process-table TEXT rule alone (see profileTextHeld): kept for
// callers and pins that want only that signal. Every deletion and emptying path
// calls profileHeld (held.go), which adds the other signals.
// It reports whether a running Chrome process holds dir as its
// --user-data-dir. The match is text, literal (the path's spaces and special
// characters are not a pattern), case-insensitive (the volume may be), and judged
// by profileTextHeld: a longer folder name that starts with dir does not count.
// Fail-SAFE: on any error reading the process table, returns true (assume in-use)
// so we never wipe an active session.
func profileInUse(dir string) bool {
	out, err := psCommandLines()
	if err != nil {
		return true
	}
	return profileTextHeld(out, dir)
}

// profileHeldByAlias is profileHeldByAliasOf for the folder dir names now.
func profileHeldByAlias(dir string) bool {
	want, err := os.Stat(dir)
	if err != nil {
		return false
	}
	return profileHeldByAliasOf(want)
}

// profileHeldByAliasOf reports whether a running process holds the folder want (the
// pinned folder, not a name that can be swapped) under any spelling: see aliasHeldIn.
// Fail-SAFE on a process table error.
func profileHeldByAliasOf(want os.FileInfo) bool {
	out, err := psCommandLines()
	if err != nil {
		return true
	}
	return aliasHeldIn(out, want)
}

// aliasHeldIn reports whether the process table text out holds the folder want under
// any spelling: each absolute --user-data-dir value is compared with want by
// os.SameFile. Where the value ends is ambiguous (the path may hold spaces, and a URL
// or another argument may follow without a "--"), so every prefix of the rest of the
// line that ends at a space, and the whole rest, is tried: a prefix that names the
// folder is a match (fail closed). A value that is not absolute is not resolved, since
// it would resolve against this process's folder, not the other process's.
func aliasHeldIn(out string, want os.FileInfo) bool {
	same := func(val string) bool {
		val = strings.TrimSpace(strings.Trim(strings.TrimSpace(val), `"'`))
		if !filepath.IsAbs(val) {
			return false
		}
		fi, err := os.Stat(val)
		return err == nil && os.SameFile(fi, want)
	}
	for _, line := range strings.Split(out, "\n") {
		rest := line
		for {
			i := strings.Index(rest, userDataFlag)
			if i < 0 {
				break
			}
			rest = rest[i+len(userDataFlag):]
			if len(rest) > maxFlagTail {
				return true // too long to judge
			}
			for j := 0; j < len(rest); j++ {
				if rest[j] == ' ' && same(rest[:j]) {
					return true
				}
			}
			if same(rest) {
				return true
			}
		}
	}
	return false
}
