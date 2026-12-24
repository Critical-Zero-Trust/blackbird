package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sentences unapply gives when a marker cannot be removed after it was checked: the
// marker is replaced, made unreadable or locked in by a read-only folder at the last
// moment. The reason is in the result for that marker, and the marker is not removed.

func leftFor(r UnapplyResult, path string) string {
	for _, l := range r.Left {
		if l.Path == path {
			return l.Reason
		}
	}
	return ""
}

func TestUnapplyMarkerRefusalSentences(t *testing.T) {
	needNotRoot(t)
	for _, c := range []struct {
		name string
		do   func(mp string)
		want string
	}{
		{"marker gone", func(mp string) { os.Remove(mp) }, "the marker cannot be examined: "},
		{"marker is a folder", func(mp string) { os.Remove(mp); os.Mkdir(mp, 0o700) }, "the marker is no longer a regular file; not removed"},
		{"marker unreadable", func(mp string) { os.Chmod(mp, 0o000) }, "the marker cannot be opened: "},
		{"folder read-only", func(mp string) { os.Chmod(filepath.Dir(mp), 0o500) }, "the marker could not be removed: " + ProfileMarkerName + " could not be set aside; not removed: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := uaApply(t)
			mp := filepath.Join(e.root, "hat-keep", ProfileMarkerName)
			withSeam(t, func(p string) {
				if p == mp {
					c.do(mp)
				}
			})
			res := e.unapply(false)
			os.Chmod(filepath.Dir(mp), 0o700)
			os.Chmod(mp, 0o600)
			got := leftFor(res, filepath.Dir(mp))
			if !strings.Contains(got, c.want) {
				t.Errorf("reason for the marker: %q\nwant it to hold %q\nresult %+v", got, c.want, res)
			}
			if c.name != "marker gone" && c.name != "marker is a folder" {
				if _, err := os.Lstat(mp); err != nil {
					t.Errorf("the marker was removed: %v", err)
				}
			}
		})
	}
}

// A file is removed by identity only: a different file, or a folder, at the name is refused.
func TestRemoveFileIfSameSentences(t *testing.T) {
	dir := t.TempDir()
	r := mustRoot(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "b"), []byte("b"), 0o600))
	must(t, os.Mkdir(filepath.Join(dir, "d"), 0o700))
	fa, err := os.Lstat(filepath.Join(dir, "a"))
	must(t, err)
	if err := RemoveFileIfSame(r, "b", fa); err == nil || err.Error() != "b is no longer the file that was checked; not removed" {
		t.Errorf("other file: %v", err)
	}
	fd, err := os.Lstat(filepath.Join(dir, "d"))
	must(t, err)
	if err := RemoveFileIfSame(r, "d", fd); err == nil || err.Error() != "d is no longer the file that was checked; not removed" {
		t.Errorf("folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b")); err != nil {
		t.Errorf("the other file was removed: %v", err)
	}
	// read-only folder: the file cannot be set aside
	if os.Geteuid() != 0 {
		must(t, os.Chmod(dir, 0o500))
		err := RemoveFileIfSame(r, "a", fa)
		must(t, os.Chmod(dir, 0o700))
		if err == nil || !strings.HasPrefix(err.Error(), "a could not be set aside; not removed: ") {
			t.Errorf("set aside: %v", err)
		}
	}
	// control: the checked file is removed
	if err := RemoveFileIfSame(r, "a", fa); err != nil {
		t.Errorf("control: %v", err)
	}
}

// Names that are not one folder entry are refused before anything is touched.
func TestSingleEntryNameSentences(t *testing.T) {
	for _, n := range []string{"", ".", "..", "a/b", "a\x00b"} {
		err := checkRenameName(n)
		if err == nil || !strings.HasSuffix(err.Error(), " is not a single folder entry name") {
			t.Errorf("rename name %q: %v", n, err)
		}
	}
	if err := checkRenameName("fine"); err != nil {
		t.Errorf("control: %v", err)
	}
	dir := t.TempDir()
	r := mustRoot(t, dir)
	for _, n := range []string{"", ".", "..", "a/b"} {
		if err := removeDirAt(r, n); err == nil || err.Error() != "not a single folder name" {
			t.Errorf("remove name %q: %v", n, err)
		}
	}
}
