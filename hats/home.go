package hats

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"
)

// This file is the one place in this package that touches the network, and only to hand the
// listeners that the hatshome package opened (loopback only) to the page's own process. It
// makes no outgoing connection; TestDocsNoNetworkingImport checks that.

// pageWord is the internal word the page's own process is started with. It is not part
// of the usage text: nobody types it.
const pageWord = "serve-page"

// readyLine is what the page's process says on standard output once it is serving.
const readyLine = "ready"

// pageStartup is what the parent sends the page's process on standard input. Neither
// the page's name nor the ticket is ever in a command line or in the environment.
type pageStartup struct {
	Name      string `json:"name"`
	Ticket    string `json:"ticket"`
	Opener    string `json:"opener"`
	Listeners int    `json:"listeners"`
	// Hat is the hat the browser is started in for this page. The page shows it, and
	// its ticket is bound to it.
	Hat string `json:"hat"`
}

const maxStartupBytes = 4096

// defaultReadyTimeout is how long the parent waits for the page's process to be ready.
const defaultReadyTimeout = 10 * time.Second

// defaultPageCommand returns the command that runs the page's process for the configuration
// at cfgPath: this program again, with the internal word. Tests replace it.
func defaultPageCommand(cfgPath string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, "hats", pageWord, "--config", cfgPath), nil
}

// chooseHat picks the hat `home` opens: the one named, else the default hat if it is
// durable, else the first durable hat.
func chooseHat(f *hatsconfig.File, named string) (string, error) {
	class := func(n string) (string, bool) {
		for _, h := range f.Hats {
			if h.Name == n {
				return h.Class, true
			}
		}
		return "", false
	}
	if named != "" {
		c, ok := class(named)
		switch {
		case !ok:
			return "", fmt.Errorf("unknown hat %q; configured hats: %s", named, strings.Join(hatNames(f), ", "))
		case c != hatsconfig.ClassDurable:
			return "", fmt.Errorf("%q is a throwaway hat: its data is deleted at every launch, so the hats page is never opened in it. Name a durable hat", named)
		}
		return named, nil
	}
	if c, ok := class(f.DefaultHat); ok && c == hatsconfig.ClassDurable {
		return f.DefaultHat, nil
	}
	for _, h := range f.Hats {
		if h.Class == hatsconfig.ClassDurable {
			return h.Name, nil
		}
	}
	return "", errors.New("there is no durable hat to open the page in. Add one: blackbird hats add NAME --class durable")
}

// cmdHome starts the hats page and opens it in a durable hat. A second run while a page
// is running starts another page: each has its own address and ticket, and each stops 15
// minutes after its last page tab is closed (an open tab counts as use: it asks every minute),
// after 12 hours at the latest, or after 2 minutes if the browser never opened it.
func (a *app) cmdHome(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("home", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) > 1 {
		fmt.Fprintf(stderr, "blackbird hats home: expected at most one hat name, got %d\n\n%s", len(pos), usageText)
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats home: refusing to run as root: the page would change your configuration and start the browser as root. Run it as your own user\n")
		return 1
	}
	f, home, ok := a.load("home", path, stderr)
	if !ok {
		return 1
	}
	named := ""
	if len(pos) == 1 {
		named = pos[0]
	}
	hat, err := chooseHat(f, named)
	if err != nil {
		fmt.Fprintf(stderr, "blackbird hats home: %v\n", err)
		return 1
	}
	cfg := f.ToBrowserConfig(home)
	if err := a.checkRoot(cfg, f); err != nil {
		fmt.Fprintf(stderr, "blackbird hats home: %v\n", err)
		return 1
	}
	if _, err := a.startPage(path, cfg, hat); err != nil {
		fmt.Fprintf(stderr, "blackbird hats home: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "the hats page is open in hat %q\nit stops 15 minutes after its last page tab is closed (an open tab counts as use), after 12 hours at the latest, or after 2 minutes if the browser never opened it; run this command again to start a new one\n", hat)
	return 0
}

// checkRoot refuses a profiles root launch would refuse.
func (a *app) checkRoot(cfg browser.Config, f *hatsconfig.File) error {
	if _, err := browser.CheckManagedRoot(cfg.ManagedRoot, f.Owner(cfg.AdoptLegacyMarkers)); err != nil {
		return fmt.Errorf("the profiles folder cannot be used: %v", err)
	}
	return nil
}

// errBrowserStart marks a failure of the browser itself, as opposed to the page.
var errBrowserStart = errors.New("the browser did not start")

// startPage opens the loopback listeners, starts the page's process with them, and then
// starts the browser in the given hat with the opener file. It returns the process id of
// the page's process. On any failure after the process started, the process is stopped
// and the opener file removed.
func (a *app) startPage(cfgPath string, cfg browser.Config, hat string) (int, error) {
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs // the page's process changes to / and must not lose a relative path
	}
	lns, err := hatshome.Listen()
	if err != nil {
		return 0, fmt.Errorf("the hats page could not be started: %w", err)
	}
	closeListeners := func() {
		for _, l := range lns {
			_ = l.Close()
		}
	}
	defer closeListeners()
	port, err := hatshome.Port(lns)
	if err != nil {
		return 0, err
	}
	name, err := hatshome.NewName()
	if err != nil {
		return 0, err
	}
	ticket, err := hatshome.NewTicket()
	if err != nil {
		return 0, err
	}
	opener, err := hatshome.WriteOpener(hatshome.Address(name, port, ticket))
	if err != nil {
		return 0, fmt.Errorf("the hats page could not be started: %w", err)
	}
	pid, err := a.startPageProcess(cfgPath, lns, pageStartup{Name: name, Ticket: ticket, Opener: opener, Listeners: len(lns), Hat: hat})
	if err != nil {
		hatshome.RemoveOpener(opener)
		return 0, err
	}
	if a.onPage != nil {
		a.onPage(pid, opener)
	}
	// The browser gets the path of the opener file, never the address.
	if err := a.launchBrowser(context.Background(), cfgPath, cfg, browser.Deps{PolicyPath: a.policyPath}, hat, opener); err != nil {
		stopProcess(pid)
		hatshome.RemoveOpener(opener)
		return 0, fmt.Errorf("%w: %s (the hats page it was to open was stopped)", errBrowserStart, oneLine(err.Error()))
	}
	return pid, nil
}

// startPageProcess starts the page's process with the listeners as its descriptors 3 and
// 4 and the startup data on standard input, and returns when it says it is ready.
func (a *app) startPageProcess(cfgPath string, lns []net.Listener, su pageStartup) (int, error) {
	mk := a.pageCmdFn
	if mk == nil {
		mk = defaultPageCommand
	}
	cmd, err := mk(cfgPath)
	if err != nil {
		return 0, fmt.Errorf("the hats page could not be started: %w", err)
	}
	var files []*os.File
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for _, l := range lns {
		tl, ok := l.(*net.TCPListener)
		if !ok {
			return 0, errors.New("the hats page could not be started: a listener is not a TCP listener")
		}
		f, err := tl.File()
		if err != nil {
			return 0, fmt.Errorf("the hats page could not be started: %w", err)
		}
		files = append(files, f)
	}
	cmd.ExtraFiles = files
	cmd.Stderr = nil // the null device
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("the hats page could not be started: %w", err)
	}
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	fail := func(why string) (int, error) {
		stopProcess(pid)
		<-exited
		return 0, errors.New("the hats page could not be started: " + why)
	}
	b, _ := json.Marshal(su)
	if _, err := in.Write(append(b, '\n')); err != nil {
		return fail("the page's process did not take its settings")
	}
	_ = in.Close()
	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		got <- strings.TrimSpace(line)
	}()
	timeout := a.readyTimeout
	if timeout <= 0 {
		timeout = defaultReadyTimeout
	}
	select {
	case line := <-got:
		if line != readyLine {
			return fail("the page's process stopped before it was ready")
		}
	case <-time.After(timeout):
		return fail("the page's process was not ready in time")
	}
	return pid, nil
}

// launchSettleWait is how long a launch that would make a missing hat folder waits for an
// apply that holds the install record lock. A variable so a test can shorten it.
var launchSettleWait = 5 * time.Second

// settleBeforeLaunch lets a running apply (or remove, or uninstall) finish before a launch
// that would have to create the hat's folder looks at it: when the folder is missing it
// waits for the record lock for at most launchSettleWait and lets it go again at once, so
// that the launch then finds the folder apply made, instead of making an unrecorded one
// beside it. It changes nothing that is recorded or adopted and never makes launch fail.
// The window that stays: a command that starts after the lock was let go and before
// launch makes the folder.
func (a *app) settleBeforeLaunch(configPath string, cfg browser.Config, hat string) {
	if _, err := os.Lstat(filepath.Join(cfg.ManagedRoot, browser.ManagedProfileDirName(hat))); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if un, err := hatsconfig.LockInstallRecordUntil(hatsconfig.InstallRecordPath(configPath), time.Now().Add(launchSettleWait)); err == nil {
		un()
	}
}

// launchBrowser opens a hat; tests replace launchFn. It is the one place the hats page's
// launch, `home` and `launch` with start_page: hats go through, and it first lets a
// running apply finish (settleBeforeLaunch). The plain `launch` command calls
// settleBeforeLaunch itself, since it calls browser.Launch directly.
func (a *app) launchBrowser(ctx context.Context, configPath string, cfg browser.Config, d browser.Deps, hat, url string) error {
	a.settleBeforeLaunch(configPath, cfg, hat)
	if a.launchFn != nil {
		return a.launchFn(ctx, cfg, d, hat, url)
	}
	return browser.Launch(ctx, cfg, d, hat, url)
}

// stopProcess asks the process with exactly this id to stop, and kills it if it does not.
func stopProcess(pid int) {
	if pid <= 1 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// cmdServePage is the page's own process: it takes the listeners from descriptors 3 and
// 4, the page's name, ticket and opener path from standard input, serves the page, and
// stops when the page's limits say so or when it is signalled. It is not for people.
func (a *app) cmdServePage(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse(pageWord, args, stderr, nil)
	if !ok || len(pos) != 0 {
		return 2
	}
	if a.euid() == 0 {
		fmt.Fprint(stderr, "blackbird hats: refusing to run as root\n")
		return 1
	}
	if a.isTerminal != nil && a.isTerminal() {
		fmt.Fprint(stderr, "blackbird hats: this word is used by `blackbird hats home` and is not for people\n")
		return 2
	}
	line, err := bufio.NewReader(io.LimitReader(a.stdin, maxStartupBytes)).ReadString('\n')
	if err != nil {
		fmt.Fprint(stderr, "blackbird hats: no startup data\n")
		return 1
	}
	var su pageStartup
	dec := json.NewDecoder(strings.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&su); err != nil || su.Listeners < 1 || su.Listeners > 2 {
		fmt.Fprint(stderr, "blackbird hats: bad startup data\n")
		return 1
	}
	_ = os.Chdir("/") // do not hold the folder the page was started in
	var lns []net.Listener
	for i := 0; i < su.Listeners; i++ {
		f := os.NewFile(uintptr(3+i), "listener")
		l, err := net.FileListener(f)
		// FileListener duplicates the descriptor; the original must not stay open,
		// or the browser started later by this process would inherit it.
		_ = f.Close()
		if err != nil {
			fmt.Fprint(stderr, "blackbird hats: no listener\n")
			return 1
		}
		lns = append(lns, l)
	}
	srv, err := hatshome.New(hatshome.Options{
		Listeners:  lns,
		Name:       su.Name,
		Ticket:     su.Ticket,
		Hat:        su.Hat,
		Backend:    newPageBackend(a, path),
		OpenerPath: su.Opener,
	})
	if err != nil {
		for _, l := range lns {
			_ = l.Close()
		}
		fmt.Fprintf(stderr, "blackbird hats: %v\n", err)
		return 1
	}
	if _, err := fmt.Fprintln(stdout, readyLine); err != nil {
		hatshome.RemoveOpener(su.Opener)
		return 1
	}
	// From here nothing is written to the terminal or the parent's pipe, and the
	// browser this process starts must not hold them either.
	if dn, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil && stdout == io.Writer(os.Stdout) {
		os.Stdout, os.Stderr = dn, dn
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := srv.Serve(ctx); err != nil {
		return 1
	}
	return 0
}
