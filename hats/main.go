// Package hats is the code behind `blackbird hats <command>`: it manages separate browser profiles ("hats"),
// keeps their configuration and install record, launches the browser into one of them, and checks the result.
// The commands and their options are listed in the usage text, which `blackbird hats` prints when it is given no command.
package hats

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

const version = "0.2.0"

const usageText = `usage: blackbird hats <command> [options]

commands:
  init     [--config PATH]                     write a starter configuration file (never overwrites)
  setup    [--start-page VALUE] [--yes] [--config PATH]
                                               first-time setup: on a Mac with no
                                               configuration, write the starter file, apply it, ask
                                               whether durable hats should start on the hats page
                                               (VALUE hats or browser answers for you; without a
                                               terminal the answer is browser) and prove the result.
                                               With a configuration of yours it changes nothing and
                                               runs the checks and names the command that is
                                               missing; it does not finish an interrupted setup
  plan     [--config PATH]                     show what is configured and what launch would do (read-only)
  status   [--config PATH]                     show configuration validity, profiles and browser (read-only)
  launch   [HAT] [--url URL] [--config PATH] [--adopt-legacy-markers]
                                               open the browser in a hat (default hat if none named);
                                               --adopt-legacy-markers accepts version 1 ownership markers
                                               (written before installation ids) as this installation's
                                               and rewrites them
  home     [HAT] [--config PATH]               start the hats page and open it in a durable hat (the one
                                               named, else the default hat if durable, else the first
                                               durable hat): one big button per hat, and a Configuration view to
                                               add a hat or change a label, color, the default hat and
                                               the start page. It listens on this Mac only and contacts nothing.
                                               It stops 15 minutes after its last page tab is closed (an open tab
                                               counts as use), after 12 hours at the latest, or after 2 minutes
                                               if the browser never opened it.
                                               A throwaway hat is refused; run again for another page
  add      NAME --class CLASS [--label L] [--color C] [--default] [--config PATH]
                                               add a hat (CLASS durable or throwaway; the color as R,G,B or
                                               #RRGGBB). --default makes it the default hat. If apply was
                                               run before, its folder and marker are made too, so the hat
                                               can be opened at once
  edit     NAME [--label L] [--color C] [--default] [--config PATH]
                                               change a hat's label or color, or make it the default hat;
                                               its name and class cannot be changed here
  start-page [VALUE] [--config PATH]           show the start page, or set it to hats or browser: with hats
                                               a durable hat opened without --url opens the hats page; if
                                               the page cannot start the hat opens on Chrome's own page; each such launch
                                               starts a page of its own, a hat opened from the page does not
  apply    [--config PATH] [--dry-run]         create the profiles root, one folder per hat and their ownership
                                               markers, and record what it created (never as root; never
                                               deletes or moves anything; run again changes nothing)
  uninstall [--config PATH] [--dry-run]        remove what apply created and recorded, after checking each entry
                                               again: only this installation's markers, and folders holding
                                               nothing else; profile data and the machine-wide policy are never
                                               touched (never as root; run again changes nothing)
  remove   <HAT> [--config PATH] [--yes] [--dry-run]
                                               delete the profile data of one hat (its folder and marker), after
                                               checking it again: this installation's marker, no running
                                               browser; asks you to type the hat name unless --yes (and refuses
                                               without a terminal and without --yes); never as root. The hat's
                                               entry in the configuration is NOT edited: the next launch of that
                                               hat starts empty. For a throwaway hat it deletes the data its
                                               last session left, which otherwise stays until the hat is opened
                                               again (a folder holding only its marker has nothing to remove)
  prove    [--config PATH]                     check, read-only, that the installed state matches the
                                               configuration: one line per check (pass, FAIL or not checked);
                                               exit 1 if any check fails or could not be made (the policy check, which has no meaning off macOS, is not counted there). It resolves links
                                               above the profiles root and at the configuration path as launch
                                               does, and says where they lead; a link inside the installation
                                               is a finding
  doctor   [--config PATH]                     explain, read-only, what hats finds: the checks prove makes, then the hats
                                               page and editing (running pages, left-over opener folders, files of an
                                               interrupted edit), then what it
                                               can see that is not this installation's (a policy file, launch agents
                                               and markers of other owners: counted or described, never changed).
                                               Unlike prove, which answers only whether this installation matches its
                                               configuration, doctor also lists those other things, and they never
                                               change its exit code, which is prove's over this installation's own
                                               checks, except that a policy file that is a readable regular file and
                                               unmarked or marked by another owner does not make it 1
  policy install [--config PATH] [--dry-run]   write the machine-wide Chrome policy file, marked as this
                                               installation's (root only; refuses a file with no marker
                                               or another owner's marker)
  policy remove  [--config PATH]               remove that file, only if this installation's marker is in it
                                               (root only)
  update                                       update the program from the latest GitHub release,
                                               when ./install.sh installed it: runs the update script
                                               that install.sh put next to the program (blackbird-update.sh),
                                               which contacts GitHub; this program does not. The release must
                                               be marked immutable by GitHub and its archive must match
                                               GitHub's SHA-256 digest; the update runs the release's
                                               install.sh, keeps the old program as blackbird.previous, runs
                                               prove, and puts the old program back if prove fails. A Homebrew
                                               install is told to use brew upgrade; a program built by hand
                                               is told how to update by hand (never as root)
  version                                      print the version

exit codes: 0 ok, 1 runtime failure, 2 usage error
`

// notAvailable lists what this version does not do.
var notAvailable = []string{
	"removal of profile data by any command but `blackbird hats remove` (one hat, on request); `blackbird hats uninstall` never removes profile data, and throwaway profiles are removed at launch",
	"machine-wide browser policy (only by the separate, root-only `blackbird hats policy install`; apply never writes it)",
	"proxy file generation",
	"background cleanup agent (throwaway profiles are purged at launch only)",
	"migration from another tool",
}

type app struct {
	home          func() (string, error)
	defaultConfig func() (string, error)
	// policyInstall and policyRemove are the root-only writers; only tests replace them.
	policyInstall func(cfg browser.Config, plist []byte, owner string) (string, error)
	policyRemove  func(owner string) (string, error)
	// policyState and euid are read-only seams, so that tests never read the real
	// machine-wide policy path or depend on who runs them.
	policyState func() browser.PolicyInfo
	euid        func() int
	// progFn gives the name of this program for printed commands; nil means programName().
	progFn func() string
	// policyPath is what launch looks at for its advisory field; empty means the real
	// path, and only tests set it.
	policyPath string
	// beforeRecord, when set, is called with the paths apply is about to record, after
	// they were made and before the record is read and written; only tests set it.
	beforeRecord func(folders, markers []string)
	// afterRecordRead, when set, is called by apply's record journal after it has read the
	// record and before it writes it; only tests set it.
	afterRecordRead func()
	// beforeDrop, when set, is called with the paths uninstall is about to drop from the
	// record; only tests set it.
	beforeDrop func(paths []string)
	// goos is the platform prove reports on; empty means runtime.GOOS, and only tests set it.
	goos string
	// agentsDir is the folder doctor looks at for launch agents; empty means the user's
	// LaunchAgents folder under home, and only tests set it.
	agentsDir string
	// removeOpts are the seams of `blackbird hats remove` (running-browser check, hook between the
	// last check and the delete); only tests set them.
	removeOpts browser.RemoveHatOptions
	// stdin is where `blackbird hats remove` reads the typed hat name; isTerminal says whether it
	// is a terminal. Nil isTerminal means no terminal.
	stdin      io.Reader
	isTerminal func() bool
	// pageCmdFn makes the command that runs the hats page's own process (see home.go);
	// nil means this program again. launchFn opens a hat; nil means browser.Launch. Both
	// are only replaced by tests, as is readyTimeout (0 means the default) and psFn,
	// which lists this user's processes for the running-page check.
	pageCmdFn    func(cfgPath string) (*exec.Cmd, error)
	launchFn     func(ctx context.Context, cfg browser.Config, d browser.Deps, hat, url string) error
	readyTimeout time.Duration
	psFn         func() ([]string, error)
	// onPage, when set, is told the process id and opener path of a page that is ready,
	// before the browser starts; only tests set it.
	onPage func(pid int, opener string)
	// exeFn gives this program's own path for `blackbird hats update`; nil means os.Executable with links
	// resolved. Only tests set it.
	exeFn func() (string, error)
}

// Main is the whole program behind `blackbird hats <command>`: args are the words after
// `blackbird hats`. It returns the exit code (0 ok, 1 runtime failure, 2 usage error) and
// never exits the process itself, so the caller decides.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{home: os.UserHomeDir, defaultConfig: hatsconfig.DefaultPath, policyInstall: browser.InstallOwned, policyRemove: browser.Remove, policyState: browser.InstalledPolicy, euid: os.Geteuid, stdin: stdin, isTerminal: readerIsTerminal(stdin)}
	return a.run(args, stdout, stderr)
}

// readerIsTerminal answers whether r is a terminal; only a file can be.
func readerIsTerminal(r io.Reader) func() bool {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return func() bool { return false }
	}
	return func() bool {
		fi, err := f.Stat()
		// A character device is not enough: the null device is one. The terminal
		// check asks the device itself.
		return err == nil && fi.Mode()&os.ModeCharDevice != 0 && fileIsTerminal(f)
	}
}

func (a *app) run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "init":
		return a.cmdInit(args[1:], stdout, stderr)
	case "plan":
		return a.cmdPlan(args[1:], stdout, stderr)
	case "status":
		return a.cmdStatus(args[1:], stdout, stderr)
	case "launch":
		return a.cmdLaunch(args[1:], stdout, stderr)
	case "setup":
		return a.cmdSetup(args[1:], stdout, stderr)
	case "add":
		return a.cmdAdd(args[1:], stdout, stderr)
	case "edit":
		return a.cmdEdit(args[1:], stdout, stderr)
	case "start-page":
		return a.cmdStartPage(args[1:], stdout, stderr)
	case "home":
		return a.cmdHome(args[1:], stdout, stderr)
	case pageWord:
		return a.cmdServePage(args[1:], stdout, stderr)
	case "apply":
		return a.cmdApply(args[1:], stdout, stderr)
	case "uninstall":
		return a.cmdUninstall(args[1:], stdout, stderr)
	case "remove":
		return a.cmdRemove(args[1:], stdout, stderr)
	case "prove":
		return a.cmdProve(args[1:], stdout, stderr)
	case "doctor":
		return a.cmdDoctor(args[1:], stdout, stderr)
	case "policy":
		return a.cmdPolicy(args[1:], stdout, stderr)
	case "update":
		return a.cmdUpdate(args[1:], stdout, stderr)
	case "version":
		if len(args) != 1 {
			fmt.Fprint(stderr, usageText)
			return 2
		}
		fmt.Fprintf(stdout, "blackbird hats %s\n", version)
		return 0
	default:
		fmt.Fprintf(stderr, "blackbird hats: unknown command %q\n\n%s", args[0], usageText)
		return 2
	}
}

// parse handles flags in any position and returns positional args. ok=false means a
// usage error was already reported.
func (a *app) parse(name string, args []string, stderr io.Writer, extra func(*flag.FlagSet)) (cfgPath string, pos []string, ok bool) {
	fs := flag.NewFlagSet("blackbird hats "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfgPath, "config", "", "")
	if extra != nil {
		extra(fs)
	}
	for {
		if err := fs.Parse(args); err != nil {
			fmt.Fprintf(stderr, "blackbird hats %s: %v\n\n%s", name, err, usageText)
			return "", nil, false
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if cfgPath == "" {
		p, err := a.defaultConfig()
		if err != nil {
			fmt.Fprintf(stderr, "blackbird hats %s: cannot determine the default configuration path: %v (use --config)\n", name, err)
			return "", nil, false
		}
		cfgPath = p
	}
	return cfgPath, pos, true
}

func (a *app) cmdInit(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("init", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats init: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats init: refusing to run as root: it would write the configuration file and its folder in your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	id, err := browser.NewInstallationID()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats init: cannot generate an installation id: %v\n", err)
		return 1
	}
	if err := writeNew(path, hatsconfig.Starter(id)); err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintf(stderr, "blackbird hats init: %s already exists; not overwriting it\n", path)
		} else {
			fmt.Fprintf(stderr, "blackbird hats init: %v\n", err)
		}
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s\nedit it, then run: blackbird hats plan\n", path)
	return 0
}

// writeNew creates path exclusively (refusing to overwrite anything, including a
// symlink) and writes content at mode 0600; the parent directory is created at 0700.
func writeNew(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// load reads and validates the configuration, reporting problems on stderr.
func (a *app) load(cmd, path string, stderr io.Writer) (*hatsconfig.File, string, bool) {
	home, err := a.home()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats %s: cannot determine the home directory: %v\n", cmd, err)
		return nil, "", false
	}
	f, err := hatsconfig.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "blackbird hats %s: no configuration at %s; run: blackbird hats init\n", cmd, path)
		} else {
			fmt.Fprintf(stderr, "blackbird hats %s: %s: %v\n", cmd, path, err)
		}
		return nil, "", false
	}
	if err := f.Validate(home); err != nil {
		fmt.Fprintf(stderr, "blackbird hats %s: %s is not valid:\n%s\n", cmd, path, indent(err.Error()))
		return nil, "", false
	}
	return f, home, true
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

// exists reports whether anything is at p, a dangling symbolic link included (launch
// refuses such a link, so plan and status must not call it absent).
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func (a *app) cmdPlan(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("plan", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats plan: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats plan: refusing to run as root: it would read your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	f, home, ok := a.load("plan", path, stderr)
	if !ok {
		return 1
	}
	warnLaunchFlags(stderr, "plan", f, home, "")
	fmt.Fprintf(stdout, "configuration: %s\nprofiles root: %s\ndefault hat:   %s\nstart page:    %s\n\nhats:\n", path, f.RootDir(home), f.DefaultHat, startPageText(f))
	_, rootErr := browser.CheckManagedRoot(f.RootDir(home), f.Owner(false))
	for _, h := range f.Hats {
		dir := f.ProfileDir(h.Name, home)
		state := "absent (created at first launch)"
		if rootErr != nil {
			state = "launch will refuse: the profiles root is not usable (see below)"
		} else if exists(dir) {
			state = profileMarkerText(f.RootDir(home), h.Name, h.Class, f.Owner(false))
		}
		fmt.Fprintf(stdout, "  %-16s %-10s %s  [%s]\n", h.Name, h.Class, dir, state)
	}
	fmt.Fprintf(stdout, "\nprofiles root state: %s\n", rootStateText(f.RootDir(home), f.Owner(false)))
	fmt.Fprintf(stdout, "browser:             %s\n", browserText(f.ToBrowserConfig(home)))
	fmt.Fprint(stdout, "\nblackbird hats launch <hat> would:\n")
	fmt.Fprint(stdout, "  - refuse to run if the profiles root exists, is not empty and was not created by this tool\n")
	fmt.Fprint(stdout, "  - for a throwaway hat: delete its profile directory only if it is directly inside the profiles\n    root, carries this tool's ownership marker for that hat as a throwaway, and no browser is using it;\n    a directory without the marker is never deleted (the launch fails instead); then start from empty\n")
	fmt.Fprint(stdout, "  - for a durable hat: keep the profile directory and everything in it\n")
	if f.EffectiveStartPage() == hatsconfig.StartPageHats {
		fmt.Fprint(stdout, "  - for a durable hat and no --url: start the hats page (on this Mac only) and open it in the hat; if the\n    page cannot be started, open the hat on Chrome's own page and say why\n")
	}
	fmt.Fprint(stdout, "  - create the profile directory (owner-only) and start the browser with it\n")
	fmt.Fprint(stdout, "\n")
	fmt.Fprintf(stdout, policyEffect, browser.ManagedPolicyPath, policyOwner(f))
	fmt.Fprintf(stdout, "  - state now: %s\n", policyStateText(a.policyState(), policyOwner(f)))
	fmt.Fprint(stdout, "  - launch and plan never write it; only `blackbird hats policy install` does\n")
	fmt.Fprint(stdout, "\nnot available in this version:\n")
	for _, n := range notAvailable {
		fmt.Fprintf(stdout, "  - %s\n", n)
	}
	return 0
}

// policyStateText describes the machine-wide policy file for plan.
func policyStateText(p browser.PolicyInfo, owner string) string {
	refusal := p.RefusalFor(owner)
	switch {
	case p.Err != nil:
		return "cannot be read (" + p.Err.Error() + "); blackbird hats would refuse to change it"
	case !p.Exists:
		return "no file"
	case p.Malformed:
		return "present, its owner marker is unreadable (malformed or repeated); blackbird hats would refuse to overwrite it"
	case !p.Marked:
		return "present, no owner marker (another tool owns it; blackbird hats would refuse to overwrite it)"
	case refusal != "":
		return "present, marked as owned by " + p.Owner + " (another owner; blackbird hats would refuse to overwrite or remove it)"
	}
	return "present, marked as owned by " + p.Owner + " (this installation)"
}

func (a *app) cmdStatus(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("status", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats status: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats status: refusing to run as root: it would read your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	home, err := a.home()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats status: cannot determine the home directory: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "configuration: %s\n", path)
	f, err := hatsconfig.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprint(stdout, "valid:         no (file not found; run: blackbird hats init)\n")
		} else {
			fmt.Fprintf(stdout, "valid:         no\n%s\n", indent(err.Error()))
		}
		return 1
	}
	if err := f.Validate(home); err != nil {
		fmt.Fprintf(stdout, "valid:         no\n%s\n", indent(err.Error()))
		return 1
	}
	fmt.Fprint(stdout, "valid:         yes\n")
	fmt.Fprintf(stdout, "profiles root: %s\nroot state:    %s\ndefault hat:   %s\nstart page:    %s\n", f.RootDir(home), rootStateText(f.RootDir(home), f.Owner(false)), f.DefaultHat, startPageText(f))
	fmt.Fprintf(stdout, "hats page:     %s\n\nhats:\n", a.pageRunningText(path))
	_, rootErr := browser.CheckManagedRoot(f.RootDir(home), f.Owner(false))
	for _, h := range f.Hats {
		dir := f.ProfileDir(h.Name, home)
		state := "no profile directory yet"
		if rootErr != nil {
			state = "launch will refuse: the profiles root is not usable (see root state)"
		} else if exists(dir) {
			state = "profile directory " + profileMarkerText(f.RootDir(home), h.Name, h.Class, f.Owner(false))
		}
		fmt.Fprintf(stdout, "  %-16s %-10s %s\n", h.Name, h.Class, state)
	}
	fmt.Fprintf(stdout, "\nbrowser:       %s\n", browserText(f.ToBrowserConfig(home)))
	fmt.Fprint(stdout, "\nnot available in this version:\n")
	for _, n := range notAvailable {
		fmt.Fprintf(stdout, "  - %s\n", n)
	}
	return 0
}

func (a *app) cmdLaunch(args []string, stdout, stderr io.Writer) int {
	var rawURL string
	var adopt bool
	path, pos, ok := a.parse("launch", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&rawURL, "url", "", "")
		fs.BoolVar(&adopt, "adopt-legacy-markers", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) > 1 {
		fmt.Fprintf(stderr, "blackbird hats launch: expected at most one hat name, got %d\n\n%s", len(pos), usageText)
		return 2
	}
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fmt.Fprintf(stderr, "blackbird hats launch: --url must be an http or https URL\n")
			return 2
		}
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats launch: refusing to run as root: it would create profile folders and start the browser in your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	f, home, ok := a.load("launch", path, stderr)
	if !ok {
		return 1
	}
	name := f.DefaultHat
	if len(pos) == 1 {
		name = pos[0]
	}
	cfg := f.ToBrowserConfig(home)
	cfg.AdoptLegacyMarkers = adopt
	if _, found := cfg.Hat(name); found {
		warnLaunchFlags(stderr, "launch", f, home, name)
	}
	if st, err := browser.CheckManagedRoot(cfg.ManagedRoot, f.Owner(adopt)); err != nil {
		if st == browser.RootUnmarked {
			reason := browser.RootMarkerReason(cfg.ManagedRoot, f.Owner(adopt))
			advice := ""
			if reason == "" {
				advice = ". Choose a new or empty directory"
			}
			fmt.Fprintf(stderr, "blackbird hats launch: profiles_root %s exists, is not empty and is not a directory this tool created; refusing to use it%s%s\n", cfg.ManagedRoot, reason, advice)
		} else {
			fmt.Fprintf(stderr, "blackbird hats launch: %v\n", err)
		}
		return 1
	}
	if _, found := cfg.Hat(name); !found {
		fmt.Fprintf(stderr, "blackbird hats launch: unknown hat %q; configured hats: %s\n", name, strings.Join(hatNames(f), ", "))
		return 1
	}
	if rawURL == "" && f.EffectiveStartPage() == hatsconfig.StartPageHats && hatClass(f, name) == hatsconfig.ClassDurable {
		// start_page: hats. The page is opened in this hat. If it cannot be started the
		// hat still opens, on Chrome's own page, and the reason is said.
		if _, err := a.startPage(path, cfg, name); err == nil {
			fmt.Fprintf(stdout, "launched hat %q on the hats page\n", name)
			return 0
		} else if errors.Is(err, errBrowserStart) {
			// The browser itself would not start: report that once, do not start it again.
			fmt.Fprintf(stderr, "blackbird hats launch: %v\n", err)
			return 1
		} else {
			fmt.Fprintf(stderr, "blackbird hats launch: the hats page could not be started (%v); opening the hat on Chrome's own page instead\n", err)
		}
	}
	a.settleBeforeLaunch(path, cfg, name)
	if err := browser.Launch(context.Background(), cfg, browser.Deps{PolicyPath: a.policyPath, Notice: func(msg string) { fmt.Fprintf(stderr, "blackbird hats launch: %s\n", msg) }}, name, rawURL); err != nil {
		fmt.Fprintf(stderr, "blackbird hats launch: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "launched hat %q\n", name)
	return 0
}

// cmdApply creates the profiles root, each hat's folder and their ownership markers
// (and nothing else), and writes the install record beside the configuration file.
// It never runs as root, never deletes or moves anything, and refuses every root
// launch refuses, writing nothing then.
func (a *app) cmdApply(args []string, stdout, stderr io.Writer) int {
	return a.applyCmd(args, stdout, stderr, applyOpts{})
}

// applyOpts are what a caller inside the program asks of apply beyond its command line.
type applyOpts struct {
	// requireRecord makes apply do nothing, and say nothing, when no install record
	// exists once the lock is held: it is the apply that add and the page run "if apply
	// was run before", and a record that was removed while it waited (by uninstall) is
	// not a reason to put the installation back.
	requireRecord bool
	// lockUntil, when not zero, is the latest moment apply waits for the record lock;
	// zero means InstallRecordLockWait from now.
	lockUntil time.Time
}

func (a *app) applyCmd(args []string, stdout, stderr io.Writer, opt applyOpts) int {
	var dry bool
	path, pos, ok := a.parse("apply", args, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&dry, "dry-run", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats apply: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats apply: refusing to run as root: it would create folders and markers in your home as root. Run it as your own user; only `blackbird hats policy install` and `blackbird hats policy remove` need root\n")
		return 1
	}
	f, home, ok := a.load("apply", path, stderr)
	if !ok {
		return 1
	}
	root := f.RootDir(home)
	recPath := hatsconfig.InstallRecordPath(path)
	// readRecord reads the record and requires it to belong to this configuration. A
	// record that does not exist yet is a new, empty one.
	readRecord := func() (rec *hatsconfig.InstallRecord, existed bool, ok bool) {
		rec, err := hatsconfig.LoadInstallRecord(recPath)
		switch {
		case err == nil:
			if merr := rec.Matches(f, home); merr != nil {
				fmt.Fprintf(stderr, "blackbird hats apply: the install record %s cannot be used: %v; nothing was written\n", recPath, merr)
				return nil, false, false
			}
			return rec, true, true
		case errors.Is(err, os.ErrNotExist):
			return f.NewInstallRecord(home), false, true
		default:
			fmt.Fprintf(stderr, "blackbird hats apply: cannot read the install record: %v; nothing was written\n", err)
			return nil, false, false
		}
	}
	// The first read, and the plan, only decide whether to refuse and what a dry run
	// shows; nothing is written until the lock is held and the record is read again.
	if _, _, ok := readRecord(); !ok {
		return 1
	}
	var hats []browser.ManagedHat
	for _, h := range f.Hats {
		hats = append(hats, browser.ManagedHat{Name: h.Name, Class: h.Class})
	}
	own := f.Owner(false)
	fmt.Fprintf(stdout, "configuration: %s\nprofiles root: %s\n", path, root)
	// Every refusal comes first, before anything at all is written.
	res, err := browser.PlanManaged(root, hats, own)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats apply: %v; nothing was written\n", err)
		return 1
	}
	if dry {
		fmt.Fprint(stdout, "dry run: nothing written; a real run would:\n")
		printApplied(stdout, res, "would create", "would leave as it is")
		fmt.Fprintf(stdout, "install record %s: not written (dry run)\n", recPath)
		return 0
	}
	// The record is read, changed and written, and the folders and markers it describes
	// are made, under one exclusive lock: a second apply started at the same moment (or
	// the apply that `add` does) waits for this one, so no entry is lost. The record is
	// read again under the lock, because it may have changed while this run waited.
	until := opt.lockUntil
	if until.IsZero() {
		until = time.Now().Add(hatsconfig.InstallRecordLockWait)
	}
	unlock, lerr := hatsconfig.LockInstallRecordUntil(recPath, until)
	if lerr != nil {
		fmt.Fprintf(stderr, "blackbird hats apply: %v; nothing was written\n", lerr)
		return 1
	}
	defer unlock()
	// What was read before the lock may be old: the configuration is read again, and
	// everything below is decided from what is read here.
	f2, home2, ok := a.load("apply", path, stderr)
	if !ok {
		return 1
	}
	f, home = f2, home2
	root = f.RootDir(home)
	hats = hats[:0]
	for _, h := range f.Hats {
		hats = append(hats, browser.ManagedHat{Name: h.Name, Class: h.Class})
	}
	own = f.Owner(false)
	rec, recExisted, ok := readRecord()
	if !ok {
		return 1
	}
	if !recExisted && opt.requireRecord {
		return 0
	}
	// Refuse before anything is created when a first record cannot be written at all
	// (an existing record is read again and written after each folder and its marker).
	if !recExisted {
		if err := hatsconfig.WriteInstallRecord(recPath, rec); err != nil {
			fmt.Fprintf(stderr, "blackbird hats apply: the install record cannot be written: %v; nothing was created\n", err)
			return 1
		}
	}
	j := &recordJournal{rec: rec, path: recPath, hook: a.beforeRecord, after: a.afterRecordRead, match: func(r *hatsconfig.InstallRecord) error { return r.Matches(f, home) }}
	res, err = browser.EnsureManagedJournaled(root, hats, own, j)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats apply: %v\n", err)
		if len(res.Folders)+len(res.Markers) > 0 {
			printApplied(stdout, res, "made before the failure (the error names any folder that is made and NOT recorded)", "left as it was")
		}
		return 1
	}
	printApplied(stdout, res, "created", "left as it was")
	fmt.Fprintf(stdout, "install record %s: %s\n", recPath, map[bool]string{true: "written", false: "unchanged"}[len(res.Folders)+len(res.Markers) > 0 || !recExisted])
	if len(res.Folders) == 0 && len(res.Markers) == 0 {
		fmt.Fprint(stdout, "nothing to do: everything was already in place\n")
	}
	return 0
}

// cmdUninstall removes what `apply` created, using the install record only as a list
// of candidates: each is checked again (see browser.Unapply) and only this
// installation's markers and folders holding nothing else are removed. It never runs
// as root, never touches the machine-wide policy (only `blackbird hats policy remove`, as root,
// does) and never removes profile data.
func (a *app) cmdUninstall(args []string, stdout, stderr io.Writer) int {
	var dry bool
	path, pos, ok := a.parse("uninstall", args, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&dry, "dry-run", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats uninstall: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats uninstall: refusing to run as root: it would remove folders and files in your home as root. Run it as your own user. It never touches the machine-wide browser policy; that is removed only by the separate, root-only `blackbird hats policy remove`\n")
		return 1
	}
	f, home, ok := a.load("uninstall", path, stderr)
	if !ok {
		return 1
	}
	root := f.RootDir(home)
	recPath := hatsconfig.InstallRecordPath(path)
	fmt.Fprintf(stdout, "configuration: %s\nprofiles root: %s\n", path, root)
	defer func() {
		fmt.Fprintf(stdout, "machine-wide browser policy: not touched by uninstall (state: %s); `blackbird hats policy remove`, run as root, removes it\n", policyStateText(a.policyState(), policyOwner(f)))
	}()
	if pids, known := a.runningPages(path); !known {
		fmt.Fprint(stdout, "cannot tell whether a hats page is running (the process list could not be read); uninstall does not stop pages\n")
	} else if len(pids) > 0 {
		fmt.Fprintf(stdout, "a hats page is running (%s); uninstall does not stop it. It stops 15 minutes after its last page tab is closed (an open tab counts as use), after 12 hours at the latest, or after 2 minutes if the browser never opened it; or stop it now with: %s\n", pidList(pids), killCommand(pids))
	}
	if !dry {
		// Held from before the record is read until it has been written or removed.
		unlock, lerr := hatsconfig.LockInstallRecord(recPath)
		if lerr != nil {
			fmt.Fprintf(stderr, "blackbird hats uninstall: %v; nothing was removed\n", lerr)
			return 1
		}
		defer unlock()
		// The configuration is read again under the lock; what was printed above came
		// from the read before the wait. If it no longer names the same installation and
		// profiles root, nothing is removed.
		f2, home2, ok2 := a.load("uninstall", path, stderr)
		if !ok2 {
			fmt.Fprint(stderr, "blackbird hats uninstall: nothing was removed\n")
			return 1
		}
		if r2 := f2.RootDir(home2); r2 != root {
			fmt.Fprintf(stderr, "blackbird hats uninstall: the configuration changed while this command waited: profiles_root was %s and is now %s; nothing was removed. Run it again\n", root, r2)
			return 1
		}
		if f2.InstallationID != f.InstallationID {
			fmt.Fprint(stderr, "blackbird hats uninstall: the configuration changed while this command waited: its installation_id is not the one it had; nothing was removed. Run it again\n")
			return 1
		}
		f = f2
	}
	rec, err := hatsconfig.LoadInstallRecord(recPath)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "nothing to do: there is no install record at %s\n", recPath)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats uninstall: cannot read the install record: %v; nothing was removed\n", err)
		return 1
	}
	if err := recordHeader(rec, f, root); err != nil {
		fmt.Fprintf(stderr, "blackbird hats uninstall: the install record %s cannot be used: %v; nothing was removed\n", recPath, err)
		return 1
	}
	exit := 0
	j := &dropJournal{path: recPath, f: f, root: root, hook: a.beforeDrop}
	res := browser.Unapply(root, rec.Folders, rec.Markers, f.Owner(false), dry, j)
	label, goneLabel := "removed", "already gone (dropped from the record)"
	if dry {
		label, goneLabel = "dry run: nothing removed or written; a real run would remove", "already gone (a real run would drop them from the record)"
	}
	fmt.Fprintf(stdout, "%s:\n", label)
	if len(res.Removed) == 0 {
		fmt.Fprint(stdout, "  (nothing)\n")
	}
	for _, p := range res.Removed {
		fmt.Fprintf(stdout, "  %s\n", p)
	}
	if len(res.Gone) > 0 {
		fmt.Fprintf(stdout, "%s:\n", goneLabel)
		for _, p := range res.Gone {
			fmt.Fprintf(stdout, "  %s\n", p)
		}
	}
	if len(res.Left) > 0 {
		fmt.Fprint(stdout, "left as it is (not removed):\n")
		for _, l := range res.Left {
			tag := "kept"
			if l.Refused {
				tag = "REFUSED"
			}
			fmt.Fprintf(stdout, "  %s: %s: %s\n", tag, l.Path, l.Reason)
		}
	}
	if dry {
		fmt.Fprintf(stdout, "install record %s: not written (dry run)\n", recPath)
	} else {
		msg, recOK := finishRecord(recPath, f, root)
		fmt.Fprintf(stdout, "install record %s: %s\n", recPath, msg)
		if !recOK {
			fmt.Fprint(stderr, "blackbird hats uninstall: the install record was not what uninstall read (listed above); it was left as found\n")
			exit = 1
		}
	}
	if res.Failed() {
		fmt.Fprint(stderr, "blackbird hats uninstall: some entries were refused or could not be removed (listed above as REFUSED); nothing else was removed because of that\n")
		return 1
	}
	if len(res.Removed) == 0 && len(res.Gone) == 0 {
		fmt.Fprint(stdout, "nothing to do: nothing the record lists can be removed\n")
	}
	return exit
}

// recordHeader requires the record to belong to this configuration. Entries are not
// judged here: Unapply judges each one itself and leaves the ones it cannot trust.
func recordHeader(r *hatsconfig.InstallRecord, f *hatsconfig.File, root string) error {
	if r.InstallationID != f.InstallationID {
		return errors.New("it belongs to another installation (its installation_id differs from the configuration's)")
	}
	if r.ProfilesRoot != root {
		return fmt.Errorf("it records the profiles root %s, not %s", r.ProfilesRoot, root)
	}
	return nil
}

// dropJournal keeps the install record in step with removals: each Drop reads the
// record again, removes the paths from it and replaces it atomically.
type dropJournal struct {
	path string
	f    *hatsconfig.File
	root string
	hook func(paths []string)
}

func (j *dropJournal) Drop(paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	if j.hook != nil {
		j.hook(paths)
	}
	g, rec, err := openRecordGuard(j.path)
	if err != nil {
		return err
	}
	defer g.close()
	if err := recordHeader(rec, j.f, j.root); err != nil {
		return fmt.Errorf("the install record changed and cannot be used: %w", err)
	}
	drop := map[string]bool{}
	for _, p := range paths {
		drop[p] = true
	}
	keep := func(in []string) []string {
		out := []string{}
		for _, x := range in {
			if !drop[x] {
				out = append(out, x)
			}
		}
		return out
	}
	nf, nm := keep(rec.Folders), keep(rec.Markers)
	if len(nf) == len(rec.Folders) && len(nm) == len(rec.Markers) {
		return nil
	}
	rec.Folders, rec.Markers = nf, nm
	return g.replace(rec)
}

// recordGuard holds the install record open, so that the file read cannot be replaced
// by another file that reuses its identity while the guard lives, and remembers what
// it was (size and modification time). Uninstall replaces or removes the record only
// through it, and only while the name still refers to that same file: a foreign file,
// a link or a folder put at the record's path is left as found (see docs/reference/behaviour.md for
// the window that remains between the last check and the rename or unlink).
type recordGuard struct {
	path string
	h    *os.File
	fi   os.FileInfo
}

// openRecordGuard opens path without following a link, requires a regular file that
// is the file the name refers to, and reads it as an install record.
func openRecordGuard(path string) (*recordGuard, *hatsconfig.InstallRecord, error) {
	h, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	g := &recordGuard{path: path, h: h}
	fi, err := h.Stat()
	if err != nil {
		g.close()
		return nil, nil, err
	}
	g.fi = fi
	if err := g.same(); err != nil {
		g.close()
		return nil, nil, err
	}
	rec, err := hatsconfig.LoadInstallRecord(path)
	if err != nil {
		g.close()
		return nil, nil, err
	}
	// What was read must still be the file the guard holds.
	if err := g.same(); err != nil {
		g.close()
		return nil, nil, err
	}
	return g, rec, nil
}

func (g *recordGuard) close() { g.h.Close() }

// same requires the name to refer, now, to a regular file that is the one the guard
// holds, unchanged in size and modification time.
func (g *recordGuard) same() error {
	ni, err := os.Lstat(g.path)
	if err != nil {
		return fmt.Errorf("install record %s: %w", g.path, err)
	}
	if !ni.Mode().IsRegular() || !g.fi.Mode().IsRegular() {
		return fmt.Errorf("install record %s is not a regular file (left as found)", g.path)
	}
	if !os.SameFile(ni, g.fi) || ni.Size() != g.fi.Size() || !ni.ModTime().Equal(g.fi.ModTime()) {
		return fmt.Errorf("install record %s was replaced or changed while uninstall ran (left as found)", g.path)
	}
	return nil
}

// replace writes rec as the record apply writes it (same bytes, 0600, temporary file
// beside it) and renames it over the record only if same() holds immediately before.
// It is a separate path from hatsconfig.WriteInstallRecord, which apply uses and which
// is not changed.
func (g *recordGuard) replace(rec *hatsconfig.InstallRecord) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(g.path), hatsconfig.InstallRecordName+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	// No error path deletes by name: whatever sits at the temporary name by then may
	// not be the file created above (by-identity deletion). A failed write leaves its temporary
	// file (<record>.tmp-*) in place, as hatsconfig.WriteInstallRecord does.
	if _, err := tmp.Write(b); err != nil {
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
	recordBeforeCheck(g.path)
	if err := g.same(); err != nil {
		return err
	}
	return os.Rename(name, g.path)
}

// remove removes the record only if same() holds immediately before, and then only if
// the entry is still the file the guard holds: it is moved aside, compared, and only
// then unlinked (browser.RemoveFileIfSame), so a file swapped in after the check is
// put back and not deleted.
func (g *recordGuard) remove() error {
	recordBeforeCheck(g.path)
	if err := g.same(); err != nil {
		return err
	}
	dir, err := os.OpenRoot(filepath.Dir(g.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return browser.RemoveFileIfSame(dir, filepath.Base(g.path), g.fi)
}

// recordBeforeCheck is a test seam: called with the record's path just before the last
// check (same) that precedes the rename or unlink; only tests set it.
var recordBeforeCheck = func(string) {}

// finishRecord removes the record file once it lists nothing (everything it described
// was removed or found gone); otherwise it stays, listing what is left. It removes
// only a regular file that is, when read now through a guard, this installation's
// record with no entries. ok is false when the record was left because it is not that
// (a foreign file, a link, another installation's record): the run then exits non-zero.
func finishRecord(path string, f *hatsconfig.File, root string) (msg string, ok bool) {
	g, rec, err := openRecordGuard(path)
	if err != nil {
		return "left as it is (" + err.Error() + ")", false
	}
	defer g.close()
	if recordHeader(rec, f, root) != nil {
		return "left as it is (it no longer belongs to this configuration)", false
	}
	if len(rec.Folders)+len(rec.Markers) > 0 {
		return fmt.Sprintf("kept, listing the %d folder(s) and %d marker(s) still left", len(rec.Folders), len(rec.Markers)), true
	}
	if err := g.remove(); err != nil {
		return "left as it is (" + err.Error() + ")", false
	}
	return "removed (it listed nothing more)", true
}

// recordJournal writes the install record after each folder and marker apply made.
// Before each write it reads the record again and keeps every entry it holds. apply
// holds hatsconfig.LockInstallRecord for the whole run, so no other command changes the
// record between that read and the write.
type recordJournal struct {
	rec   *hatsconfig.InstallRecord
	path  string
	hook  func(folders, markers []string)
	match func(*hatsconfig.InstallRecord) error
	after func() // test seam: after the record was read, before it is written
}

func (j *recordJournal) Record(folders, markers []string) error {
	if j.hook != nil {
		j.hook(folders, markers)
	}
	disk, err := hatsconfig.LoadInstallRecord(j.path)
	switch {
	case err == nil:
		if err := j.match(disk); err != nil {
			return fmt.Errorf("the install record changed and cannot be used: %w", err)
		}
		j.rec.Add(disk.Folders, disk.Markers)
	case errors.Is(err, os.ErrNotExist):
	default:
		return err
	}
	j.rec.Add(folders, markers)
	if j.after != nil {
		j.after()
	}
	return hatsconfig.WriteInstallRecord(j.path, j.rec)
}

func printApplied(w io.Writer, res browser.EnsureResult, createdLabel, keptLabel string) {
	fmt.Fprintf(w, "%s:\n", createdLabel)
	if len(res.Folders)+len(res.Markers) == 0 {
		fmt.Fprint(w, "  (nothing)\n")
	}
	for _, p := range res.Folders {
		fmt.Fprintf(w, "  folder  %s\n", p)
	}
	for _, p := range res.Markers {
		fmt.Fprintf(w, "  marker  %s\n", p)
	}
	fmt.Fprintf(w, "%s:\n", keptLabel)
	if len(res.Kept) == 0 {
		fmt.Fprint(w, "  (nothing)\n")
	}
	for _, p := range res.Kept {
		fmt.Fprintf(w, "  %s\n", p)
	}
}

// policyEffect is stated before the policy file is written or removed.
const policyEffect = `machine-wide browser policy: effect
  - the file %s is read by EVERY Chrome profile on this Mac, not only the hats of this tool
  - the generated defaults turn OFF Chrome's password manager and BLOCK web pages' file system read and
    write access (DefaultFileSystemReadGuardSetting and DefaultFileSystemWriteGuardSetting = 2) in every
    profile on this Mac, hats or not, for as long as the file is installed
  - that is a partial list: the file also sets, for every profile, Chrome sign-in, DNS-over-HTTPS, WebRTC
    address handling, extension installation and the download folder; the full list is what
    the policy builder in internal/browser/policy.go emits
  - writing or removing it needs administrator rights (run this command as root); no other hats command needs them
  - the file is marked as owned by %q; blackbird hats refuses to overwrite a file that has no marker or another
    owner's marker (another tool owns it), and removes only a file that carries this marker
`

func policyOwner(f *hatsconfig.File) string { return "hats:" + f.InstallationID }

func (a *app) cmdPolicy(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "install" && args[0] != "remove") {
		fmt.Fprintf(stderr, "blackbird hats policy: expected install or remove\n\n%s", usageText)
		return 2
	}
	sub := args[0]
	var dry bool
	path, pos, ok := a.parse("policy "+sub, args[1:], stderr, func(fs *flag.FlagSet) {
		if sub == "install" {
			fs.BoolVar(&dry, "dry-run", false, "")
		}
	})
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats policy %s: unexpected argument %q\n\n%s", sub, pos[0], usageText)
		return 2
	}
	f, home, ok := a.load("policy "+sub, path, stderr)
	if !ok {
		return 1
	}
	owner := policyOwner(f)
	fmt.Fprintf(stdout, policyEffect, browser.ManagedPolicyPath, owner)
	if sub == "remove" {
		msg, err := a.policyRemove(owner)
		if err != nil {
			fmt.Fprintf(stderr, "blackbird hats policy remove: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, msg)
		return 0
	}
	cfg := f.ToBrowserConfig(home)
	plist, err := browser.ChromePlistEmitter(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats policy install: %v\n", err)
		return 1
	}
	if dry {
		marked, err := browser.MarkedPolicy(plist, owner)
		if err != nil {
			fmt.Fprintf(stderr, "blackbird hats policy install: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "dry run: nothing written (%d bytes of policy, with the owner marker, would be written)\n", len(marked))
		if a.euid() != 0 {
			fmt.Fprintln(stdout, "a real install would be refused: it needs root")
		}
		if why := a.policyState().RefusalFor(owner); why != "" {
			fmt.Fprintf(stdout, "a real install would be refused: %s\n", why)
		}
		return 0
	}
	msg, err := a.policyInstall(cfg, plist, owner)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats policy install: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, msg)
	return 0
}

// browserText describes the browser binary for plan and status using the same
// lookup launch uses, so the error shown is the error launch would give.
func browserText(cfg browser.Config) string {
	bin, err := browser.FindBinary(cfg)
	if err != nil {
		return "launch will refuse: " + err.Error()
	}
	return "found at " + bin
}

// rootStateText describes the profiles root's ownership state for plan/status, using
// the same validation launch uses; a root launch would refuse is reported as invalid
// with the reason.
func rootStateText(root string, own browser.Owner) string {
	st, err := browser.CheckManagedRoot(root, own)
	switch {
	case err != nil && st == browser.RootUnmarked:
		return "NOT OWNED: not empty and no ownership marker" + browser.RootMarkerReason(root, own) + " (launch will refuse)"
	case err != nil:
		return "INVALID (launch will refuse): " + err.Error()
	case st == browser.RootAbsent:
		return "absent (created, with an ownership marker, at first launch)"
	case st == browser.RootEmpty:
		return "empty (adopted, with an ownership marker, at first launch)"
	default:
		return "carries this tool's ownership marker"
	}
}

// profileMarkerText describes a profile directory's marker state for plan/status,
// using the same check launch uses. A marker proves that this installation's marker
// file is present, not who created the directory.
func profileMarkerText(root, hat, class string, own browser.Owner) string {
	st, err := browser.ProfileOwnership(root, hat, class, own)
	switch {
	case err != nil:
		return "present, INVALID (launch will refuse): " + err.Error()
	case st == "empty":
		return "present, empty (adopted at first launch)"
	case st == "owned":
		return "present, carries this tool's ownership marker"
	default:
		return "absent (created at first launch)"
	}
}

// hatClass returns the class of the named hat, or "" if there is none.
func hatClass(f *hatsconfig.File, name string) string {
	for _, h := range f.Hats {
		if h.Name == name {
			return h.Class
		}
	}
	return ""
}

func hasDurable(f *hatsconfig.File) bool {
	for _, h := range f.Hats {
		if h.Class == hatsconfig.ClassDurable {
			return true
		}
	}
	return false
}

// startPageText says where durable hats start.
func startPageText(f *hatsconfig.File) string {
	if f.EffectiveStartPage() == hatsconfig.StartPageHats {
		return "hats (a durable hat opened without --url opens the hats page)"
	}
	return "browser (Chrome's own page)"
}

func hatNames(f *hatsconfig.File) []string {
	var n []string
	for _, h := range f.Hats {
		n = append(n, h.Name)
	}
	return n
}

// Check outcomes of prove.
const (
	provePass       = "pass"
	proveFail       = "FAIL"
	proveNotChecked = "not checked"
)

// proveCheck is one line of prove's output. neutral marks a check that cannot apply on
// this platform: it is shown as "not checked" (never as pass) but does not by itself
// make the exit status non-zero.
type proveCheck struct {
	name, status, detail string
	neutral              bool
	// kind says, for setup, why an install-record check failed without parsing its text:
	// kindUnrecorded (folders that verify as this installation's are not in the record) or
	// kindForeignRecord (the record belongs to another installation or root).
	kind string
	// list holds the folders of kindUnrecorded.
	list []string
}

const (
	kindUnrecorded    = "unrecorded"
	kindForeignRecord = "foreign-record"
	// kindRootRefused: the profiles folder is there and its marker is not this installation's
	// (another installation's, a version 1 one, or none that hats made): apply refuses it too.
	kindRootRefused = "root-refused"
)

func (c proveCheck) ok() bool { return c.status == provePass }

// oneLine keeps a message on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cmdProve checks, without writing anything, that what the configuration declares is
// what is installed: the install record, the profiles root and its marker, one folder
// and one marker per hat, a proxy file if one is there, the machine-wide policy's state
// and owner, and the browser. It reuses the checks launch, plan and status use
// (CheckManagedRoot, ProfileOwnership, the install record reader and the header rule
// uninstall applies, the policy reader and the proxy file header rule); it has no rule of its own for what is
// this installation's. A check that cannot be made is "not checked", never "pass".
// It never follows a link out of the folders it looks at: a link is a finding. It runs
// as any user, root included, because it opens nothing for writing.
func (a *app) cmdProve(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("prove", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "blackbird hats prove: unexpected argument %q\n\n%s", pos[0], usageText)
		return 2
	}
	home, err := a.home()
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats prove: cannot determine the home directory: %v\n", err)
		return 1
	}
	// A configuration that cannot be read or is not valid is reported by the config check.
	if f, err := hatsconfig.Load(path); err == nil && f.Validate(home) == nil {
		warnLaunchFlags(stderr, "prove", f, home, "")
	}
	_, exit := a.proveReport(path, home, stdout)
	return exit
}

// proveReport runs the checks, prints them and returns them with prove's exit code.
func (a *app) proveReport(path, home string, stdout io.Writer) ([]proveCheck, int) {
	checks := a.prove(path, home)
	pass, fail, unknown := 0, 0, 0
	exit := 0
	for _, c := range checks {
		fmt.Fprintf(stdout, "%-11s %-14s %s\n", c.status, c.name, c.detail)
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
	fmt.Fprintf(stdout, "%d passed, %d failed, %d not checked\n", pass, fail, unknown)
	return checks, exit
}

var proveCheckNames = []string{"config", "start-page", "install-record", "root-folder", "root-marker", "hat-folders", "hat-markers", "proxy-file", "policy", "browser"}

// prove runs every check and returns them in proveCheckNames order.
func (a *app) prove(path, home string) []proveCheck {
	got := map[string]proveCheck{}
	set := func(name, status, detail string) {
		got[name] = proveCheck{name: name, status: status, detail: oneLine(detail)}
	}
	finish := func() []proveCheck {
		var out []proveCheck
		for _, n := range proveCheckNames {
			out = append(out, got[n])
		}
		return out
	}
	// The path is looked at (links followed, as Load follows them) before anything opens
	// it: opening a named pipe for reading blocks until someone writes to it, and a
	// device may never end. Only a regular file is opened.
	var f *hatsconfig.File
	var err error
	if fi, serr := os.Stat(path); serr == nil && !fi.Mode().IsRegular() {
		err = errors.New("not a regular file (it is " + fileKind(fi.Mode()) + "); it was not opened")
	} else {
		f, err = hatsconfig.Load(path)
		if err == nil {
			err = f.Validate(home)
		}
	}
	if err != nil {
		set("config", proveFail, path+": "+err.Error())
		for _, n := range proveCheckNames[1:] {
			set(n, proveNotChecked, "the configuration could not be loaded or is not valid")
		}
		return finish()
	}
	set("config", provePass, path+" is valid"+resolvedNote(path))
	// start-page: a value the launch code acts on, and, for "hats", a hat to open it in.
	switch {
	case f.EffectiveStartPage() != hatsconfig.StartPageHats:
		set("start-page", provePass, "browser: a hat opens on Chrome's own page")
	case hasDurable(f):
		set("start-page", provePass, "hats: a durable hat opened without --url opens the hats page")
	default:
		set("start-page", proveFail, "start_page is hats but no hat is durable, so no hat can open the hats page (add one: blackbird hats add NAME --class durable)")
	}
	own := f.Owner(false)
	root := f.RootDir(home)

	// install-record: the header is judged now; what the record lists is compared with
	// the disk after the root and the hats were looked at (see below).
	var rec *hatsconfig.InstallRecord
	recPath := hatsconfig.InstallRecordPath(path)
	switch _, lerr := os.Lstat(recPath); {
	case errors.Is(lerr, os.ErrNotExist):
		set("install-record", proveFail, "there is no install record at "+recPath+" (blackbird hats apply writes it)")
	case lerr != nil:
		set("install-record", proveNotChecked, "cannot look at "+recPath+": "+lerr.Error())
	default:
		r, rerr := hatsconfig.LoadInstallRecord(recPath)
		switch {
		case rerr != nil && errors.Is(rerr, fs.ErrPermission):
			set("install-record", proveNotChecked, "cannot read "+recPath+": "+rerr.Error())
		case rerr != nil:
			set("install-record", proveFail, rerr.Error())
		default:
			// The header (installation and root) is judged as uninstall judges it. The
			// entries are not judged one by one here (Unapply judges each itself, and a link
			// in the install is the finding of the folder or marker check); what matters is
			// that everything on disk that is this installation's is listed.
			if merr := recordHeader(r, f, root); merr != nil {
				set("install-record", proveFail, recPath+" cannot be used: "+merr.Error())
				c := got["install-record"]
				c.kind = kindForeignRecord
				got["install-record"] = c
			} else {
				rec = r
				set("install-record", provePass, fmt.Sprintf("%s belongs to this installation and lists %d folder(s) and %d marker(s)", recPath, len(r.Folders), len(r.Markers)))
			}
		}
	}

	// root-folder: the profiles root is a real folder, not a link.
	switch fi, lerr := os.Lstat(root); {
	case errors.Is(lerr, os.ErrNotExist):
		set("root-folder", proveFail, root+" is absent (blackbird hats apply creates it)")
	case lerr != nil:
		set("root-folder", proveNotChecked, "cannot look at "+root+": "+lerr.Error())
	case fi.Mode()&os.ModeSymlink != 0:
		set("root-folder", proveFail, root+" is a symbolic link (never followed)")
	case !fi.IsDir():
		set("root-folder", proveFail, root+" is not a folder")
	default:
		set("root-folder", provePass, root+" is a folder"+resolvedNote(root))
	}
	rootNote := "the profiles root is not a usable folder (see root-folder)"

	// root-marker: the root's marker is valid and carries this installation's id.
	if !got["root-folder"].ok() {
		set("root-marker", proveNotChecked, rootNote)
	} else {
		st, cerr := browser.CheckManagedRoot(root, own)
		switch {
		case unreadable(root) != nil:
			set("root-marker", proveNotChecked, "cannot read inside the profiles root: "+unreadable(root).Error())
		case unreadable(filepath.Join(root, browser.RootMarkerName)) != nil:
			set("root-marker", proveNotChecked, "cannot read the profiles root's marker: "+unreadable(filepath.Join(root, browser.RootMarkerName)).Error())
		case cerr != nil:
			// The text already says why a marker present was not accepted (another
			// installation's, a version 1 one).
			set("root-marker", proveFail, cerr.Error())
			c := got["root-marker"]
			c.kind = kindRootRefused
			got["root-marker"] = c
		case st != browser.RootMarked:
			set("root-marker", proveFail, "the profiles root is "+st+" and carries no ownership marker (blackbird hats apply writes it)")
		default:
			set("root-marker", provePass, "carries this installation's ownership marker")
		}
	}

	// hat-folders: one real folder per declared hat.
	var present []hatsconfig.Hat
	if !got["root-folder"].ok() {
		set("hat-folders", proveNotChecked, rootNote)
	} else {
		var bad, unk []string
		for _, h := range f.Hats {
			dir := f.ProfileDir(h.Name, home)
			switch fi, lerr := os.Lstat(dir); {
			case errors.Is(lerr, os.ErrNotExist):
				bad = append(bad, fmt.Sprintf("hat %q: %s is absent", h.Name, dir))
			case lerr != nil:
				unk = append(unk, fmt.Sprintf("hat %q: cannot look at %s: %v", h.Name, dir, lerr))
			case fi.Mode()&os.ModeSymlink != 0:
				bad = append(bad, fmt.Sprintf("hat %q: %s is a symbolic link (never followed)", h.Name, dir))
			case !fi.IsDir():
				bad = append(bad, fmt.Sprintf("hat %q: %s is not a folder", h.Name, dir))
			default:
				present = append(present, h)
			}
		}
		switch {
		case len(bad) > 0:
			set("hat-folders", proveFail, strings.Join(append(bad, unk...), "; "))
		case len(unk) > 0:
			set("hat-folders", proveNotChecked, strings.Join(unk, "; "))
		default:
			set("hat-folders", provePass, fmt.Sprintf("all %d declared hat folder(s) exist", len(f.Hats)))
		}
	}

	var owned []hatsconfig.Hat
	// hat-markers: every hat folder that exists carries this installation's marker for
	// that hat and class (a hat whose folder is absent or a link is hat-folders' finding).
	switch {
	case !got["root-marker"].ok():
		set("hat-markers", proveNotChecked, "the profiles root's marker is not valid (see root-marker)")
	case len(present) == 0:
		set("hat-markers", proveNotChecked, "no hat folder exists to check (see hat-folders)")
	default:
		var bad, unk []string
		for _, h := range present {
			dir := f.ProfileDir(h.Name, home)
			if uerr := unreadable(dir); uerr != nil {
				unk = append(unk, fmt.Sprintf("hat %q: cannot read inside %s: %v", h.Name, dir, uerr))
				continue
			}
			if uerr := unreadable(filepath.Join(dir, browser.ProfileMarkerName)); uerr != nil {
				unk = append(unk, fmt.Sprintf("hat %q: cannot read the marker in %s: %v", h.Name, dir, uerr))
				continue
			}
			st, perr := browser.ProfileOwnership(root, h.Name, h.Class, own)
			switch {
			case perr != nil:
				bad = append(bad, perr.Error())
			case st != "owned":
				bad = append(bad, fmt.Sprintf("hat %q: the folder is %s and carries no ownership marker (blackbird hats apply writes it)", h.Name, st))
			default:
				owned = append(owned, h)
			}
		}
		switch {
		case len(bad) > 0:
			set("hat-markers", proveFail, strings.Join(append(bad, unk...), "; "))
		case len(unk) > 0:
			set("hat-markers", proveNotChecked, strings.Join(unk, "; "))
		default:
			set("hat-markers", provePass, fmt.Sprintf("%d hat marker(s) carry this installation's id, hat and class", len(present)))
		}
	}

	// proxy-file: only if one is there, and then it must be this installation's.
	// A file of this installation is also compared, without writing, with what the
	// configuration renders now (f.ProxyFile, the one renderer).
	proxyPath := filepath.Join(filepath.Dir(path), hatsconfig.ProxyFileName)
	switch st, content, perr := f.CompareProxyFile(filepath.Dir(path)); {
	case st == "":
		set("proxy-file", proveNotChecked, perr.Error())
	case st == hatsconfig.ProxyFileAbsent:
		if _, rerr := f.ProxyFile(); rerr == nil {
			// apply does not write the file in this version ("proxy file generation" is
			// not available), so a configuration with a proxy section and no file is as
			// hats leaves it.
			set("proxy-file", provePass, "no proxy file is present; the configuration has a proxy section, but no command writes the file in this version")
		} else {
			set("proxy-file", provePass, "no proxy file is present (none is required: the configuration has no usable proxy section)")
		}
	case st == hatsconfig.ProxyFileOwn && perr != nil:
		set("proxy-file", proveNotChecked, proxyPath+" carries this installation's header, but the configuration's proxy section cannot be rendered to compare it: "+perr.Error())
	case st == hatsconfig.ProxyFileOwn && content == hatsconfig.ProxyFileUnwanted:
		set("proxy-file", proveFail, proxyPath+" is present although the configuration has no proxy: section (stale; blackbird hats does not remove it, so remove it yourself)")
	case st == hatsconfig.ProxyFileOwn && content == hatsconfig.ProxyFileStale:
		set("proxy-file", proveFail, proxyPath+" differs from what the current configuration renders (stale; it must be written again)")
	case st == hatsconfig.ProxyFileOwn:
		set("proxy-file", provePass, "the proxy file carries this installation's header and equals what the configuration renders")
	default:
		set("proxy-file", proveFail, perr.Error())
	}

	// policy: its state and owner, read only through the policyState seam.
	goos := a.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	owner := policyOwner(f)
	if goos != "darwin" {
		set("policy", proveNotChecked, "the machine-wide policy path exists only on macOS, not on "+goos)
		c := got["policy"]
		c.neutral = true
		got["policy"] = c
	} else {
		p := a.policyState()
		switch {
		case p.Err != nil && !policyShapeError(p.Err):
			set("policy", proveNotChecked, "cannot be read: "+p.Err.Error())
		case p.Err != nil:
			// A link, a folder or an oversized file: not a read that failed but a file hats refuses.
			set("policy", proveFail, "present but not a usable policy file: "+p.Err.Error()+"; blackbird hats would refuse to overwrite or remove it")
		case !p.Exists:
			set("policy", provePass, "no machine-wide policy file (it is optional; blackbird hats policy install writes it)")
		case p.RefusalFor(owner) != "":
			set("policy", proveFail, "present, "+p.RefusalFor(owner)+"; blackbird hats would refuse to overwrite or remove it")
		default:
			set("policy", provePass, "present, marked as owned by "+p.Owner+" (this installation)")
		}
	}

	// install-record, second half: whatever on disk is this installation's must be in
	// the record, because uninstall removes only what the record lists.
	if rec != nil {
		u := unrecorded(rec, f, home, root, got["root-marker"].ok(), owned, own)
		switch {
		case len(u.missing) > 0:
			set("install-record", proveFail, recPath+" does not list what is on disk and is this installation's; uninstall will not remove it: "+strings.Join(append(u.missing, u.twins...), "; "))
			c := got["install-record"]
			if len(u.twins) == 0 && len(u.unchecked) == 0 {
				c.kind, c.list = kindUnrecorded, append([]string(nil), u.missing...)
			}
			got["install-record"] = c
		case len(u.twins) > 0:
			set("install-record", proveFail, "a folder in the profiles root has the name of a declared or recorded hat folder except for letters' case; blackbird hats makes no such name, so it is not checked as this installation's and uninstall may leave it: "+strings.Join(u.twins, "; "))
		case len(u.unchecked) > 0:
			set("install-record", proveNotChecked, "cannot tell whether these folders in the profiles root are this installation's, so whether the record lists everything is not known: "+strings.Join(u.unchecked, "; "))
		}
	}

	// browser: found by the lookup launch uses.
	if bin, berr := browser.FindBinary(f.ToBrowserConfig(home)); berr != nil {
		set("browser", proveFail, berr.Error())
	} else {
		set("browser", provePass, "found at "+bin)
	}
	return finish()
}

// resolvedNote says where a path leads when a link is in it, and nothing otherwise: launch
// follows such links (/var is one on macOS), so prove follows them too and names the way.
func resolvedNote(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil || r == filepath.Clean(p) {
		return ""
	}
	return " (reached through a link; resolves to " + r + ")"
}

// unreadable returns the error when p exists and is not a link but cannot be opened for
// reading for want of permission. Opening for reading changes nothing.
func unreadable(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return err
		}
		return nil
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	h, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return err
		}
		return nil
	}
	h.Close()
	return nil
}

// policyShapeError reports whether err says that the policy file is not a regular file
// or is too large (a finding hats acts on), as opposed to an operating-system error from
// looking at or reading it (nothing is known): the latter are *fs.PathError.
func policyShapeError(err error) bool {
	var pe *fs.PathError
	return !errors.As(err, &pe)
}

// fileKind names what a file mode is, for a message.
func fileKind(m os.FileMode) string {
	switch {
	case m&os.ModeNamedPipe != 0:
		return "a named pipe"
	case m&os.ModeDevice != 0:
		return "a device"
	case m&os.ModeSocket != 0:
		return "a socket"
	case m.IsDir():
		return "a folder"
	}
	return "not a regular file"
}

// strayKind names what a non-regular marker is; a link is named as one.
func strayKind(m os.FileMode) string {
	if m&os.ModeSymlink != 0 {
		return "a link"
	}
	if k := fileKind(m); k != "not a regular file" {
		return k
	}
	return "something else"
}

// foldName is a name with letters' case removed the way a volume that ignores case may
// remove it: each letter lower-cased through its upper-case form (so the Kelvin sign and
// the long s become k and s), plus the full foldings that make several letters (ss, the
// f-ligatures). Names hats makes are ASCII (hat names are a-z, 0-9, - and _), and the
// canonical (normalization) equivalents of ASCII letters are only such single characters,
// so this covers them. It does not normalize non-ASCII names: a recorded folder name with
// a letter written composed against one written decomposed is not recognised as a twin,
// and hats writes no such record (see the troubleshooting entry for twins).
func foldName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\u00df', '\u1e9e':
			b.WriteString("ss")
		case '\ufb00':
			b.WriteString("ff")
		case '\ufb01':
			b.WriteString("fi")
		case '\ufb02':
			b.WriteString("fl")
		case '\ufb03':
			b.WriteString("ffi")
		case '\ufb04':
			b.WriteString("ffl")
		case '\ufb05', '\ufb06':
			b.WriteString("st")
		case '\u0130', '\u0131':
			b.WriteRune(r) // dotted and dotless i: a volume keeps them apart from i
		default:
			b.WriteRune(unicode.ToLower(unicode.ToUpper(r)))
		}
	}
	return b.String()
}

// unrecordedResult is what the walk over the profiles root found.
type unrecordedResult struct {
	missing   []string // this installation's, not in the record
	twins     []string // a folder named like a declared or recorded one except for case
	unchecked []string // a folder or marker that cannot be read: unknown, never "not ours"
}

// unrecorded lists what is on disk, is this installation's by the same ownership
// functions launch and uninstall use, and is not in the record: the root's marker, the
// marker of each declared hat that verified, and the marker of any other hat-<name>
// folder in the root that verifies. Folders are not required to be listed: apply
// records only what it made, so an existing empty root or a folder launch adopted has
// only its marker in the record.
func unrecorded(rec *hatsconfig.InstallRecord, f *hatsconfig.File, home, root string, rootOwned bool, owned []hatsconfig.Hat, own browser.Owner) unrecordedResult {
	var res unrecordedResult
	if !rootOwned {
		return res
	}
	listed := map[string]bool{}
	known := map[string]bool{} // folder names declared or recorded, exactly as spelled
	for _, m := range rec.Markers {
		listed[m] = true
		if filepath.Dir(filepath.Dir(m)) == filepath.Clean(root) {
			known[filepath.Base(filepath.Dir(m))] = true
		}
	}
	for _, d := range rec.Folders {
		if filepath.Dir(d) == filepath.Clean(root) {
			known[filepath.Base(d)] = true
		}
	}
	declared := map[string]bool{}
	for _, h := range f.Hats {
		declared[h.Name] = true
		known[browser.ManagedProfileDirName(h.Name)] = true
	}
	rm := filepath.Join(root, browser.RootMarkerName)
	if !listed[rm] {
		res.missing = append(res.missing, fmt.Sprintf("the profiles root %s (its marker %s)", root, rm))
	}
	for _, h := range owned {
		dir := f.ProfileDir(h.Name, home)
		if mp := filepath.Join(dir, browser.ProfileMarkerName); !listed[mp] {
			res.missing = append(res.missing, fmt.Sprintf("hat %q: %s (its marker %s)", h.Name, dir, mp))
		}
	}
	knownFold := map[string]string{}
	for k := range known {
		knownFold[foldName(k)] = k
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return res
	}
	for _, en := range entries {
		name := en.Name()
		// A twin is judged on the whole name, prefix included: "HAT-keep" is as much
		// hat-keep's twin as "hat-KEEP".
		if en.IsDir() && !known[name] {
			if k, ok := knownFold[foldName(name)]; ok {
				res.twins = append(res.twins, fmt.Sprintf("%s (differs from %s only in case)", filepath.Join(root, name), k))
			}
		}
		hat, ok := strings.CutPrefix(name, browser.ProfileDirPrefix)
		if !ok || hat == "" || !en.IsDir() {
			continue
		}
		if declared[hat] {
			continue
		}
		dir := filepath.Join(root, name)
		mp := filepath.Join(dir, browser.ProfileMarkerName)
		if uerr := unreadable(dir); uerr != nil {
			res.unchecked = append(res.unchecked, fmt.Sprintf("%s cannot be read: %v", dir, uerr))
			continue
		}
		if uerr := unreadable(mp); uerr != nil {
			res.unchecked = append(res.unchecked, fmt.Sprintf("%s cannot be read: %v", mp, uerr))
			continue
		}
		// A marker that is not a regular file (a pipe, a device, a link) is not a marker
		// and not nothing: whether this folder is ours is not known, and the file is not opened.
		if fi, lerr := os.Lstat(mp); lerr == nil && !fi.Mode().IsRegular() {
			res.unchecked = append(res.unchecked, fmt.Sprintf("%s is %s, not a regular file; it was not opened", mp, strayKind(fi.Mode())))
			continue
		}
		// hats makes only lower-case names, but a volume that ignores case lets a folder
		// spelled otherwise verify as the lower-case hat's, so both spellings are tried.
		names := []string{hat}
		if lower := strings.ToLower(hat); lower != hat {
			names = append(names, lower)
		}
	try:
		for _, n := range names {
			for _, class := range []string{"durable", "throwaway"} {
				st, perr := browser.ProfileOwnership(root, n, class, own)
				if perr != nil && errors.Is(perr, fs.ErrPermission) {
					res.unchecked = append(res.unchecked, fmt.Sprintf("%s cannot be read: %v", dir, perr))
					break try
				}
				if perr == nil && st == "owned" {
					if !listed[mp] {
						res.missing = append(res.missing, fmt.Sprintf("folder %s, not declared in the configuration (its marker %s)", dir, mp))
					}
					break try
				}
			}
		}
	}
	return res
}
