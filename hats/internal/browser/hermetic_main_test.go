package browser

import (
	"os"
	"testing"
)

// TestMain keeps every test off the real process table:
// the deletion paths now ask it again after a folder is set aside, so a test that
// removes a folder without its own table would otherwise run the real ps. A test that
// needs a table sets psCommandLines itself; the live-process tests (skipped unless
// ALLOW_LIVE_PROCESS_TESTS is set) keep the real one.
func TestMain(m *testing.M) {
	if os.Getenv("ALLOW_LIVE_PROCESS_TESTS") == "" {
		psCommandLines = func() (string, error) { return "/sbin/launchd\n", nil }
	}
	os.Exit(m.Run())
}
