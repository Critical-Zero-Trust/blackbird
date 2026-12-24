package browser

// What `blackbird hats prove` relies on to tell a policy file that hats refuses (a link, a
// folder, one that is too large) from a read that failed for the operating system's
// reasons: the first are plain errors, the second are *fs.PathError. Nothing here
// touches the real policy path.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestInstalledPolicyErrorShapes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := installedPolicyPath
	defer func() { installedPolicyPath = old }()
	isPathError := func(err error) bool {
		var pe *fs.PathError
		return errors.As(err, &pe)
	}
	cases := []struct {
		name     string
		make     func(p string)
		pathErr  bool
		skipRoot bool
	}{
		{"a link", func(p string) { os.WriteFile(p+".real", []byte("x"), 0o644); os.Symlink(p+".real", p) }, false, false},
		{"a folder", func(p string) { os.Mkdir(p, 0o755) }, false, false},
		{"a file that is too large", func(p string) { os.WriteFile(p, make([]byte, maxPolicyFile+1), 0o644) }, false, false},
		{"a file that cannot be opened", func(p string) { os.WriteFile(p, []byte("x"), 0) }, true, true},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			installedPolicyPath = filepath.Join(dir, string(rune('a'+i))+".plist")
			c.make(installedPolicyPath)
			if c.skipRoot {
				if f, err := os.Open(installedPolicyPath); err == nil {
					f.Close()
					t.Skip("readable despite mode 000 (running as root?)")
				}
			}
			p := InstalledPolicy()
			if !p.Exists || p.Err == nil {
				t.Fatalf("%+v", p)
			}
			if isPathError(p.Err) != c.pathErr {
				t.Errorf("PathError = %v, want %v: %v", isPathError(p.Err), c.pathErr, p.Err)
			}
		})
	}
}
