package hats

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsedit"
)

// editorFor returns the editor for the configuration at path, after the checks every
// changing command makes: not root, and a configuration that loads and validates.
func (a *app) editorFor(cmd, path string, stderr io.Writer) (*hatsedit.Editor, bool) {
	if a.euid() == 0 {
		fmt.Fprintf(stderr, "blackbird hats %s: refusing to run as root: it would change your configuration as root. Run it as your own user\n", cmd)
		return nil, false
	}
	_, home, ok := a.load(cmd, path, stderr)
	if !ok {
		return nil, false
	}
	return &hatsedit.Editor{Path: path, Home: home}, true
}

func printNotice(w io.Writer, cmd, notice string) {
	if notice != "" {
		fmt.Fprintf(w, "blackbird hats %s: note: %s\n", cmd, notice)
	}
}

// cmdAdd adds a hat to the configuration and, when apply was run before, brings the
// folders and markers in step, so that the hat can be opened at once.
func (a *app) cmdAdd(args []string, stdout, stderr io.Writer) int {
	var class, label, color string
	var makeDefault bool
	path, pos, ok := a.parse("add", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&class, "class", "", "")
		fs.StringVar(&label, "label", "", "")
		fs.StringVar(&color, "color", "", "")
		fs.BoolVar(&makeDefault, "default", false, "")
	})
	if !ok {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintf(stderr, "blackbird hats add: expected one hat name\n\n%s", usageText)
		return 2
	}
	if class == "" {
		fmt.Fprintf(stderr, "blackbird hats add: --class is required: durable or throwaway\n\n%s", usageText)
		return 2
	}
	name := pos[0]
	ed, ok := a.editorFor("add", path, stderr)
	if !ok {
		return 1
	}
	snap, err := ed.Add("", hatsedit.NewHat{Name: name, Class: class, DisplayName: label, ThemeColor: color})
	if err != nil {
		return printEditError(stderr, "add", path, err)
	}
	notice := snap.Notice
	if makeDefault {
		s2, err := ed.SetDefault(snap.Revision, name)
		if err != nil {
			fmt.Fprintf(stdout, "added hat %q, but it is not the default hat yet\n", name)
			printNotice(stderr, "add", notice)
			return printEditError(stderr, "add", path, err)
		}
		notice = joinNotice(notice, s2.Notice)
	}
	fmt.Fprintf(stdout, "added hat %q (%s)", name, class)
	if makeDefault {
		fmt.Fprint(stdout, ", now the default hat")
	}
	fmt.Fprint(stdout, "\n")
	printNotice(stderr, "add", notice)
	if msg, next := a.applyIfRecorded(path); msg != "" {
		fmt.Fprintf(stderr, "blackbird hats add: the hat is in the configuration, but its folder could not be prepared: %s\n", msg)
		if next == "doctor" {
			fmt.Fprintf(stderr, "apply refuses to run over a record it cannot read. Look at %s with: %s\nIf you did not change it yourself, move it aside (mv %s %s), then run: %s\n", hatsconfig.InstallRecordPath(path), a.cmdLine(path, "doctor"), shellQuote(hatsconfig.InstallRecordPath(path)), shellQuote(hatsconfig.InstallRecordPath(path)+".damaged"), a.cmdLine(path, "apply"))
		} else {
			fmt.Fprintf(stderr, "run: %s\n", a.cmdLine(path, next))
		}
		return 1
	}
	fmt.Fprintf(stdout, "open it: %s\n", a.cmdLine(path, "launch "+name))
	return 0
}

// cmdEdit changes a hat's label and colour, and can make it the default hat.
func (a *app) cmdEdit(args []string, stdout, stderr io.Writer) int {
	var label, color string
	var makeDefault bool
	var visit *flag.FlagSet
	path, pos, ok := a.parse("edit", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&label, "label", "", "")
		fs.StringVar(&color, "color", "", "")
		fs.BoolVar(&makeDefault, "default", false, "")
		visit = fs
	})
	if !ok {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintf(stderr, "blackbird hats edit: expected one hat name\n\n%s", usageText)
		return 2
	}
	var change hatsedit.HatChange
	visit.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "label":
			change.DisplayName = &label
		case "color":
			change.ThemeColor = &color
		}
	})
	if change.DisplayName == nil && change.ThemeColor == nil && !makeDefault {
		fmt.Fprintf(stderr, "blackbird hats edit: nothing to change: give --label, --color or --default\n\n%s", usageText)
		return 2
	}
	name := pos[0]
	ed, ok := a.editorFor("edit", path, stderr)
	if !ok {
		return 1
	}
	var did []string
	notice := ""
	rev := ""
	if change.DisplayName != nil || change.ThemeColor != nil {
		snap, err := ed.Edit("", name, change)
		if err != nil {
			return printEditError(stderr, "edit", path, err)
		}
		rev, notice = snap.Revision, snap.Notice
		if change.DisplayName != nil {
			did = append(did, "label")
		}
		if change.ThemeColor != nil {
			did = append(did, "color")
		}
	}
	if makeDefault {
		snap, err := ed.SetDefault(rev, name)
		if err != nil {
			if len(did) > 0 {
				fmt.Fprintf(stdout, "changed the %s of hat %q, but it is not the default hat\n", strings.Join(did, " and "), name)
			}
			printNotice(stderr, "edit", notice)
			return printEditError(stderr, "edit", path, err)
		}
		notice = joinNotice(notice, snap.Notice)
		did = append(did, "default hat")
	}
	fmt.Fprintf(stdout, "changed hat %q: %s\n", name, strings.Join(did, ", "))
	printNotice(stderr, "edit", notice)
	return 0
}

// cmdStartPage shows or sets what a durable hat opens on.
func (a *app) cmdStartPage(args []string, stdout, stderr io.Writer) int {
	path, pos, ok := a.parse("start-page", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(pos) > 1 || (len(pos) == 1 && pos[0] != hatsconfig.StartPageHats && pos[0] != hatsconfig.StartPageBrowser) {
		fmt.Fprintf(stderr, "blackbird hats start-page: expected hats or browser\n\n%s", usageText)
		return 2
	}
	if len(pos) == 0 {
		f, _, ok := a.load("start-page", path, stderr)
		if !ok {
			return 1
		}
		fmt.Fprintf(stdout, "start page: %s\n", f.EffectiveStartPage())
		return 0
	}
	ed, ok := a.editorFor("start-page", path, stderr)
	if !ok {
		return 1
	}
	snap, err := ed.SetStartPage("", pos[0])
	if err != nil {
		return printEditError(stderr, "start-page", path, err)
	}
	if pos[0] == hatsconfig.StartPageHats {
		fmt.Fprint(stdout, "start page: hats; a durable hat opened without --url now opens the hats page\n")
		hasDurable := false
		for _, h := range snap.File.Hats {
			hasDurable = hasDurable || h.Class == hatsconfig.ClassDurable
		}
		if !hasDurable {
			fmt.Fprint(stderr, "blackbird hats start-page: note: there is no durable hat yet, so no hat will open the hats page; add one: blackbird hats add NAME --class durable\n")
		}
	} else {
		fmt.Fprint(stdout, "start page: browser; a hat opens on Chrome's own page\n")
	}
	printNotice(stderr, "start-page", snap.Notice)
	return 0
}
