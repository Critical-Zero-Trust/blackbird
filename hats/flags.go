package hats

import (
	"fmt"
	"io"
	"strings"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// launchFlagWarnings returns one line for each configured launch flag that is not passed
// because a flag of the same name came first (browser.LaunchFlagsKept decides; this only
// says it). With hat set, only the general list and that hat's list are looked at. A
// dropped flag of the general list is named once, not once per hat.
func launchFlagWarnings(f *hatsconfig.File, home, hat string) []string {
	cfg := f.ToBrowserConfig(home)
	var out []string
	general := true
	for _, h := range cfg.Hats {
		if hat != "" && h.Name != hat {
			continue
		}
		_, dropped := browser.LaunchFlagsKept(cfg, h)
		for _, d := range dropped {
			if d.Hat == "" && !general {
				continue
			}
			out = append(out, flagWarning(d))
		}
		general = false
	}
	return out
}

func flagWarning(d browser.DroppedFlag) string {
	name, _, _ := strings.Cut(d.Flag, "=")
	where := "browser.launch_flags"
	if d.Hat != "" {
		where = fmt.Sprintf("hat %q launch_flags", d.Hat)
	}
	var why string
	switch {
	case d.KeptFrom == browser.FixedFlag:
		why = fmt.Sprintf("hats always passes %s itself", name)
	case d.KeptFrom == "" && d.Hat != "":
		why = fmt.Sprintf("browser.launch_flags already has a flag named %s, and the general one counts", name)
	case d.KeptFrom == "":
		why = fmt.Sprintf("a flag named %s comes earlier in browser.launch_flags, and the first one counts", name)
	default:
		why = fmt.Sprintf("a flag named %s comes earlier in this hat's launch_flags, and the first one counts", name)
	}
	return fmt.Sprintf("warning: %s: %q is not passed: %s", where, d.Flag, why)
}

// warnLaunchFlags prints launchFlagWarnings on w, each line after the command's prefix.
func warnLaunchFlags(w io.Writer, cmd string, f *hatsconfig.File, home, hat string) {
	for _, l := range launchFlagWarnings(f, home, hat) {
		fmt.Fprintf(w, "blackbird hats %s: %s\n", cmd, l)
	}
}
