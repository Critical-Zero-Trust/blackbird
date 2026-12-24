package hatsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The size limit is pinned by a literal: 1 MiB is read, one byte more is refused.
func TestRound3_LoadSizeLimitIsExactlyOneMiB(t *testing.T) {
	if MaxInstallRecordBytes != 1048576 {
		t.Fatalf("MaxInstallRecordBytes = %d, want 1048576", MaxInstallRecordBytes)
	}
	p := filepath.Join(t.TempDir(), InstallRecordName)
	body := `{"version":1,"installation_id":"` + r1ID + `","profiles_root":"/x","folders":[],"markers":[]}`
	os.WriteFile(p, []byte(body+strings.Repeat(" ", 1048576-len(body))), 0o600)
	if _, err := LoadInstallRecord(p); err != nil {
		t.Errorf("a record of exactly 1048576 bytes: %v", err)
	}
	os.WriteFile(p, []byte(body+strings.Repeat(" ", 1048576-len(body)+1)), 0o600)
	if _, err := LoadInstallRecord(p); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("a record of 1048577 bytes: %v", err)
	}
}
