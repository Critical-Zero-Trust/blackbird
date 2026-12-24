package hats

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsedit"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"
)

// pageBackend joins the hats page to the editing package, the configuration and the
// launcher. It is the only code that knows both sides.
//
// What the page can ask for is what hatshome.Backend lists: a hat name to open, and
// changes to labels, colours, the default hat, the start page and a new hat. It cannot
// give a URL, a flag, a path or a class change for a hat that exists; Launch takes a
// name and nothing else, and always passes an empty URL.
type pageBackend struct {
	a    *app
	path string

	// turn lets one change at a time through; the editor locks the file as well. It is a
	// channel, not a mutex, so that a change can give up waiting for its turn at its
	// deadline (see takeTurn).
	turn     chan struct{}
	turnOnce sync.Once

	// launchTurn keeps launches one at a time, apart from changes: listing and launching
	// never wait for a change, so that a change that is waiting for the folder's lock
	// must not make the page unable to show or open its hats. Like turn it is a channel,
	// so that a launch can give up at its deadline or when its client has gone.
	launchTurn     chan struct{}
	launchTurnOnce sync.Once
}

// afterLaunchTurn is a test seam: it runs when a launch has just been given its turn.
var afterLaunchTurn func()

// errLaunchBusy is what a launch answers when its turn did not come in time: it was not
// started, and is not started afterwards.
var errLaunchBusy = hatshome.NewError(hatshome.ErrRefused, "The page is still opening other hats. This one was not opened. Try again in a moment.")

// takeLaunchTurn waits for the turn to start a launch, no later than until and no longer
// than ctx lives (the client leaving ends the request). A launch that has the turn is
// finished whatever happens to the client afterwards; one that does not is never started.
func (b *pageBackend) takeLaunchTurn(ctx context.Context, until time.Time) (release func(), err error) {
	b.launchTurnOnce.Do(func() { b.launchTurn = make(chan struct{}, 1) })
	release = func() { <-b.launchTurn }
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	t := time.NewTimer(time.Until(until))
	defer t.Stop()
	select {
	case b.launchTurn <- struct{}{}:
		if afterLaunchTurn != nil {
			afterLaunchTurn()
		}
		if ctx.Err() != nil { // the turn came as the client left
			release()
			return nil, ctx.Err()
		}
		return release, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, errLaunchBusy
	}
}

// errBusy is what a change answers when its turn did not come before its deadline: it
// was not written, and is not written afterwards.
var errBusy = hatshome.NewError(hatshome.ErrRefused, "The page is still saving an earlier change. This one was not saved. Try again in a moment.")

// takeTurn waits for the turn to make a change, no later than until, and returns the
// function that gives it back; ok is false when the deadline came first. The deadline is
// the request's, taken when the request arrived, so the time spent waiting for earlier
// changes counts against the same limit as the time spent waiting for the folder's lock.
func (b *pageBackend) takeTurn(until time.Time) (release func(), ok bool) {
	b.turnOnce.Do(func() { b.turn = make(chan struct{}, 1) })
	release = func() { <-b.turn }
	select {
	case b.turn <- struct{}{}:
		return release, true
	default:
	}
	t := time.NewTimer(time.Until(until))
	defer t.Stop()
	select {
	case b.turn <- struct{}{}:
		return release, true
	case <-t.C:
		return nil, false
	}
}

func newPageBackend(a *app, path string) *pageBackend { return &pageBackend{a: a, path: path} }

var _ hatshome.Backend = (*pageBackend)(nil)

// pageLockBudget is the longest one page request waits for locks, for all of them
// together (the edit's and then the apply's). The page's server gives up on a request
// after 30 seconds and the page then shows no answer at all, so the budget is well
// inside that. The command line may wait longer. A variable so a test can shorten it.
var pageLockBudget = 10 * time.Second

func (b *pageBackend) editor(until time.Time) (*hatsedit.Editor, error) {
	home, err := b.a.home()
	if err != nil {
		return nil, hatshome.NewError(hatshome.ErrRefused, "The home folder could not be found, so the configuration cannot be read.")
	}
	return &hatsedit.Editor{Path: b.path, Home: home, LockUntil: until}, nil
}

// stateOf turns a snapshot into what the page shows.
func stateOf(s hatsedit.Snapshot, notices ...string) hatshome.State {
	st := hatshome.State{
		Revision:   s.Revision,
		DefaultHat: s.File.DefaultHat,
		StartPage:  s.File.EffectiveStartPage(),
		Notices:    notices,
	}
	for _, h := range s.File.Hats {
		st.Hats = append(st.Hats, hatshome.Hat{Name: h.Name, Label: h.DisplayName, Color: h.ThemeColor, Class: h.Class})
	}
	return st
}

// List reads the configuration, checks it the way every command does, and returns it.
func (b *pageBackend) List() (hatshome.State, error) {
	return b.list()
}

func (b *pageBackend) list() (hatshome.State, error) {
	home, err := b.a.home()
	if err != nil {
		return hatshome.State{}, hatshome.NewError(hatshome.ErrRefused, "The home folder could not be found, so the configuration cannot be read.")
	}
	snap, err := hatsedit.Read(b.path)
	if err != nil {
		return hatshome.State{}, mapEditError(err, b.path)
	}
	if err := snap.File.Validate(home); err != nil {
		return hatshome.State{}, hatshome.NewError(hatshome.ErrRefused, "The configuration is not valid. Run `blackbird hats plan` in a terminal to see why.")
	}
	return stateOf(snap), nil
}

// Launch opens the named hat. The context of the request is not used for the browser:
// the browser must outlive the request, and exec.CommandContext would kill it when the
// request ends. No URL is passed, so the hat opens on Chrome's own page.
func (b *pageBackend) Launch(ctx context.Context, hat string) ([]string, error) {
	until := time.Now().Add(pageLockBudget) // from the request's arrival, not from its turn
	release, err := b.takeLaunchTurn(ctx, until)
	if err != nil {
		return nil, err
	}
	defer release()
	f, home, err := b.loadValid()
	if err != nil {
		return nil, err
	}
	cfg := f.ToBrowserConfig(home)
	if _, err := browser.CheckManagedRoot(cfg.ManagedRoot, f.Owner(false)); err != nil {
		return nil, hatshome.NewError(hatshome.ErrRefused, "The profiles folder cannot be used: "+oneLine(err.Error()))
	}
	if _, found := cfg.Hat(hat); !found {
		return nil, hatshome.NewError(hatshome.ErrUnknownHat, "There is no such hat.")
	}
	var notices []string // this launch's own, so that no other launch can take them
	if err := b.a.launchBrowser(context.Background(), b.path, cfg, browser.Deps{PolicyPath: b.a.policyPath, Notice: func(msg string) { notices = append(notices, clipRunes(msg, 250)) }}, hat, ""); err != nil {
		return nil, errors.New(oneLine(err.Error()))
	}
	return notices, nil
}

func (b *pageBackend) loadValid() (*hatsconfig.File, string, error) {
	home, err := b.a.home()
	if err != nil {
		return nil, "", hatshome.NewError(hatshome.ErrRefused, "The home folder could not be found.")
	}
	f, err := hatsconfig.Load(b.path)
	if err != nil {
		return nil, "", hatshome.NewError(hatshome.ErrRefused, "The configuration could not be read. Run `blackbird hats plan` in a terminal to see why.")
	}
	if err := f.Validate(home); err != nil {
		return nil, "", hatshome.NewError(hatshome.ErrRefused, "The configuration is not valid. Run `blackbird hats plan` in a terminal to see why.")
	}
	return f, home, nil
}

// Add adds a hat, then does what `blackbird hats apply` does if apply was run before,
// so that the hat has its folder and marker and is recorded for uninstall.
func (b *pageBackend) Add(rev string, h hatshome.NewHat) (hatshome.State, error) {
	until := time.Now().Add(pageLockBudget)
	release, ok := b.takeTurn(until)
	if !ok {
		return hatshome.State{}, errBusy
	}
	defer release()
	ed, err := b.editor(until)
	if err != nil {
		return hatshome.State{}, err
	}
	snap, err := ed.Add(rev, hatsedit.NewHat{Name: h.Name, Class: h.Class, DisplayName: h.Label, ThemeColor: h.Color})
	if err != nil {
		return hatshome.State{}, mapEditError(err, b.path)
	}
	var notices []string
	// The failure comes first and is short, so that it arrives whole.
	if msg, next := b.a.applyIfRecordedUntil(b.path, until); msg != "" {
		notices = append(notices, "The hat was added, but its folder could not be made. Run `"+b.a.progForPage()+" hats "+next+b.a.cfgArgForPage(b.path)+"` in a terminal. Reason: "+clipRunes(msg, 90))
	}
	notices = append(notices, b.pageNotice(snap.Notice)...)
	return stateOf(snap, notices...), nil
}

// Edit changes a hat's label and/or colour.
func (b *pageBackend) Edit(rev, hat string, label, color *string) (hatshome.State, error) {
	until := time.Now().Add(pageLockBudget)
	release, ok := b.takeTurn(until)
	if !ok {
		return hatshome.State{}, errBusy
	}
	defer release()
	ed, err := b.editor(until)
	if err != nil {
		return hatshome.State{}, err
	}
	snap, err := ed.Edit(rev, hat, hatsedit.HatChange{DisplayName: label, ThemeColor: color})
	if err != nil {
		return hatshome.State{}, mapEditError(err, b.path)
	}
	return stateOf(snap, b.pageNotice(snap.Notice)...), nil
}

// SetDefault makes a hat the default hat.
func (b *pageBackend) SetDefault(rev, hat string) (hatshome.State, error) {
	until := time.Now().Add(pageLockBudget)
	release, ok := b.takeTurn(until)
	if !ok {
		return hatshome.State{}, errBusy
	}
	defer release()
	ed, err := b.editor(until)
	if err != nil {
		return hatshome.State{}, err
	}
	snap, err := ed.SetDefault(rev, hat)
	if err != nil {
		return hatshome.State{}, mapEditError(err, b.path)
	}
	return stateOf(snap, b.pageNotice(snap.Notice)...), nil
}

// SetStartPage sets start_page.
func (b *pageBackend) SetStartPage(rev, value string) (hatshome.State, error) {
	until := time.Now().Add(pageLockBudget)
	release, ok := b.takeTurn(until)
	if !ok {
		return hatshome.State{}, errBusy
	}
	defer release()
	ed, err := b.editor(until)
	if err != nil {
		return hatshome.State{}, err
	}
	snap, err := ed.SetStartPage(rev, value)
	if err != nil {
		return hatshome.State{}, mapEditError(err, b.path)
	}
	return stateOf(snap, b.pageNotice(snap.Notice)...), nil
}

func joinNotice(a, b string) string { return strings.TrimSpace(a + " " + b) }

// pageNotice turns the editor's notice into one for the page: the configuration's folder
// is removed from the file names, so the warning at its start is followed by short names.
func (b *pageBackend) pageNotice(n string) []string {
	if n == "" {
		return nil
	}
	if t, err := filepath.EvalSymlinks(b.path); err == nil {
		if abs, err := filepath.Abs(t); err == nil {
			n = strings.ReplaceAll(n, filepath.Dir(abs)+string(os.PathSeparator), "")
		}
	}
	return []string{n}
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// applyIfRecorded runs `blackbird hats apply` when an install record exists, which
// means apply was run before and the user keeps folders and markers in step with the
// configuration. Without a record nothing is done: launch makes the hat's folder when
// the hat is first opened, exactly as for a hat the user wrote into the file by hand.
// It returns "" when all is well or nothing was due, else one plain sentence.
// next is the word of the command that helps when msg is not empty ("apply" or "doctor").
func (a *app) applyIfRecorded(path string) (msg, next string) {
	return a.applyIfRecordedUntil(path, time.Time{})
}

// applyIfRecordedUntil is applyIfRecorded that waits for the record lock no later than
// until (zero: the usual wait). The apply requires the record to exist once the lock is
// held: if it is gone by then (uninstall ran meanwhile) nothing is done.
func (a *app) applyIfRecordedUntil(path string, until time.Time) (msg, next string) {
	recPath := hatsconfig.InstallRecordPath(path)
	switch _, err := hatsconfig.LoadInstallRecord(recPath); {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		return "", ""
	default:
		// apply refuses to run over a record it cannot read, so it is no help here.
		return "the install record is damaged (" + clipRunes(oneLine(errText(err)), 90) + ").", "doctor"
	}
	var out, er strings.Builder
	if rc := a.applyCmd([]string{"--config", path}, &out, &er, applyOpts{requireRecord: true, lockUntil: until}); rc != 0 {
		msg := oneLine(strings.TrimPrefix(strings.TrimSpace(er.String()), "blackbird hats apply:"))
		if msg == "" {
			msg = "apply failed."
		}
		return msg, "apply"
	}
	return "", ""
}

// cfgArg is " --config 'PATH'" (quoted for a shell) when the configuration is not the
// default one, else "": a command that is printed must act on the file that was meant.
func (a *app) cfgArg(path string) string {
	if d, err := a.defaultConfig(); err == nil && d == path {
		return ""
	}
	return " --config " + shellQuote(path)
}

// cfgArgForPage is cfgArg for a command shown on the page. The page shows the home folder
// as "~" inside what it displays, which a shell does not expand inside quotes, so a path under the
// home folder is written "$HOME/..." in double quotes (escaped), which works when pasted.
func (a *app) cfgArgForPage(path string) string {
	c := a.cfgArg(path)
	if c == "" {
		return ""
	}
	home, err := a.home()
	if err != nil || home == "" || !strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return c
	}
	rest := strings.TrimPrefix(path, home)
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	return ` --config "$HOME` + r.Replace(rest) + `"`
}

// progForPage is prog for a command shown on the page: a full path under the home folder
// is written "$HOME/..." in double quotes (escaped), because the page shows the home
// folder as "~", which a shell does not expand inside quotes.
func (a *app) progForPage() string {
	p := a.prog()
	home, err := a.home()
	if err != nil || home == "" {
		return p
	}
	unq := p
	if strings.HasPrefix(p, "'") && strings.HasSuffix(p, "'") && len(p) >= 2 {
		unq = strings.ReplaceAll(p[1:len(p)-1], `'\''`, "'")
	}
	if !strings.HasPrefix(unq, home+string(os.PathSeparator)) {
		return p
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")
	return `"$HOME` + r.Replace(strings.TrimPrefix(unq, home)) + `"`
}

// shellQuote quotes s for sh and zsh.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@%") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ---- error mapping ---------------------------------------------------------

// editSentence returns the page's error kind and one plain sentence for a refusal of the
// editing package. The sentence names the file by its base name only and never a folder.
// The same sentence is printed by the terminal commands.
func editSentence(err error, path string) (kind error, msg string) {
	file := filepath.Base(path)
	var ee *hatsedit.Error
	detail := ""
	if errors.As(err, &ee) {
		detail = oneLine(ee.Msg)
	}
	switch {
	case errors.Is(err, hatsedit.ErrStale):
		return hatshome.ErrStale, ""
	case errors.Is(err, hatsedit.ErrUnknownHat):
		return hatshome.ErrUnknownHat, "There is no such hat."
	case errors.Is(err, hatsedit.ErrExists):
		return hatshome.ErrInvalid, "A hat with that name already exists."
	case errors.Is(err, hatsedit.ErrInvalid):
		return hatshome.ErrInvalid, "That change is not allowed: " + sentenceEnd(detail)
	case errors.Is(err, hatsedit.ErrConflict):
		return hatshome.ErrRefused, "A folder with that name is already in the profiles folder and cannot be used for a hat of that kind: " + sentenceEnd(detail)
	case errors.Is(err, hatsedit.ErrLocked):
		return hatshome.ErrRefused, "Another program is changing the configuration right now. Try again in a moment."
	case errors.Is(err, hatsedit.ErrNotLoadable):
		return hatshome.ErrRefused, "The configuration file " + file + " does not load: " + sentenceEnd(detail) + " Run `blackbird hats plan` in a terminal to see why."
	case errors.Is(err, hatsedit.ErrMismatch):
		return hatshome.ErrRefused, "The change could not be made safely, so nothing was written. Edit " + file + " by hand."
	case errors.Is(err, hatsedit.ErrUnsafe):
		lines := ""
		if ee != nil && len(ee.Lines) > 0 {
			parts := make([]string, 0, len(ee.Lines))
			for i, l := range ee.Lines {
				if i == 8 {
					parts = append(parts, "...")
					break
				}
				parts = append(parts, fmt.Sprint(l))
			}
			if len(ee.Lines) == 1 {
				lines = " Look at line " + parts[0] + " of " + file + "."
			} else {
				lines = " Look at lines " + strings.Join(parts, ", ") + " of " + file + "."
			}
		}
		return hatshome.ErrRefused, "This change was not made, because the file cannot be edited safely at that place: " + sentenceEnd(detail) + lines + " Make the change by hand in " + file + ", then run `blackbird hats plan` to check it."
	}
	return nil, ""
}

func sentenceEnd(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "no reason was given."
	}
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// mapEditError turns an editing error into the page's error.
func mapEditError(err error, path string) error {
	kind, msg := editSentence(err, path)
	if kind == nil {
		if errors.Is(err, os.ErrNotExist) {
			return hatshome.NewError(hatshome.ErrRefused, "There is no configuration file. Run `blackbird hats setup` in a terminal.")
		}
		return hatshome.NewError(hatshome.ErrRefused, "The configuration could not be changed: "+clipRunes(oneLine(errText(err)), 150)+".")
	}
	return hatshome.NewError(kind, msg)
}

// printEditError prints a refusal of the editing package for a terminal command and
// returns the exit code: 1, because the command was understood and could not be done.
func printEditError(w io.Writer, cmd, path string, err error) int {
	_, msg := editSentence(err, path)
	if msg == "" {
		if errors.Is(err, hatsedit.ErrStale) {
			msg = "the configuration changed while this command ran; nothing was written. Run it again."
		} else {
			msg = oneLine(err.Error())
		}
	}
	fmt.Fprintf(w, "blackbird hats %s: %s\n", cmd, msg)
	return 1
}
