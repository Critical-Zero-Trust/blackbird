package browser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences of the process-table check, the canary and the reap self-test.

func TestProcessTableCheckSentences(t *testing.T) {
	if _, err := checkedTable("", nil); err == nil || err.Error() != "the process table is empty" {
		t.Errorf("empty: %v", err)
	}
	if _, err := checkedTable("  \n\t\n", nil); err == nil || err.Error() != "the process table is empty" {
		t.Errorf("blank: %v", err)
	}
	// a table that does not show this very program with its arguments proves nothing
	if _, err := checkedTable("/sbin/launchd\n/usr/sbin/cfprefsd agent\n", nil); err == nil || err.Error() != "the process table does not show this process with its arguments" {
		t.Errorf("without this process: %v", err)
	}
	// a failed listing is passed on as it is
	boom := errors.New("ps failed")
	if _, err := checkedTable("x", boom); err != boom {
		t.Errorf("failed listing: %v", err)
	}
	// control: a table that shows this process is accepted
	table := "/sbin/launchd\n" + strings.Join(os.Args, " ") + "\n"
	if got, err := checkedTable(table, nil); err != nil || got != table {
		t.Errorf("control: %v", err)
	}
}

func TestCanaryStepSentences(t *testing.T) {
	home := tempHome(t)
	legacy := fullTestNames().LegacyFolder
	good := filepath.Join(home, legacy, "browser-canary")
	cfg := Config{Names: fullTestNames(), Hats: []Hat{
		{Name: "dur", Durability: "durable", ProfileDir: good},
		{Name: "empty", Durability: "throwaway", ProfileDir: ""},
		{Name: "ok", Durability: "throwaway", ProfileDir: good},
	}}
	if _, err := CanaryStep(cfg, Deps{}, "nobody", 300); err == nil || err.Error() != `canary: group "nobody" not found in catalog` {
		t.Errorf("unknown: %v", err)
	}
	if _, err := CanaryStep(cfg, Deps{}, "dur", 300); err == nil || err.Error() != `canary: group "dur" is not throwaway (durability="durable") — canary group must be throwaway so the reaper will sweep it` {
		t.Errorf("durable: %v", err)
	}
	if _, err := CanaryStep(cfg, Deps{}, "empty", 300); err == nil || err.Error() != `canary: group "empty" has empty profile_dir` {
		t.Errorf("empty dir: %v", err)
	}
	// the folder cannot be made: a file stands where its parent should be
	must(t, os.MkdirAll(filepath.Join(home, legacy), 0o700))
	must(t, os.WriteFile(good, []byte("x"), 0o600))
	_, err := CanaryStep(cfg, Deps{}, "ok", 300)
	if err == nil || !strings.HasPrefix(err.Error(), "canary: mkdir "+good+": ") {
		t.Errorf("mkdir: %v", err)
	}
	// the token file cannot be written: a folder stands at its name
	must(t, os.Remove(good))
	must(t, os.MkdirAll(filepath.Join(good, canaryFileName), 0o700))
	_, err = CanaryStep(cfg, Deps{}, "ok", 300)
	if err == nil || !strings.HasPrefix(err.Error(), "canary: write "+filepath.Join(good, canaryFileName)+": ") {
		t.Errorf("write: %v", err)
	}
	// control: with nothing in the way the canary is planted
	must(t, os.RemoveAll(good))
	if st, err := CanaryStep(cfg, Deps{}, "ok", 300); err != nil || st != "ok" {
		t.Errorf("control: %q %v", st, err)
	}
}

// A self-test round that finds a missed cleanup says how many rounds failed. The reaper is a
// stub that purges nothing and the seed is one for which the one planted group is a throwaway
// that must be wiped, so no helper process is started and the process table is not read.
func TestReapSelfTestFailureSentence(t *testing.T) {
	for seed := int64(1); seed < 200; seed++ {
		rng := newRNG(seed, 1)
		conds := []string{condTwIdle, condTwInUse, condDurIdle, condOOT, condAdversarial, condSymlinkOOT}
		rng.Shuffle(len(conds), func(i, j int) { conds[i], conds[j] = conds[j], conds[i] })
		if conds[0] != condTwIdle && conds[0] != condAdversarial {
			continue
		}
		report, err := RunReapSelfTest(SelfTestOpts{Rounds: 1, Seed: seed, MinGroups: 1, MaxGroups: 1,
			ReapFn: func(Config, Deps, func(string) bool) []string { return nil }})
		if err == nil || err.Error() != "reap self-test: 1 failure(s) in 1 round(s)" || len(report.Failures) != 1 || report.Failures[0].Kind != "missed_cleanup" {
			t.Errorf("seed %d: %v %+v", seed, err, report)
		}
		// control: a reaper that does purge the planted group passes the round
		report, err = RunReapSelfTest(SelfTestOpts{Rounds: 1, Seed: seed, MinGroups: 1, MaxGroups: 1,
			ReapFn: func(cfg Config, _ Deps, _ func(string) bool) []string {
				var gone []string
				for _, h := range cfg.Hats {
					os.RemoveAll(h.ProfileDir)
					gone = append(gone, h.ProfileDir)
				}
				return gone
			}})
		if err != nil || len(report.Failures) != 0 {
			t.Errorf("control: %v %+v", err, report)
		}
		return
	}
	t.Fatal("no seed found for a group that must be wiped")
}

func TestRemoveHatDataUnknownHatSentence(t *testing.T) {
	cfg := testConfig()
	_, err := RemoveHatData(cfg, "nobody", true, Deps{}, RemoveHatOptions{})
	if err == nil || err.Error() != `hat "nobody" is not configured` {
		t.Errorf("got %v", err)
	}
	if _, err := RemoveHatData(cfg, "work", true, Deps{}, RemoveHatOptions{}); err != nil && strings.Contains(err.Error(), "is not configured") {
		t.Errorf("control: %v", err)
	}
}
