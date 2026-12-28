package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procInfo is one line of the process table.
type procInfo struct {
	PID int
	Cmd string
}

// parsePS reads the output of `ps -axo pid=,command=`.
func parsePS(out string) []procInfo {
	var res []procInfo
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.IndexAny(line, " \t")
		if i < 0 {
			continue
		}
		pid, err := strconv.Atoi(line[:i])
		if err != nil {
			continue
		}
		res = append(res, procInfo{PID: pid, Cmd: strings.TrimSpace(line[i:])})
	}
	return res
}

const udd = "--user-data-dir="

// userDataDir returns the folder a browser command line names, or "". The folder ends at the
// next " --" or at the end of the line.
func userDataDir(cmd string) string {
	i := strings.Index(cmd, udd)
	if i < 0 {
		return ""
	}
	rest := cmd[i+len(udd):]
	if j := strings.Index(rest, " --"); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest)
}

// isMainProcess says whether a browser command line is the main process: helper processes carry --type=.
func isMainProcess(cmd string) bool {
	return !strings.Contains(cmd, " --type=")
}

func listProcs() ([]procInfo, error) {
	out, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return nil, fmt.Errorf("cannot read the process table: %w", err)
	}
	return parsePS(string(out)), nil
}

// realDriver starts the blackbird program and the browser. Everything it makes is under workdir.
type realDriver struct {
	blackbird string
	browser   string
	workdir   string
	log       io.Writer
	procs     func() ([]procInfo, error)
	quitWait  time.Duration
	pollEvery time.Duration
	terminate func(pid int) error
	sigterm   func(pid int) error

	home, cfg, root string
}

var proofFlags = []string{"--use-mock-keychain", "--no-default-browser-check"}

func newRealDriver(blackbird, browser, workdir string, log io.Writer) *realDriver {
	return &realDriver{
		blackbird: blackbird, browser: browser, workdir: workdir, log: log,
		procs: listProcs, quitWait: 30 * time.Second,
		home: filepath.Join(workdir, "home"), cfg: filepath.Join(workdir, "config", "hats.yaml"),
		root: filepath.Join(workdir, "profiles"),
	}
}

func (d *realDriver) ProfilesRoot() string { return d.root }

func (d *realDriver) HatFolder(hat string) string { return filepath.Join(d.root, "hat-"+hat) }

func (d *realDriver) env() []string {
	env := []string{"HOME=" + d.home}
	for _, kv := range os.Environ() {
		switch {
		case strings.HasPrefix(kv, "HOME="):
		case strings.HasPrefix(kv, "PATH="), strings.HasPrefix(kv, "TMPDIR="), strings.HasPrefix(kv, "LANG="), strings.HasPrefix(kv, "LC_"), strings.HasPrefix(kv, "TZ="):
			env = append(env, kv)
		}
	}
	return env
}

func (d *realDriver) runBlackbird(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.blackbird, args...)
	cmd.Env = d.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("blackbird %s: %v: %s", strings.Join(args[:min(2, len(args))], " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Prepare writes a configuration with two durable hats and one throwaway hat, and runs apply.
func (d *realDriver) Prepare() error {
	for _, dir := range []string{d.home, filepath.Dir(d.cfg)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	id, err := randHex(16)
	if err != nil {
		return err
	}
	var flags []string
	for _, f := range proofFlags {
		flags = append(flags, strconv.Quote(f))
	}
	text := "schema_version: 2\n" +
		"installation_id: " + id + "\n" +
		"profiles_root: " + strconv.Quote(d.root) + "\n" +
		"default_hat: a\n" +
		"hats:\n" +
		"  - name: a\n    class: durable\n" +
		"  - name: b\n    class: durable\n" +
		"  - name: t\n    class: throwaway\n" +
		"  - name: u\n    class: durable\n" +
		"browser:\n" +
		"  binary_path: " + strconv.Quote(d.browser) + "\n" +
		"  launch_flags: [" + strings.Join(flags, ", ") + "]\n"
	if err := os.WriteFile(d.cfg, []byte(text), 0o600); err != nil {
		return err
	}
	return d.runBlackbird("hats", "apply", "--config", d.cfg)
}

func (d *realDriver) Launch(hat, url string) error {
	return d.runBlackbird("hats", "launch", hat, "--url", url, "--config", d.cfg)
}

// LaunchDirect starts the browser by itself on a folder. Only the controls use it.
func (d *realDriver) LaunchDirect(folder, url string) error {
	args := append([]string{udd + folder, "--no-first-run", "--disable-sync"}, proofFlags...)
	args = append(args, url)
	cmd := exec.Command(d.browser, args...)
	cmd.Env = d.env()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // a second start on a running folder hands over and exits
	return nil
}

// Running lists the folders of the main browser processes that run on a folder under the work folder.
func (d *realDriver) Running() ([]string, error) {
	ps, err := d.procs()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, p := range ps {
		dir := userDataDir(p.Cmd)
		if dir != "" && isMainProcess(p.Cmd) && strings.HasPrefix(dir, d.workdir+string(filepath.Separator)) {
			seen[dir] = true
		}
	}
	var res []string
	for k := range seen {
		res = append(res, k)
	}
	sort.Strings(res)
	return res, nil
}

// onFolder lists the processes of every kind that run on exactly this folder.
func (d *realDriver) onFolder(folder string) ([]procInfo, error) {
	ps, err := d.procs()
	if err != nil {
		return nil, err
	}
	var res []procInfo
	for _, p := range ps {
		if userDataDir(p.Cmd) == folder {
			res = append(res, p)
		}
	}
	return res, nil
}

// terminateScript asks the macOS application with the process id in argv[0] to quit the way the
// menu does. It names a process id only, never an application name, so it cannot reach another
// browser. In JavaScript for Automation a method with no arguments runs when its property is read:
// `app.terminate` sends the request and gives the boolean, and adding parentheses would call that boolean.
const terminateScript = `ObjC.import("AppKit");
function run(argv) {
  var pid = parseInt(argv[0], 10);
  if (!(pid > 0)) { throw new Error("no process id"); }
  var app = $.NSRunningApplication.runningApplicationWithProcessIdentifier(pid);
  if (app.isNil()) { throw new Error("no application with that process id"); }
  if (!app.terminate) { throw new Error("the application did not accept the request"); }
}`

func osTerminate(pid int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", terminateScript, strconv.Itoa(pid)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("normal quit of process %d: %v: %s", pid, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func osSignalTerm(pid int) error {
	pr, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return pr.Signal(syscall.SIGTERM)
}

func (d *realDriver) logf(format string, a ...any) {
	if d.log != nil {
		fmt.Fprintf(d.log, format+"\n", a...)
	}
}

// lockLeft says whether Chrome's lock file is still in the folder. The file is a symbolic link, so
// the link itself is looked at.
func lockLeft(folder string) bool {
	_, err := os.Lstat(filepath.Join(folder, "SingletonLock"))
	return err == nil
}

// waitStopped waits until no process is on the folder and the lock file is gone.
func (d *realDriver) waitStopped(folder string, wait time.Duration) (procsLeft int, lock bool, err error) {
	deadline := time.Now().Add(wait)
	for {
		left, err := d.onFolder(folder)
		if err != nil {
			return 0, false, err
		}
		lock = lockLeft(folder)
		if len(left) == 0 && !lock {
			return 0, false, nil
		}
		if !time.Now().Before(deadline) {
			return len(left), lock, nil
		}
		time.Sleep(d.poll())
	}
}

func (d *realDriver) poll() time.Duration {
	if d.pollEvery > 0 {
		return d.pollEvery
	}
	return 200 * time.Millisecond
}

// Quit asks the browser that runs on exactly this folder to quit the way a user does, and waits
// until no process is left on the folder and Chrome's lock file is gone. Only a process whose
// command line names this folder is asked. If the process does not go, it falls back to SIGTERM
// and logs that. It never deletes the lock file: a lock file left behind is an error, because
// the product refuses to work on such a folder and the proof must not hide that.
func (d *realDriver) Quit(folder string) error {
	ps, err := d.onFolder(folder)
	if err != nil {
		return err
	}
	terminate, sigterm := d.terminate, d.sigterm
	if terminate == nil {
		terminate = osTerminate
	}
	if sigterm == nil {
		sigterm = osSignalTerm
	}
	var mains []int
	for _, p := range ps {
		if isMainProcess(p.Cmd) {
			mains = append(mains, p.PID)
		}
	}
	for _, pid := range mains {
		if err := terminate(pid); err != nil {
			d.logf("quit: normal quit request for process %d failed: %v", pid, err)
		}
	}
	n, lock, err := d.waitStopped(folder, d.quitWait)
	if err != nil {
		return err
	}
	if n > 0 {
		d.logf("quit: %d process(es) did not leave after the normal quit within %v; falling back to SIGTERM", n, d.quitWait)
		ps, err := d.onFolder(folder)
		if err != nil {
			return err
		}
		for _, p := range ps {
			if isMainProcess(p.Cmd) {
				_ = sigterm(p.PID)
			}
		}
		n, lock, err = d.waitStopped(folder, d.quitWait)
		if err != nil {
			return err
		}
	}
	switch {
	case n > 0:
		return fmt.Errorf("the browser on one folder did not exit within %v after a normal quit and SIGTERM", d.quitWait)
	case lock:
		return fmt.Errorf("the browser on one folder has exited but its lock file SingletonLock is still there after %v; not removed by the proof", d.quitWait)
	}
	return nil
}

// QuitAll stops every browser this run started, with a hard stop at the end.
func (d *realDriver) QuitAll() {
	for round := 0; round < 2; round++ {
		ps, err := d.procs()
		if err != nil {
			return
		}
		sig := syscall.SIGTERM
		if round == 1 {
			sig = syscall.SIGKILL
		}
		signalled := false
		for _, p := range ps {
			dir := userDataDir(p.Cmd)
			if dir != "" && strings.HasPrefix(dir, d.workdir+string(filepath.Separator)) && (round == 1 || isMainProcess(p.Cmd)) {
				if pr, err := os.FindProcess(p.PID); err == nil {
					_ = pr.Signal(sig)
					signalled = true
				}
			}
		}
		if !signalled {
			return
		}
		time.Sleep(5 * time.Second)
	}
}

func (d *realDriver) HasContent(folder string) bool {
	ents, err := os.ReadDir(folder)
	return err == nil && len(ents) > 0
}

// EmptyCopy copies the regular files and folders of src to dst, then removes everything inside dst.
func (d *realDriver) EmptyCopy(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	err := filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil || rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case e.IsDir():
			return os.MkdirAll(target, 0o700)
		case e.Type().IsRegular():
			b, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil
			}
			return os.WriteFile(target, b, 0o600)
		}
		return nil
	})
	if err != nil {
		return err
	}
	ents, err := os.ReadDir(dst)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// Environment reads the operating system and browser versions.
func (d *realDriver) Environment() Env {
	e := Env{Browser: appName(d.browser)}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
			e.OSVersion = strings.TrimSpace(string(out))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, d.browser, "--version").Output(); err == nil {
		e.BrowserVersion = strings.TrimSpace(string(out))
	}
	return e
}

// appName gives the application's name from a path inside an .app bundle, else the file name.
func appName(path string) string {
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if strings.HasSuffix(part, ".app") {
			return strings.TrimSuffix(part, ".app")
		}
	}
	return filepath.Base(path)
}

func lookPath(name string) (string, error) { return exec.LookPath(name) }

// Remove runs `blackbird hats remove` on one durable hat, without asking.
func (d *realDriver) Remove(hat string) error {
	return d.runBlackbird("hats", "remove", hat, "--yes", "--config", d.cfg)
}

// Uninstall runs `blackbird hats uninstall`.
func (d *realDriver) Uninstall() error {
	return d.runBlackbird("hats", "uninstall", "--config", d.cfg)
}

// WriteForeign writes a file of ours, which hats did not make, in the profiles root, beside the hat folders.
func (d *realDriver) WriteForeign(name, content string) (string, error) {
	p := filepath.Join(d.root, name)
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, []byte(content), 0o600)
}

func (d *realDriver) ReadFile(path string) (string, bool) {
	b, err := os.ReadFile(path)
	return string(b), err == nil
}

func (d *realDriver) Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// RemoveAll deletes a folder. Only the control uses it, to imitate a faulty remove.
func (d *realDriver) RemoveAll(path string) error { return os.RemoveAll(path) }
