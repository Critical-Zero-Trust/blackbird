package hats

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// cmdSetup is what install.sh runs at its end.
//
// On a Mac with no configuration it prepares the complete file, start page included,
// creates it in one step, applies it and proves the result. If a configuration file is
// there, whatever it holds, setup never writes: it runs the checks, names the one command
// that is missing, and exits with prove's code. Setup does not try to tell an interrupted
// setup from a finished one; the file is complete from its first byte, so there is nothing
// to continue.
//
// Exit codes: 0 everything set up and every check passed, 1 a step or a check failed,
// 2 a usage error. install.sh reads only zero and not zero.
func (a *app) cmdSetup(args []string, stdout, stderr io.Writer) int {
	var startPage string
	var yes bool
	path, pos, ok := a.parse("setup", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&startPage, "start-page", "", "")
		fs.BoolVar(&yes, "yes", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats setup: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if startPage != "" && startPage != hatsconfig.StartPageHats && startPage != hatsconfig.StartPageBrowser {
		fmt.Fprintf(stderr, "blackbird hats setup: --start-page must be hats or browser\n\n%s", usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats setup: refusing to run as root: it would create folders and files in your home as root. Run it as your own user\n")
		return 1
	}

	switch _, err := os.Lstat(path); {
	case err == nil:
		if _, serr := os.Stat(path); serr != nil {
			fmt.Fprintf(stderr, "blackbird hats setup: %s is a link to nothing; fix or remove it, then run setup again. Nothing was changed\n", path)
			return 1
		}
		return a.setupExisting(path, startPage, stdout, stderr)
	case errors.Is(err, os.ErrNotExist):
		return a.setupFresh(path, startPage, yes, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "blackbird hats setup: cannot look at %s: %v; nothing was changed\n", path, err)
		return 1
	}
}

// applyFixesAFailedCheck says whether a failed check is one that apply repairs: the
// root, a hat's folder or marker. An install record that does not list folders apply did
// not make is not one (apply never claims a folder it did not make), nor is a record of
// another installation.
func applyFixesAFailedCheck(checks []proveCheck) bool {
	for _, c := range checks {
		if c.ok() || c.neutral {
			continue
		}
		switch c.name {
		case "root-folder", "hat-folders", "hat-markers":
			return true
		case "root-marker":
			if c.kind != kindRootRefused {
				return true
			}
		}
	}
	return false
}

// onlyUnrecorded says whether every check that is not a pass is the completeness half of
// install-record: folders that verify as this installation's but are not in the record.
func onlyUnrecorded(checks []proveCheck) (list []string, ok bool) {
	for _, c := range checks {
		if c.ok() || c.neutral {
			continue
		}
		if c.name == "install-record" && c.kind == kindUnrecorded {
			list = c.list
			continue
		}
		return nil, false
	}
	return list, len(list) > 0
}

// prog is the name of this program for a printed command: the short name when the folder
// it is in is on PATH, else its full path (a shell opened before the install may not
// find the short one).
func (a *app) prog() string {
	if a.progFn != nil {
		return a.progFn()
	}
	return programName(os.Executable, exec.LookPath)
}

// programName decides the name from the running program's path and a PATH lookup.
func programName(executable func() (string, error), lookPath func(string) (string, error)) string {
	exe, err := executable()
	if err != nil {
		return "blackbird"
	}
	base := filepath.Base(exe)
	if found, lerr := lookPath(base); lerr == nil {
		if x, e1 := os.Stat(found); e1 == nil {
			if y, e2 := os.Stat(exe); e2 == nil && os.SameFile(x, y) {
				return base
			}
		}
	}
	return shellQuote(exe)
}

// cmdLine is a printed command: the program, `hats`, the words, and --config when the
// configuration is not the default one.
func (a *app) cmdLine(path, words string) string {
	return a.prog() + " hats " + words + a.cfgArg(path)
}

// cfgArgWords says, after "run setup again", which configuration to use when it is not the default.
func (a *app) cfgArgWords(path string) string {
	if c := a.cfgArg(path); c != "" {
		return " with" + c
	}
	return ""
}

// setupExisting writes nothing. It runs the checks, says what they found, names the one
// command that helps (never one that cannot change the result), and exits with prove's
// code, except that a record that merely does not list folders that were there before it
// leaves the hats working: that exits 0 and says what uninstall will leave.
func (a *app) setupExisting(path, startPage string, stdout, stderr io.Writer) int {
	f, home, ok := a.load("setup", path, stderr)
	if !ok {
		fmt.Fprintf(stderr, "blackbird hats setup: nothing was changed; fix the file (%s shows what is wrong), or move it away and run setup again\n", a.cmdLine(path, "plan"))
		return 1
	}
	fmt.Fprintf(stdout, "setup: a configuration exists at %s, so setup changes nothing. The checks follow.\n", path)
	checks, rc := a.proveReport(path, home, stdout)
	rp := hatsconfig.InstallRecordPath(path)
	var todo []string
	for _, c := range checks {
		if c.name == "root-marker" && c.kind == kindRootRefused {
			todo = append(todo, "the profiles folder "+f.RootDir(home)+" is not this installation's, and apply refuses it too (the reason is in the check above). Set profiles_root in "+path+" to a folder of your own, or, if that folder is not in use by anything, move it away (mv "+shellQuote(f.RootDir(home))+" "+shellQuote(freeAside(f.RootDir(home), ".old"))+"); then run "+a.cmdLine(path, "apply"))
		}
	}
	switch _, err := hatsconfig.LoadInstallRecord(rp); {
	case err == nil:
		// The record is written before the folders, so a failed apply leaves a record
		// and missing folders: the checks say which of them apply repairs.
		foreign := false
		for _, c := range checks {
			if c.name == "install-record" && c.kind == kindForeignRecord {
				foreign = true
			}
		}
		if rc != 0 && !foreign && applyFixesAFailedCheck(checks) {
			todo = append(todo, a.cmdLine(path, "apply")+"   (creates the folders or markers the checks above report as missing)")
		}
		for _, c := range checks {
			if c.name == "install-record" && c.kind == kindForeignRecord {
				aside := freeAside(rp, ".old")
				if rec, rerr := hatsconfig.LoadInstallRecord(rp); rerr == nil && rec.InstallationID == f.InstallationID {
					todo = append(todo, "the profiles_root in the configuration is now "+f.RootDir(home)+", but the install record "+rp+" lists "+rec.ProfilesRoot+". Either set profiles_root back to "+rec.ProfilesRoot+", or, if the hats were meant to move, move the record aside (mv "+shellQuote(rp)+" "+shellQuote(aside)+") and run: "+a.cmdLine(path, "apply")+"   (the folders at "+rec.ProfilesRoot+" stay where they are; uninstall will not know them)")
				} else {
					todo = append(todo, "the install record "+rp+" belongs to another installation. Either put back the configuration it was made for, or, if you do not need that installation, move the record aside (mv "+shellQuote(rp)+" "+shellQuote(aside)+") and run: "+a.cmdLine(path, "apply")+"   (apply says if the profiles folder belongs to that other installation too)")
				}
			}
		}
	case errors.Is(err, os.ErrNotExist):
		refused := false
		for _, c := range checks {
			refused = refused || (c.name == "root-marker" && c.kind == kindRootRefused)
		}
		if !refused { // apply refuses that folder; the way out is named below
			todo = append(todo, a.cmdLine(path, "apply")+"   (creates the folders and the install record; setup cannot tell a first run from one after uninstall, so it does not run it)")
		}
	default:
		todo = append(todo, a.cmdLine(path, "doctor")+"   (the install record "+rp+" is damaged: "+oneLine(errText(err))+"; apply refuses to run over it. If you did not change it yourself, move it aside: mv "+shellQuote(rp)+" "+shellQuote(freeAside(rp, ".damaged"))+", then run "+a.cmdLine(path, "apply")+")")
	}
	if startPage != "" && startPage != f.EffectiveStartPage() {
		todo = append(todo, a.cmdLine(path, "start-page "+startPage)+"   (the start page is "+f.EffectiveStartPage()+", not "+startPage+" as you asked)")
	}
	if list, only := onlyUnrecorded(checks); only && len(todo) == 0 {
		fmt.Fprint(stdout, "setup: the hats work. The install record does not list folders that are this installation's, because they were there before the record was made. uninstall will leave them for you to remove yourself:\n")
		for _, l := range list {
			fmt.Fprintf(stdout, "  %s\n", l)
		}
		return 0
	}
	if len(todo) > 0 {
		fmt.Fprint(stdout, "setup: what is missing:\n")
		for _, t := range todo {
			fmt.Fprintf(stdout, "  %s\n", t)
		}
	}
	return rc
}

func (a *app) setupFresh(path, startPage string, yes bool, stdout, stderr io.Writer) int {
	home, err := a.home()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats setup: cannot determine the home directory: %v\n", err)
		return 1
	}
	// Find the state first and write nothing until it is clear.
	recPath := hatsconfig.InstallRecordPath(path)
	if rec, rerr := hatsconfig.LoadInstallRecord(recPath); rerr == nil || !errors.Is(rerr, os.ErrNotExist) {
		// Name everything of the earlier installation that is in the way, so that one pass
		// of the steps succeeds. The folder is the one the record lists, not the default.
		inWay := []string{recPath}
		if rerr == nil && rec.ProfilesRoot != "" {
			if _, serr := os.Lstat(rec.ProfilesRoot); serr == nil {
				// Only a folder whose marker carries the record's id is named: another
				// installation's folder is never asked to be moved.
				if _, cerr := browser.CheckManagedRoot(rec.ProfilesRoot, browser.Owner{ID: rec.InstallationID}); cerr == nil {
					inWay = append(inWay, rec.ProfilesRoot)
				}
			}
		}
		if dr := hatsconfig.ExpandRoot(starterRoot(hatsconfig.Starter("0")), home); rerr == nil && dr != rec.ProfilesRoot {
			// The default folder is named only when its marker carries the record's id.
			if _, serr := os.Lstat(dr); serr == nil {
				if _, cerr := browser.CheckManagedRoot(dr, browser.Owner{ID: rec.InstallationID}); cerr == nil {
					inWay = append(inWay, dr)
				}
			}
		}
		var mv []string
		for _, p := range inWay {
			mv = append(mv, "mv "+shellQuote(p)+" "+shellQuote(freeAside(p, ".old")))
		}
		what := "an install record from an earlier installation is beside it"
		keep := ""
		if rerr == nil {
			what += " (installation_id " + rec.InstallationID + ")"
			keep = "To keep using them, put your old configuration back at " + path + " (it must carry that installation_id) and run: " + a.cmdLine(path, "prove") + ". "
		} else {
			what = "the install record beside it cannot be read (" + oneLine(errText(rerr)) + ")"
		}
		fmt.Fprintf(stderr, "blackbird hats setup: there is no configuration at %s, but %s. In the way of a new installation: %s. Nothing was written. %sTo start over, move them aside (%s) and run setup again%s.\n", path, what, strings.Join(inWay, " and "), keep, strings.Join(mv, "; "), a.cfgArgWords(path))
		return 1
	}
	id, err := browser.NewInstallationID()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats setup: cannot generate an installation id: %v\n", err)
		return 1
	}
	text := hatsconfig.Starter(id)
	root := hatsconfig.ExpandRoot(starterRoot(text), home)
	if _, cerr := browser.CheckManagedRoot(root, browser.Owner{ID: id}); cerr != nil {
		fmt.Fprintf(stderr, "blackbird hats setup: the profiles folder %s is already there and cannot be used by a new installation: %s. Nothing was written. If that folder is not in use any more, move it away (mv %s %s) and run setup again. If it belongs to an installation you still use, leave it: run %s, set profiles_root in the new file to another folder, then run %s\n", root, oneLine(cerr.Error()), shellQuote(root), shellQuote(freeAside(root, ".old")), a.cmdLine(path, "init"), a.cmdLine(path, "apply"))
		return 1
	}

	choice := startPage
	if choice == "" && !yes && a.isTerminal != nil && a.isTerminal() {
		choice = a.askStartPage(stdout)
	}
	if choice == "" {
		choice = hatsconfig.StartPageBrowser
	}
	if choice == hatsconfig.StartPageHats {
		text = strings.Replace(text, "default_hat: everyday\n", "default_hat: everyday\n\n# start_page: what a durable hat opens on: browser (Chrome's own page) or hats (the hats page).\nstart_page: hats\n", 1)
	}
	if err := writeNewAtomic(path, text); err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintf(stderr, "blackbird hats setup: %s appeared while setup ran; not overwriting it. Run setup again\n", path)
		} else {
			fmt.Fprintf(stderr, "blackbird hats setup: %v\n", err)
		}
		return 1
	}
	fmt.Fprintf(stdout, "setup: wrote the starter configuration %s\n", path)

	// apply writes nothing outside the profiles root and the configuration folder, so
	// on a first run the folder the root lives in is made here: at most the two levels of
	// the default place (blackbird/hats), one at a time, owner only, and only on top of a
	// folder that exists.
	makeRootParents(root)
	if rc := a.cmdApply([]string{"--config", path}, stdout, stderr); rc != 0 {
		fmt.Fprintf(stderr, "blackbird hats setup: the configuration is written but apply did not finish. Setup will not run again over it: read the message above, fix it, then run: %s\n", a.cmdLine(path, "apply"))
		return 1
	}
	fmt.Fprintf(stdout, "setup: durable hats start on %s\n", map[string]string{hatsconfig.StartPageHats: "the hats page", hatsconfig.StartPageBrowser: "Chrome's own page"}[choice])
	rc := a.cmdProve([]string{"--config", path}, stdout, stderr)
	if rc != 0 {
		fmt.Fprintf(stdout, "setup: some checks did not pass. `%s` explains them\n", a.cmdLine(path, "doctor"))
		return rc
	}
	fmt.Fprintf(stdout, "setup is done. Open a hat: %s; manage them in the browser: %s\n", a.cmdLine(path, "launch"), a.cmdLine(path, "home"))
	return 0
}

// starterRoot reads profiles_root out of the starter text.
func starterRoot(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, "profiles_root:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// writeNewAtomic creates path with content in one step: the bytes go to a temporary file
// in the same folder, which is then linked to path (a link fails if path exists, so
// nothing is overwritten) and removed. A reader never sees a half-written file.
func writeNewAtomic(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".new-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(name, path)
}

// askStartPage asks, on a terminal, where durable hats should start. Anything that is
// not a clear yes means Chrome's own page, which is the default.
func (a *app) askStartPage(stdout io.Writer) string {
	r := bufio.NewReader(a.stdin)
	for try := 0; try < 3; try++ {
		fmt.Fprint(stdout, "When you open a durable hat, should it start on the hats page, where you can open your other hats and change them, instead of Chrome's own page? [y/N] ")
		line, err := r.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes", "hats":
			return hatsconfig.StartPageHats
		case "", "n", "no", "browser":
			return hatsconfig.StartPageBrowser
		}
		if err != nil {
			break
		}
		fmt.Fprint(stdout, "Please answer y or n.\n")
	}
	return hatsconfig.StartPageBrowser
}

// freeAside returns p+suffix, or p+suffix.2, .3, ... for the first name that does not
// exist, so that a mv printed for the user never replaces an older file.
func freeAside(p, suffix string) string {
	cand := p + suffix
	for i := 2; i < 1000; i++ {
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
		cand = p + suffix + "." + strconv.Itoa(i)
	}
	return cand
}

// makeRootParents makes the folders the profiles root lives in: at most two missing levels,
// one at a time, owner only, and only on top of a folder that exists. With three or more
// missing levels, or a parent it cannot look at, it makes nothing.
func makeRootParents(root string) {
	var missing []string
	d := filepath.Dir(root)
	for len(missing) <= 2 {
		if _, serr := os.Lstat(d); serr == nil {
			break
		} else if !errors.Is(serr, os.ErrNotExist) {
			missing = nil
			break
		}
		missing = append(missing, d)
		d = filepath.Dir(d)
	}
	if len(missing) <= 2 {
		for i := len(missing) - 1; i >= 0; i-- {
			if os.Mkdir(missing[i], 0o700) != nil {
				break
			}
		}
	}
}
