package hats

// remove.go — `blackbird hats remove <hat>`: delete the profile
// data of one hat, and nothing else (for a throwaway hat, what its last session left until
// the next launch empties it). The deletion is browser.RemoveHatData,
// which refuses before touching anything and deletes only by the identity it checked.
// This file adds what belongs to the command: root refusal, the confirmation, the
// install record, and the output. The hat's entry in the configuration is not edited.

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

func (a *app) cmdRemove(args []string, stdout, stderr io.Writer) int {
	var dry, yes bool
	path, pos, ok := a.parse("remove", args, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&dry, "dry-run", false, "")
		fs.BoolVar(&yes, "yes", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintf(stderr, "blackbird hats remove: expected exactly one hat name, got %d\n\n%s", len(pos), usageText)
		return 2
	}
	name := pos[0]
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats remove: refusing to run as root: it would delete folders in your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	f, home, ok := a.load("remove", path, stderr)
	if !ok {
		return 1
	}
	cfg := f.ToBrowserConfig(home)
	hat, found := cfg.Hat(name)
	if !found {
		fmt.Fprintf(stderr, "blackbird hats remove: unknown hat %q; configured hats: %s\n", name, strings.Join(hatNames(f), ", "))
		return 1
	}
	throwaway := hat.Durability == hatsconfig.ClassThrowaway
	root := f.RootDir(home)
	recPath := hatsconfig.InstallRecordPath(path)
	// First every check, changing nothing (a dry run of the real thing).
	opt := a.removeOpts
	checkOpt := opt
	checkOpt.AfterCheck = nil
	res, err := browser.RemoveHatData(cfg, name, true, browser.Deps{}, checkOpt)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats remove: %v; nothing was removed\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "configuration: %s\nprofiles root: %s\n", path, root)
	if res.Absent {
		fmt.Fprintf(stdout, "nothing to do: hat %q has no profile folder (%s)\n", name, f.ProfileDir(name, home))
		return 0
	}
	if res.Empty && len(res.Tombstones) == 0 {
		fmt.Fprintf(stdout, "nothing to remove: the folder of throwaway hat %q holds only its ownership marker (%s)\n", name, res.Dir)
		return 0
	}
	what := "the profile data of hat"
	interrupted := "an interrupted removal"
	if throwaway {
		what = "the data the last session left in throwaway hat"
		interrupted = "an interrupted removal or launch"
	}
	if dry {
		fmt.Fprintf(stdout, "dry run: nothing removed or written; a real run would remove %s %q:\n", what, name)
		if !res.FolderAbsent && !res.Empty {
			fmt.Fprintf(stdout, "  %s\n  %s\n", res.Dir, res.Marker)
		}
		for _, t := range res.Tombstones {
			fmt.Fprintf(stdout, "  leftover of %s: %s\n", interrupted, filepath.Join(root, t))
		}
		fmt.Fprintf(stdout, "install record %s: not written (dry run)\nthe hat's entry in %s is not edited by remove\n", recPath, path)
		return 0
	}
	if !yes {
		if a.isTerminal == nil || !a.isTerminal() {
			fmt.Fprint(stderr, "blackbird hats remove: this is not a terminal and --yes was not given; nothing was removed. Run it from a terminal, or add --yes\n")
			return 1
		}
		where := res.Dir
		if res.FolderAbsent || res.Empty {
			var ts []string
			for _, t := range res.Tombstones {
				ts = append(ts, filepath.Join(root, t))
			}
			where = strings.Join(ts, ", ") + " (left by " + interrupted + ")"
		}
		kind := "hat"
		if throwaway {
			kind = "throwaway hat"
		}
		fmt.Fprintf(stdout, "this deletes ALL profile data of %s %q (cookies, logins, history, bookmarks, extensions) in %s and cannot be undone.\ntype the hat name to confirm: ", kind, name, where)
		line, _ := bufio.NewReader(a.stdin).ReadString('\n')
		if strings.TrimSpace(line) != name {
			fmt.Fprint(stderr, "\nblackbird hats remove: the typed name does not match; nothing was removed\n")
			return 1
		}
	}
	// From here the folder is deleted and the record is changed to match, under the record
	// lock (taken after the question, so that nobody holds it while a person types).
	unlock, lerr0 := hatsconfig.LockInstallRecord(recPath)
	if lerr0 != nil {
		fmt.Fprintf(stderr, "blackbird hats remove: %v; nothing was removed\n", lerr0)
		return 1
	}
	defer unlock()
	// What the person was shown, and what was checked before the wait, may be old: read
	// the configuration again, and delete only if it still says what was shown.
	f2, home2, ok2 := a.load("remove", path, stderr)
	if !ok2 {
		fmt.Fprint(stderr, "blackbird hats remove: nothing was removed\n")
		return 1
	}
	if r2 := f2.RootDir(home2); r2 != root {
		fmt.Fprintf(stderr, "blackbird hats remove: the configuration changed while this command waited: profiles_root was %s and is now %s; nothing was removed. Run it again\n", root, r2)
		return 1
	}
	cfg2 := f2.ToBrowserConfig(home2)
	hat2, found2 := cfg2.Hat(name)
	if !found2 {
		fmt.Fprintf(stderr, "blackbird hats remove: the configuration changed while this command waited: hat %q is no longer in it; nothing was removed\n", name)
		return 1
	}
	if hat2.Durability != hat.Durability {
		fmt.Fprintf(stderr, "blackbird hats remove: the configuration changed while this command waited: hat %q is no longer a %s hat; nothing was removed\n", name, hat.Durability)
		return 1
	}
	f, cfg = f2, cfg2
	// Look again under the lock: another remove may have finished the work meanwhile.
	chk, cerr := browser.RemoveHatData(cfg, name, true, browser.Deps{}, checkOpt)
	if cerr != nil {
		fmt.Fprintf(stderr, "blackbird hats remove: %v; nothing was removed\n", cerr)
		return 1
	}
	if chk.Absent {
		fmt.Fprintf(stderr, "blackbird hats remove: hat %q has no profile folder any more (another command removed it); nothing was removed by this command\n", name)
		return 1
	}
	if chk.Empty && len(chk.Tombstones) == 0 {
		fmt.Fprintf(stderr, "blackbird hats remove: the folder of throwaway hat %q holds only its ownership marker now (another command emptied it); nothing was removed by this command\n", name)
		return 1
	}
	res, err = browser.RemoveHatData(cfg, name, false, browser.Deps{}, opt)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats remove: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "removed %s %q:\n", what, name)
	if !res.FolderAbsent && !res.Empty {
		fmt.Fprintf(stdout, "  %s\n  %s\n", res.Dir, res.Marker)
	}
	for _, t := range res.Tombstones {
		fmt.Fprintf(stdout, "  leftover of %s: %s\n", interrupted, filepath.Join(root, t))
	}
	exit := 0
	rec, lerr := hatsconfig.LoadInstallRecord(recPath)
	switch {
	case res.Empty:
		fmt.Fprintf(stdout, "install record %s: unchanged (the hat's folder and marker are kept)\n", recPath)
	case errors.Is(lerr, os.ErrNotExist):
		fmt.Fprintf(stdout, "install record %s: none, nothing to update\n", recPath)
	case lerr != nil:
		fmt.Fprintf(stderr, "blackbird hats remove: the data was removed but the install record %s cannot be read: %v\n", recPath, lerr)
		exit = 1
	default:
		listed := 0
		for _, p := range append(append([]string{}, rec.Folders...), rec.Markers...) {
			if p == res.Dir || p == res.Marker {
				listed++
			}
		}
		if listed == 0 {
			fmt.Fprintf(stdout, "install record %s: unchanged (it does not list this hat's folder)\n", recPath)
			break
		}
		j := &dropJournal{path: recPath, f: f, root: root, hook: a.beforeDrop}
		if derr := j.Drop(res.Dir, res.Marker); derr != nil {
			fmt.Fprintf(stderr, "blackbird hats remove: the data was removed but the install record %s could not be updated: %v\n", recPath, derr)
			exit = 1
		} else {
			fmt.Fprintf(stdout, "install record %s: updated (this hat's folder and marker dropped)\n", recPath)
		}
	}
	fmt.Fprintf(stdout, "the hat's entry in %s was not edited: the next `%s` starts with an empty profile\n", path, a.cmdLine(path, "launch "+name))
	return exit
}
