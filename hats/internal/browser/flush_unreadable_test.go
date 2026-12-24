package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An unreadable folder inside a profile makes the marker scan fail. Every scope
// refuses, with a message that names the scan and not the location, and nothing
// is removed (a case found when checking).
func TestFlushProfile_UnreadableChild_OwnMessage(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("mode 0000 does not stop root")
	}
	home := resolvedTemp(t)
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "legacy-browser", "g")
	plantChrome(t, dir)
	locked := filepath.Join(dir, "locked")
	must(t, os.MkdirAll(locked, 0o700))
	must(t, os.WriteFile(filepath.Join(locked, "f"), []byte("x"), 0o600))
	must(t, os.Chmod(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	for _, scope := range allFlushScopes {
		err := FlushProfile(dir, scope)
		if err == nil || !strings.Contains(err.Error(), "could not scan") {
			t.Errorf("scope %s: want an error containing %q, got %v", scope, "could not scan", err)
		}
	}
	must(t, os.Chmod(locked, 0o700))
	if _, err := os.Stat(filepath.Join(locked, "f")); err != nil {
		t.Errorf("file inside the locked folder was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Default", "Preferences")); err != nil {
		t.Errorf("profile content was removed: %v", err)
	}
}
