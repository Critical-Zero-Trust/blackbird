// Command proof runs the claims of hats in a real browser and writes the evidence files.
//
// It is a separate program: it is not part of the blackbird binary and is not installed. It
// serves a few pages on the loopback address of this machine for the length of one run, and
// nothing else touches a network. It makes its own temporary home and configuration under the
// work folder and never reads or writes your own hats or profiles.
//
// Each property is tested, and then tested again with a setup that breaks the property on
// purpose; the same judge reads both. A property whose control does not fail is not proven.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const defaultBrowser = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("proof", flag.ContinueOnError)
	fs.SetOutput(stderr)
	bb := fs.String("blackbird", "blackbird", "path of the blackbird program under test")
	browser := fs.String("browser", defaultBrowser, "path of the browser program (Chrome stable by default)")
	out := fs.String("out", "", "folder for the evidence files")
	work := fs.String("workdir", "", "work folder; must be new or empty")
	version := fs.String("version", "dev", "version of the program under test (a version number or a commit hash)")
	runner := fs.String("runner", "user", "github-hosted, clean-machine or user")
	timeout := fs.Duration("timeout", 60*time.Second, "how long to wait for each page to report")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" || *work == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "proof: --out and --workdir are required")
		return 2
	}
	if !validRunner(*runner) {
		fmt.Fprintln(stderr, "proof: --runner must be github-hosted, clean-machine or user")
		return 2
	}
	bbPath, err := absProgram(*bb)
	if err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 2
	}
	brPath, err := absProgram(*browser)
	if err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 2
	}
	wd, err := prepareWorkdir(*work)
	if err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 2
	}
	outDir, err := filepath.Abs(*out)
	if err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 2
	}

	drv := newRealDriver(bbPath, brPath, wd, stderr)
	env := environment(drv, *runner, localeName(), zoneName())
	ev, err := runScenario(drv, settings{Version: *version, Runner: *runner, Timeout: *timeout, Workdir: wd, Log: stderr}, env)
	if err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 1
	}
	if err := writeEvidence(outDir, ev); err != nil {
		fmt.Fprintf(stderr, "proof: %v\n", err)
		return 1
	}
	ok := true
	for _, e := range ev {
		fmt.Fprintf(stdout, "%-28s result=%-5s control=%-18s verdict=%s\n", e.PropertyID, e.Result, e.Control.Result, e.Verdict)
		if e.Verdict != verdProven {
			ok = false
		}
	}
	if !ok {
		fmt.Fprintln(stdout, "not every property is proven")
		return 1
	}
	fmt.Fprintln(stdout, "every property is proven")
	return 0
}

func validRunner(r string) bool {
	return r == "github-hosted" || r == "clean-machine" || r == "user"
}

// absProgram resolves a program name or path to an absolute path of an existing file.
func absProgram(p string) (string, error) {
	if !strings.ContainsRune(p, filepath.Separator) {
		if lp, err := lookPath(p); err == nil {
			p = lp
		}
	}
	// The text that is checked is the text that is run: it is made absolute but never cleaned,
	// because a ".." after a symbolic link names another file once the link is gone from the text.
	abs := p
	if !filepath.IsAbs(p) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		abs = wd + string(filepath.Separator) + p
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return "", fmt.Errorf("%s is not a program file", p)
	}
	return abs, nil
}

// prepareWorkdir makes the work folder if needed, refuses one that holds anything, and returns its
// path with links resolved, so the paths the browser reports match.
func prepareWorkdir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", err
	}
	ents, err := os.ReadDir(abs)
	if err != nil {
		return "", err
	}
	if len(ents) != 0 {
		return "", fmt.Errorf("the work folder %s is not empty; give a new or empty folder", dir)
	}
	return filepath.EvalSymlinks(abs)
}

func localeName() string {
	for _, k := range []string{"LC_ALL", "LANG"} {
		if v := os.Getenv(k); v != "" && v != "C" && v != "POSIX" {
			if i := strings.IndexAny(v, ".@"); i > 0 {
				v = v[:i]
			}
			return v
		}
	}
	return "unknown"
}

func zoneName() string {
	name, _ := time.Now().Zone()
	return name
}

var rfc3339 = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)

// validateEvidence checks a record against the rules of the evidence format, schema version 1.
func validateEvidence(e Evidence) error {
	if e.SchemaVersion != 1 {
		return fmt.Errorf("%s: schema_version must be 1", e.PropertyID)
	}
	for name, v := range map[string]string{"capability": e.Capability, "version": e.Version, "property_id": e.PropertyID, "property": e.Property,
		"negative_control.description": e.Control.Description, "os": e.Environment.OS, "os_version": e.Environment.OSVersion, "arch": e.Environment.Arch,
		"browser": e.Environment.Browser, "browser_version": e.Environment.BrowserVersion, "runner": e.Environment.Runner,
		"locale": e.Environment.Locale, "timezone": e.Environment.Timezone} {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s: field %s is empty", e.PropertyID, name)
		}
	}
	switch e.Result {
	case resPass, resFail, resError:
	default:
		return fmt.Errorf("%s: unknown result %q", e.PropertyID, e.Result)
	}
	switch e.Control.Result {
	case ctlFailed, ctlDidNot, ctlNotRun, "not-applicable":
	default:
		return fmt.Errorf("%s: unknown negative_control result %q", e.PropertyID, e.Control.Result)
	}
	if e.Verdict != verdictOf(e.Result, e.Control.Result) {
		return fmt.Errorf("%s: verdict %q disagrees with the derivation", e.PropertyID, e.Verdict)
	}
	if !validRunner(e.Environment.Runner) {
		return fmt.Errorf("%s: unknown runner %q", e.PropertyID, e.Environment.Runner)
	}
	if !rfc3339.MatchString(e.StartedAt) || !rfc3339.MatchString(e.FinishedAt) {
		return fmt.Errorf("%s: started_at and finished_at must be UTC RFC 3339", e.PropertyID)
	}
	if e.Detail == nil {
		return fmt.Errorf("%s: detail must be an array", e.PropertyID)
	}
	// No field may hold a path: the files are published, and a path names a machine.
	all := []string{e.Capability, e.Version, e.PropertyID, e.Property, e.Control.Description, e.Control.Result, e.Result, e.Verdict,
		e.Environment.OS, e.Environment.OSVersion, e.Environment.Arch, e.Environment.Browser, e.Environment.BrowserVersion,
		e.Environment.Runner, e.Environment.Locale, e.Environment.Timezone}
	all = append(all, e.Detail...)
	for _, v := range all {
		if strings.ContainsRune(v, '/') || strings.ContainsRune(v, '\\') {
			return fmt.Errorf("%s: a field holds a path separator, so it may name a path: %q", e.PropertyID, v)
		}
	}
	return nil
}

// writeEvidence writes <id>.json (the latest run) and history/<timestamp>-<id>.json for each property.
func writeEvidence(dir string, ev []Evidence) error {
	for _, e := range ev {
		if err := validateEvidence(e); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "history"), 0o755); err != nil {
		return err
	}
	for _, e := range ev {
		b, err := json.MarshalIndent(e, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		stamp := strings.NewReplacer(":", "", "-", "").Replace(e.FinishedAt)
		for _, p := range []string{filepath.Join(dir, e.PropertyID+".json"), filepath.Join(dir, "history", stamp+"-"+e.PropertyID+".json")} {
			if err := os.WriteFile(p, b, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
