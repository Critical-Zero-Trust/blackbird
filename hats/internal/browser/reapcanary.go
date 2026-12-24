package browser

// reapcanary.go — production canary monitor for the throwaway reaper.
//
// Design: CanaryStep plants a fresh CANARY file in the canary group's profile dir
// and checks whether the PREVIOUS plant was swept by the reaper. If the old file
// is still present and older than the reap interval + a margin, the reaper missed it
// — a live defect requiring alert. The next reaper sweep should then remove the
// newly-planted file, so the following canary step sees "ok".
//
// The canary is meant to run as a SEPARATE scheduled job (for example every
// 900 seconds, with a reaper every 300), so that at least one full reap cycle has passed
// between two canary checks.

import (
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// canaryFileName is the sentinel file planted by CanaryStep. The name is fixed so
// each step knows where to look for the prior plant.
const canaryFileName = "CANARY"

// BrowserReapDefaultInterval is the expected reap sweep interval in seconds
// of a caller that runs the reaper on a schedule. Exported so that the caller can pass
// the same value to CanaryStep.
const BrowserReapDefaultInterval = 300

// canaryMarginSec is the extra margin (seconds) beyond reapIntervalSec before a
// surviving file is declared a miss. Accounts for scheduling jitter.
const canaryMarginSec = 120

// CanaryStep is one canary monitor check cycle:
//  1. Resolve the canary group's profile dir. The group must be throwaway and
//     safeToPurge — refusing to operate on a group that would not be reaped.
//  2. If a prior CANARY token file exists AND its mtime age exceeds
//     reapIntervalSec + canaryMarginSec, the reaper missed it → "miss".
//  3. Otherwise (absent or fresh) → "ok".
//  4. (Re)create the dir + plant a fresh CANARY file (random token) so the NEXT
//     reaper sweep should purge it.
//
// Returns ("miss"|"ok", error). Never panics; d.Log is nil-safe.
func CanaryStep(cfg Config, d Deps, groupName string, reapIntervalSec int) (string, error) {
	log := safeLogger(d.Log)

	// 1. Resolve group.
	grp, found := cfg.Hat(groupName)
	if !found {
		return "", fmt.Errorf("canary: group %q not found in catalog", groupName)
	}
	if grp.Durability != "throwaway" {
		return "", fmt.Errorf("canary: group %q is not throwaway (durability=%q) — canary group must be throwaway so the reaper will sweep it", groupName, grp.Durability)
	}

	profileDir := expandHome(grp.ProfileDir)
	if profileDir == "" {
		return "", fmt.Errorf("canary: group %q has empty profile_dir", groupName)
	}
	if !safeToPurgeFolder(profileDir, cfg.Names.LegacyFolder) {
		return "", fmt.Errorf("canary: group %q profile_dir %q is not safeToPurge — must be under the %s managed tree", groupName, profileDir, cfg.Names.LegacyFolder)
	}

	canaryPath := filepath.Join(profileDir, canaryFileName)
	status := "ok"

	// 2. Check for a surviving prior plant.
	if info, err := os.Stat(canaryPath); err == nil {
		age := time.Since(info.ModTime()).Seconds()
		deadline := float64(reapIntervalSec + canaryMarginSec)
		if age > deadline {
			// Reaper missed this canary — the file is older than one full sweep
			// interval plus margin and was NOT removed.
			status = "miss"
			log.Error(cfg.event("reap_canary.miss"), map[string]any{
				"group":        groupName,
				"profile_dir":  profileDir,
				"age_seconds":  int(age),
				"deadline_sec": int(deadline),
			})
		}
		// If age <= deadline: the file is fresh (planted recently, reaper hasn't had
		// a full interval yet) → "ok", we fall through to replant.
	}
	// err != nil (file absent): the reaper swept it → "ok".

	if status == "ok" {
		log.Info(cfg.event("reap_canary.ok"), map[string]any{
			"group":       groupName,
			"profile_dir": profileDir,
		})
	}

	// 4. (Re)create the dir and plant a fresh CANARY file.
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return status, fmt.Errorf("canary: mkdir %s: %w", profileDir, err)
	}
	tok := canaryToken()
	if err := os.WriteFile(canaryPath, []byte(tok+"\n"), 0o600); err != nil {
		return status, fmt.Errorf("canary: write %s: %w", canaryPath, err)
	}

	return status, nil
}

// canaryToken returns a fresh random canary token string.
func canaryToken() string {
	buf := make([]byte, 8)
	if _, err := crand.Read(buf); err != nil {
		// Fallback to time-based token if crypto/rand fails (should never happen).
		return fmt.Sprintf("canary-%d", time.Now().UnixNano())
	}
	return "CANARY-" + hex.EncodeToString(buf)
}
