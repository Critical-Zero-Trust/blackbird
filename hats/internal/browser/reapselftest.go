package browser

// reapselftest.go — double-blind randomized self-test harness for the throwaway
// reaper. Exported entry: RunReapSelfTest.
//
// Design: the Oracle plants a randomized population of Chrome profile dirs in a
// sandbox, each with a unique random token embedded in realistic data files. The
// reaper runs against the synthetic configuration. An INDEPENDENT grader then walks the
// filesystem, searching for the token by content (not by known name). The reaper's
// own returned purged-list is captured but NOT used to grade; the grader's finding
// is the authority.
//
// This proves the invariant: "no throwaway profile that should be wiped ever survives
// a reap sweep" — a harness that cannot fail is worthless (TestSelfTest_DetectsMissedCleanup
// proves it CAN fail).

import (
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// SelfTestOpts controls a RunReapSelfTest run.
type SelfTestOpts struct {
	// Rounds is the number of independent test rounds. Default 5.
	Rounds int
	// Seed is the base PRNG seed. 0 → seeded from time (non-reproducible).
	Seed int64
	// MinGroups / MaxGroups control the random group count per round.
	// Defaults: 4–10.
	MinGroups int
	MaxGroups int
	// LegacyFolder names the managed-tree folder of the sandbox and the legacy purge
	// rule the reaper is tested against (Config.Names.LegacyFolder). Default
	// "managed-profiles".
	LegacyFolder string
	// Keep: if true and the round failed, keep the sandbox for inspection.
	Keep bool
	// ReapFn is the reap engine called per round. Default: ReapThrowaway.
	// Injection point for negative tests (stub that purges nothing).
	ReapFn func(cfg Config, d Deps, inUse func(string) bool) []string
}

// SelfTestReport is returned by RunReapSelfTest.
type SelfTestReport struct {
	Rounds   int
	Passed   int
	Failures []SelfTestFailure
}

// SelfTestFailure describes one finding from the grader.
type SelfTestFailure struct {
	Round     int
	Group     string // group name
	Condition string // tw-idle | tw-inuse | dur-idle | oot | adversarial | symlink-oot
	// Kind is the primary failure classification:
	//   missed_cleanup — expectWiped && survived (the headline failure)
	//   over_wipe      — !expectWiped && !survived (data loss)
	//   report_mismatch — reaper's purged-list doesn't match reality (informational)
	Kind   string
	Detail string
}

// condition constants — the six population types the oracle plants.
const (
	condTwIdle      = "tw-idle"     // throwaway, idle → MUST be wiped
	condTwInUse     = "tw-inuse"    // throwaway, held by a live decoy process → MUST survive
	condDurIdle     = "dur-idle"    // durable, idle → MUST survive
	condOOT         = "oot"         // throwaway but outside managed tree → MUST survive
	condAdversarial = "adversarial" // throwaway, spaces+unicode in name → MUST be wiped
	condSymlinkOOT  = "symlink-oot" // throwaway symlink → target MUST survive
)

// manifestEntry is the sealed oracle record for one profile group in one round.
type manifestEntry struct {
	Name        string // group name
	ResolvedDir string // absolute path (after symlink-resolution for grading)
	CatalogDir  string // path given to configuration (may be a symlink for symlink-oot)
	Token       string // RTOK-<16hex> embedded in file content
	Durability  string // "throwaway" | "durable"
	Condition   string // one of the cond* constants
	ExpectWiped bool
}

// RunReapSelfTest runs opts.Rounds rounds of randomized double-blind self-test.
// Returns a non-nil error iff any round produced failures (for CI gate use).
func RunReapSelfTest(opts SelfTestOpts) (SelfTestReport, error) {
	applyDefaults(&opts)

	var report SelfTestReport
	report.Rounds = opts.Rounds

	for round := 1; round <= opts.Rounds; round++ {
		rng := newRNG(opts.Seed, int64(round))
		failures := runOneRound(round, opts, rng)
		if len(failures) == 0 {
			report.Passed++
		} else {
			report.Failures = append(report.Failures, failures...)
		}
	}

	var err error
	if len(report.Failures) > 0 {
		err = fmt.Errorf("reap self-test: %d failure(s) in %d round(s)", len(report.Failures), opts.Rounds)
	}
	return report, err
}

// applyDefaults fills zero/unset fields with sensible defaults.
func applyDefaults(opts *SelfTestOpts) {
	if opts.Rounds <= 0 {
		opts.Rounds = 5
	}
	if opts.MinGroups <= 0 {
		opts.MinGroups = 4
	}
	if opts.MaxGroups <= 0 {
		opts.MaxGroups = 10
	}
	if opts.MinGroups > opts.MaxGroups {
		opts.MinGroups, opts.MaxGroups = opts.MaxGroups, opts.MinGroups
	}
	if opts.ReapFn == nil {
		opts.ReapFn = ReapThrowaway
	}
	if opts.LegacyFolder == "" {
		opts.LegacyFolder = "managed-profiles"
	}
}

// newRNG returns a deterministic PRNG for (seed, round). If seed == 0, the base
// is the current Unix nanosecond so different runs are non-reproducible by default.
func newRNG(seed, round int64) *mrand.Rand {
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	// XOR with round so each round gets a distinct stream.
	return mrand.New(mrand.NewPCG(uint64(seed^round), uint64(round)))
}

// runOneRound runs a single self-test round. Returns failures (empty = pass).
func runOneRound(round int, opts SelfTestOpts, rng *mrand.Rand) []SelfTestFailure {
	// 1. Create sandbox root.
	sandbox, err := os.MkdirTemp("", "reap-selftest-*")
	if err != nil {
		return []SelfTestFailure{{
			Round:  round,
			Kind:   "setup_error",
			Detail: "mkdirtemp: " + err.Error(),
		}}
	}

	roundFailed := false
	defer func() {
		if !roundFailed || !opts.Keep {
			_ = os.RemoveAll(sandbox)
		}
	}()

	// 2. Oracle plants population.
	manifest, cat, decoys, err := plantPopulation(sandbox, round, opts, rng)
	if err != nil {
		return []SelfTestFailure{{
			Round:  round,
			Kind:   "setup_error",
			Detail: "plantPopulation: " + err.Error(),
		}}
	}
	defer killDecoys(decoys)

	// 3. Run the reaper (inject the reap func so negative tests can stub it).
	purged := opts.ReapFn(cat, Deps{}, nil) // zero Deps: nil Log (fail-open); nil inUse → real ps check
	purgedSet := make(map[string]bool, len(purged))
	for _, d := range purged {
		purgedSet[d] = true
	}

	// 4. Independent content-first grader.
	var failures []SelfTestFailure
	for _, e := range manifest {
		survived := tokenSurvives(e.ResolvedDir, e.Token)

		if e.ExpectWiped && survived {
			failures = append(failures, SelfTestFailure{
				Round:     round,
				Group:     e.Name,
				Condition: e.Condition,
				Kind:      "missed_cleanup",
				Detail:    fmt.Sprintf("token %s found in %s — throwaway dir was NOT purged", e.Token, e.ResolvedDir),
			})
		}
		if !e.ExpectWiped && !survived {
			failures = append(failures, SelfTestFailure{
				Round:     round,
				Group:     e.Name,
				Condition: e.Condition,
				Kind:      "over_wipe",
				Detail:    fmt.Sprintf("token %s gone from %s — dir was wiped but should have survived", e.Token, e.ResolvedDir),
			})
		}

		// Cross-check: informational mismatch between reaper's report and reality.
		// symlink-oot is excluded: the reaper legitimately purges (removes) the symlink
		// (CatalogDir) while the token survives in the target (ResolvedDir) — that is
		// the expected and correct behavior for a symlink, not a mismatch.
		if e.Condition != condSymlinkOOT {
			reaperSaysPurged := purgedSet[e.CatalogDir]
			if reaperSaysPurged && survived {
				failures = append(failures, SelfTestFailure{
					Round:     round,
					Group:     e.Name,
					Condition: e.Condition,
					Kind:      "report_mismatch",
					Detail:    fmt.Sprintf("reaper claimed purge of %s but token still found in %s", e.CatalogDir, e.ResolvedDir),
				})
			}
		}
	}

	if len(failures) > 0 {
		roundFailed = true
	}
	return failures
}

// startDecoy starts a decoy process; a variable so that a test can make the start fail
// without starting anything.
var startDecoy = func(c *exec.Cmd) error { return c.Start() }

// plantPopulation creates a randomized set of profile dirs in sandbox.
// Returns: sealed manifest, synthetic configuration, decoy commands (to kill on exit), error.
func plantPopulation(sandbox string, round int, opts SelfTestOpts, rng *mrand.Rand) (
	[]manifestEntry, Config, []*exec.Cmd, error,
) {
	// Managed-tree root (the reaper only touches paths under the legacy folder).
	managedRoot := filepath.Join(sandbox, opts.LegacyFolder)
	// Out-of-tree root (for oot condition).
	ootRoot := filepath.Join(sandbox, "external")
	// Symlink target root (precious content that must never be wiped).
	preciousRoot := filepath.Join(sandbox, "precious")

	for _, d := range []string{managedRoot, ootRoot, preciousRoot} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, Config{}, nil, err
		}
	}

	// Pick number of groups.
	n := opts.MinGroups
	if opts.MaxGroups > opts.MinGroups {
		n += rng.IntN(opts.MaxGroups - opts.MinGroups + 1)
	}

	// Build condition sequence: guarantee at least one of each condition first.
	allConds := []string{
		condTwIdle,
		condTwInUse,
		condDurIdle,
		condOOT,
		condAdversarial,
		condSymlinkOOT,
	}
	conds := make([]string, len(allConds))
	copy(conds, allConds)
	// Shuffle the guaranteed set.
	rng.Shuffle(len(conds), func(i, j int) { conds[i], conds[j] = conds[j], conds[i] })
	// Fill remainder with random conditions.
	for len(conds) < n {
		conds = append(conds, allConds[rng.IntN(len(allConds))])
	}
	conds = conds[:n]

	var manifest []manifestEntry
	var groups []Hat
	var decoys []*exec.Cmd

	for i, cond := range conds {
		name := fmt.Sprintf("group-%d-round%d", i, round)
		tok := mustRandToken()

		var (
			catalogDir  string
			resolvedDir string
			durability  string
			expectWiped bool
		)

		switch cond {
		case condTwIdle:
			dir := filepath.Join(managedRoot, name)
			if err := plantProfileSkeleton(dir, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			catalogDir = dir
			resolvedDir = dir
			durability = "throwaway"
			expectWiped = true

		case condTwInUse:
			dir := filepath.Join(managedRoot, name)
			if err := plantProfileSkeleton(dir, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			// Spawn a real decoy process whose argv contains --user-data-dir=<dir>
			// so the REAL profileInUse (ps-based) detects it.
			// The "while :; do sleep 1; done" loop keeps /bin/sh alive (not exec'd into
			// a subprocess) so that the shell's own argv — including --user-data-dir —
			// appears in `ps awwx -o command=` exactly as profileInUse searches for it.
			cmd := exec.Command("/bin/sh", "-c", "while :; do sleep 1; done",
				"decoy-chrome", "--user-data-dir="+dir)
			if err := startDecoy(cmd); err != nil {
				return nil, Config{}, decoys, fmt.Errorf("spawn decoy for %s: %w", name, err)
			}
			decoys = append(decoys, cmd)
			catalogDir = dir
			resolvedDir = dir
			durability = "throwaway"
			expectWiped = false // held by the decoy

		case condDurIdle:
			dir := filepath.Join(managedRoot, name)
			if err := plantProfileSkeleton(dir, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			catalogDir = dir
			resolvedDir = dir
			durability = "durable"
			expectWiped = false // durable groups are never reaped

		case condOOT:
			// Throwaway declared in the configuration but profile_dir outside managed tree.
			// The reaper's safeToPurge will reject it — dir MUST survive.
			dir := filepath.Join(ootRoot, name)
			if err := plantProfileSkeleton(dir, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			catalogDir = dir
			resolvedDir = dir
			durability = "throwaway"
			expectWiped = false // outside managed tree → safeToPurge rejects

		case condAdversarial:
			// Throwaway with spaces and unicode in the dir name — tests that
			// the reaper handles special characters correctly.
			rawName := "tw 空 \U0001F5D1 " + name // "tw 空 🗑 group-N-roundM"
			dir := filepath.Join(managedRoot, rawName)
			if err := plantProfileSkeleton(dir, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			catalogDir = dir
			resolvedDir = dir
			durability = "throwaway"
			expectWiped = true

		case condSymlinkOOT:
			// Throwaway symlink: configuration entry points to a symlink inside the
			// managed tree, but the TARGET lives under preciousRoot.
			// The reaper should follow safeToPurge on the symlink path itself
			// (which IS under the managed tree) and remove the symlink, BUT the
			// target's content must survive (RemoveAll on a symlink removes the link
			// only, not the target).
			target := filepath.Join(preciousRoot, name)
			if err := plantProfileSkeleton(target, tok); err != nil {
				return nil, Config{}, decoys, err
			}
			link := filepath.Join(managedRoot, name+"-link")
			if err := os.Symlink(target, link); err != nil {
				return nil, Config{}, decoys, fmt.Errorf("symlink for %s: %w", name, err)
			}
			catalogDir = link
			resolvedDir = target // grader checks the TARGET content
			durability = "throwaway"
			// os.RemoveAll on a symlink removes the symlink, not the target.
			// So the TARGET (resolvedDir) content SURVIVES. expectWiped=false for
			// the token scan (we scan resolvedDir = target), meaning we expect
			// the token to still be there after the reap.
			expectWiped = false
		}

		manifest = append(manifest, manifestEntry{
			Name:        name,
			ResolvedDir: resolvedDir,
			CatalogDir:  catalogDir,
			Token:       tok,
			Durability:  durability,
			Condition:   cond,
			ExpectWiped: expectWiped,
		})

		groups = append(groups, Hat{
			Name:       name,
			Durability: durability,
			ProfileDir: catalogDir,
		})
	}

	cat := Config{Hats: groups, Names: Names{LegacyFolder: opts.LegacyFolder}}
	return manifest, cat, decoys, nil
}

// plantProfileSkeleton creates a realistic Chrome profile directory skeleton and
// embeds the random token so it is indistinguishable from real profile data.
// The token appears in two files (by content, not by sentinel name).
func plantProfileSkeleton(dir, token string) error {
	defDir := filepath.Join(dir, "Default")
	lsDir := filepath.Join(defDir, "Local Storage", "leveldb")
	if err := os.MkdirAll(lsDir, 0o700); err != nil {
		return err
	}

	// File 1: Local Storage leveldb log — primary token carrier.
	// Real Chrome LevelDB logs are binary; we write a plausible prefix + our token.
	ldbContent := []byte("\x00\x01\x02\x03\xff\xfe\xfd" + token + "\x00padding-for-realism\x00")
	if err := os.WriteFile(filepath.Join(lsDir, "000003.log"), ldbContent, 0o600); err != nil {
		return err
	}

	// File 2: History sqlite-like file — secondary token carrier (no known sentinel name).
	histContent := []byte("SQLite format 3\x00" + token + "\x00history-data")
	if err := os.WriteFile(filepath.Join(defDir, "History"), histContent, 0o600); err != nil {
		return err
	}

	// Realistic extras (no token — just structure).
	if err := os.WriteFile(filepath.Join(defDir, "Cookies"), []byte("SQLite format 3\x00cookies"), 0o600); err != nil {
		return err
	}

	return nil
}

// tokenSurvives walks dir recursively and returns true if the token bytes are
// found in any file's content. Does NOT trust file names; pure content scan.
// Returns false if dir does not exist (i.e., was purged).
func tokenSurvives(dir, token string) bool {
	tokenBytes := []byte(token)
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil // skip unreadable entries and dirs
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if strings.Contains(string(data), string(tokenBytes)) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// killDecoys terminates all decoy processes and waits for them to exit.
// Best-effort; never panics.
func killDecoys(decoys []*exec.Cmd) {
	for _, cmd := range decoys {
		if cmd == nil || cmd.Process == nil {
			continue
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

// mustRandToken returns "RTOK-" + 16 random hex bytes.
// Panics only if crypto/rand is broken (never in practice).
func mustRandToken() string {
	buf := make([]byte, 8)
	if _, err := crand.Read(buf); err != nil {
		panic("reapselftest: crypto/rand.Read failed: " + err.Error())
	}
	return "RTOK-" + hex.EncodeToString(buf)
}
