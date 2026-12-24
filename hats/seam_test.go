package hats

import (
	"os/exec"
	"strings"
	"testing"
)

// TestSeam_OnlyAllowedInternalImports enforces the package boundary: this package's
// non-test dependency closure may contain only the packages listed below from the
// module's own import namespace.
func TestSeam_OnlyAllowedInternalImports(t *testing.T) {
	const self = "github.com/Critical-Zero-Trust/blackbird/hats"
	allowed := map[string]bool{
		"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser":    true,
		"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig": true,
		"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsedit":   true,
		"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome":   true,
	}
	cmd := exec.Command("go", "list", "-deps", self)
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", self, err, out)
	}
	sawSelf := false
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == self {
			sawSelf = true
		}
		if strings.HasPrefix(line, "github.com/Critical-Zero-Trust/blackbird/") && line != self && !allowed[line] {
			t.Errorf("%s depends on %s; the seam allows only internal/browser, internal/hatsconfig, internal/hatsedit and internal/hatshome", self, line)
		}
	}
	if !sawSelf {
		t.Fatalf("go list -deps %s did not list itself; output unusable:\n%s", self, out)
	}
}
