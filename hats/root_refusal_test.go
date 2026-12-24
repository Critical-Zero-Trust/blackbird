package hats

import (
	"os"
	"strings"
	"testing"
)

// Launch, plan and status refuse root like apply and uninstall;
// a normal user is unchanged.
func TestRootRefusedForLaunchPlanStatus(t *testing.T) {
	for _, cmd := range []string{"launch", "plan", "status"} {
		e := newEnv(t)
		e.writeConfig("")
		e.a.euid = func() int { return 0 }
		code, out, errs := e.run(cmd, "--config", e.cfgPath)
		if code != 1 {
			t.Errorf("%s as root: exit %d, want 1", cmd, code)
		}
		if !strings.Contains(errs, "refusing to run as root") || out != "" {
			t.Errorf("%s as root: stderr %q stdout %q", cmd, errs, out)
		}
		if _, err := os.Stat(e.root); err == nil {
			t.Errorf("%s as root created the profiles root", cmd)
		}
		e.a.euid = func() int { return 501 }
		code, _, errs = e.run(cmd, "--config", e.cfgPath)
		if code != 0 || strings.Contains(errs, "root") {
			t.Errorf("%s as a user: exit %d stderr %q", cmd, code, errs)
		}
	}
}
