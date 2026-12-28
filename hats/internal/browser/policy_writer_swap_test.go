package browser

// The policy writer. Every path is under t.TempDir through policySeams; the flag
// call is the recorder from policySeams; the ownership change is a seam. Nothing here
// touches /Library, and no test runs a flag command.

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type victimSnap struct {
	data []byte
	mode os.FileMode
	uid  uint32
	ino  uint64
}

func snapVictim(t *testing.T, p string) victimSnap {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatalf("victim %s: %v", p, err)
	}
	b, _ := os.ReadFile(p)
	st := fi.Sys().(*syscall.Stat_t)
	return victimSnap{b, fi.Mode(), st.Uid, st.Ino}
}

func sameVictim(a, b victimSnap) bool {
	return bytes.Equal(a.data, b.data) && a.mode == b.mode && a.uid == b.uid && a.ino == b.ino
}

const ownedByIntegration = "<dict>\n    <!-- policy-owner: integration -->\n    <key>Old</key>\n</dict>\n"
const ownedByHats = "<dict>\n    <!-- policy-owner: hats:abc -->\n    <key>Old</key>\n</dict>\n"

// The temporary name is swapped, between its creation and the rename, for a
// link to a victim file or for another regular file. The owner and mode are set through
// the descriptor, so the victim is never changed, and the swapped name is never renamed
// onto the policy path: the install is refused and reported. 300 runs of each.
func TestPolicyWriter_TempNameSwappedBeforeRename(t *testing.T) {
	const runs = 300
	for _, op := range []string{"ReplaceOwned over a file", "InstallOwned over its own file", "ReplaceOwned, absent", "InstallOwned, absent"} {
		for _, kind := range []string{"link", "other file"} {
			n := runs
			if kind != "link" {
				n = 20
			}
			for i := 0; i < n; i++ {
				path, _ := policySeams(t, 0)
				owner, existing := "integration", ownedByHats
				if strings.HasPrefix(op, "InstallOwned") {
					owner, existing = "hats:abc", ownedByHats
				}
				if !strings.HasSuffix(op, "absent") {
					put(t, path, []byte(existing))
				}
				victim := filepath.Join(t.TempDir(), "victim")
				if err := os.WriteFile(victim, []byte("VICTIM"), 0o600); err != nil {
					t.Fatal(err)
				}
				before := snapVictim(t, victim)
				var tmpName string
				installChown = func(f *os.File, _, _ int) error {
					tmpName = f.Name()
					_ = os.Remove(tmpName)
					if kind == "link" {
						return os.Symlink(victim, tmpName)
					}
					return os.WriteFile(tmpName, []byte("another file"), 0o644)
				}
				var err error
				if strings.HasPrefix(op, "ReplaceOwned") {
					_, err = ReplaceOwned(Config{}, []byte(bodyPlist), owner, io.Discard)
				} else {
					_, err = InstallOwned(Config{}, []byte(bodyPlist), owner)
				}
				if err == nil {
					t.Fatalf("%s/%s run %d: reported success with the temporary name swapped", op, kind, i)
				}
				if after := snapVictim(t, victim); !sameVictim(before, after) {
					t.Fatalf("%s/%s run %d: the victim changed: mode %v -> %v, owner %d -> %d, content %q -> %q", op, kind, i, before.mode, after.mode, before.uid, after.uid, before.data, after.data)
				}
				fi, lerr := os.Lstat(path)
				switch {
				case strings.HasSuffix(op, "absent"):
					if lerr == nil {
						t.Fatalf("%s/%s run %d: something was renamed onto the empty policy path (%v)", op, kind, i, fi.Mode())
					}
				case lerr != nil || !fi.Mode().IsRegular() || string(read(t, path)) != existing:
					t.Fatalf("%s/%s run %d: the old file is not in place", op, kind, i)
				}
				if _, err := os.Lstat(tmpName); err == nil && kind == "link" {
					t.Fatalf("%s/%s run %d: the link at the temporary name was left behind", op, kind, i)
				}
			}
		}
	}
}

// After the rename, a file put at the policy path is not reported as the install and no
// flag is set on it.
func TestPolicyWriter_PathSwappedRightAfterTheRename(t *testing.T) {
	for _, op := range []string{"ReplaceOwned", "InstallOwned"} {
		path, _ := policySeams(t, 0)
		victim := filepath.Join(t.TempDir(), "victim")
		_ = os.WriteFile(victim, []byte("VICTIM"), 0o600)
		before := snapVictim(t, victim)
		policyAfterRename = func() {
			_ = os.Remove(path)
			_ = os.Symlink(victim, path)
		}
		t.Cleanup(func() { policyAfterRename = func() {} })
		var err error
		if op == "ReplaceOwned" {
			_, err = ReplaceOwned(Config{}, []byte(bodyPlist), "integration", nil)
		} else {
			_, err = InstallOwned(Config{}, []byte(bodyPlist), "hats:abc")
		}
		if err == nil || !strings.Contains(err.Error(), "is not the file that was written") {
			t.Errorf("%s: err = %v", op, err)
		}
		if !sameVictim(before, snapVictim(t, victim)) {
			t.Errorf("%s: the victim changed", op)
		}
		for _, c := range flagSets {
			if c.flags&ufImmutable != 0 {
				if fi, _ := os.Stat(victim); os.SameFile(fi, c.fi) {
					t.Errorf("%s: the flag was set on the victim", op)
				}
			}
		}
	}
}

// A file put at the policy path after the check and before the rename (here at the
// ownership seam, so after the temporary file exists) is never replaced by a writer
// that checked an owned file or an absent path.
func TestPolicyWriter_ForeignFileAtTheSeamBeforeTheRenameIsKept(t *testing.T) {
	const foreign = "<dict>\n    <!-- policy-owner: mdm -->\n    <key>Other</key>\n</dict>\n"
	for _, op := range []string{"InstallOwned over its own file", "InstallOwned, absent"} {
		path, _ := policySeams(t, 0)
		if strings.HasSuffix(op, "file") {
			put(t, path, []byte(ownedByHats))
		}
		installChown = func(*os.File, int, int) error {
			_ = os.Remove(path)
			return os.WriteFile(path, []byte(foreign), 0o644)
		}
		if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil || !strings.Contains(err.Error(), "changed while") && !strings.Contains(err.Error(), "appeared while") {
			t.Errorf("%s: replaced a file that appeared after the check (err = %v)", op, err)
		}
		if string(read(t, path)) != foreign {
			t.Errorf("%s: the foreign file was changed", op)
		}
	}
}

// ── replace mode over entries that are not readable files ─────────────────────

type entryKind struct {
	name  string
	setup func(t *testing.T, path, victimDir string) (victim string)
}

func shortSocket(t *testing.T, path string) {
	t.Helper()
	d, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	sock := filepath.Join(d, "x")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Skipf("cannot bind a socket here: %v", err)
	}
	l.SetUnlinkOnClose(false)
	t.Cleanup(func() { l.Close() })
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sock, path); err != nil {
		t.Fatal(err)
	}
}

var entryKinds = []entryKind{
	{"link to a file", func(t *testing.T, path, vd string) string {
		v := filepath.Join(vd, "victim")
		_ = os.WriteFile(v, []byte("VICTIM"), 0o600)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.Symlink(v, path); err != nil {
			t.Fatal(err)
		}
		return v
	}},
	{"link to a folder", func(t *testing.T, path, vd string) string {
		v := filepath.Join(vd, "victimdir")
		_ = os.Mkdir(v, 0o755)
		_ = os.WriteFile(filepath.Join(v, "inside"), []byte("VICTIM"), 0o600)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.Symlink(v, path); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(v, "inside")
	}},
	{"dangling link", func(t *testing.T, path, vd string) string {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.Symlink(filepath.Join(vd, "nothing"), path); err != nil {
			t.Fatal(err)
		}
		return ""
	}},
	{"pipe", func(t *testing.T, path, vd string) string {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := syscall.Mkfifo(path, 0o644); err != nil {
			t.Fatal(err)
		}
		return ""
	}},
	{"socket", func(t *testing.T, path, vd string) string {
		shortSocket(t, path)
		return ""
	}},
	{"file over 1 MiB, unreadable to its owner", func(t *testing.T, path, vd string) string {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), maxPolicyFile+4096), 0o000); err != nil {
			t.Fatal(err)
		}
		return ""
	}},
}

// readIfRegular reads path only when it is a regular file: a pipe left in place by a
// failing guard must fail the test, not block it.
func readIfRegular(path string) (string, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	b, err := os.ReadFile(path)
	return string(b), err == nil
}

// withDeadline runs fn and fails the test if it does not return: a pipe that was opened
// for reading would block it.
func withDeadline(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return: the entry was opened for reading", what)
	}
}

// The replacing writer replaces and removes a link, a pipe, a
// socket and an oversized file. It never reads or follows them: the link's target is
// untouched, the pipe is never opened, the oversized file (mode 0, so an open would
// fail) is never opened. The difference line says why nothing was compared.
func TestPolicyWriter_ReplaceModeOverUnreadableEntries(t *testing.T) {
	for _, k := range entryKinds {
		wantNote := policyNotRegular
		if strings.HasPrefix(k.name, "file over") {
			wantNote = policyTooLarge
		}
		t.Run(k.name+"/ReplaceOwned", func(t *testing.T) {
			path, _ := policySeams(t, 0)
			victim := k.setup(t, path, t.TempDir())
			var before victimSnap
			if victim != "" {
				before = snapVictim(t, victim)
			}
			var out bytes.Buffer
			var err error
			withDeadline(t, "ReplaceOwned", func() { _, err = ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, &out) })
			if err != nil {
				t.Fatalf("ReplaceOwned: %v", err)
			}
			if !strings.Contains(out.String(), wantNote) {
				t.Errorf("difference line = %q, want it to say %q", out.String(), wantNote)
			}
			fi, lerr := os.Lstat(path)
			if lerr != nil || !fi.Mode().IsRegular() {
				t.Fatalf("the entry was not replaced by a regular file: %v %v", lerr, fi)
			}
			if o, ok, _ := PolicyOwner(read(t, path)); !ok || o != integrationOwner {
				t.Errorf("the new file is not the integration's: %q", read(t, path))
			}
			if victim != "" && !sameVictim(before, snapVictim(t, victim)) {
				t.Errorf("the link's target was changed")
			}
			if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
				t.Errorf("leftover names: %v", ents)
			}
			// The old entry was never opened, so no flag call was made on it: the one
			// flag call is the final one, on the new file.
			if len(flagSets) != 1 || flagSets[0].flags&ufImmutable == 0 {
				t.Errorf("flag calls = %v, want exactly the final one on the new file", flagSets)
			}
		})
		t.Run(k.name+"/entry swapped after the look is kept", func(t *testing.T) {
			path, _ := policySeams(t, 0)
			k.setup(t, path, t.TempDir())
			const foreign = "<dict>\n    <!-- policy-owner: mdm -->\n    <key>Other</key>\n</dict>\n"
			policyAfterRead = func() {
				_ = os.Remove(path)
				_ = os.WriteFile(path, []byte(foreign), 0o644)
			}
			t.Cleanup(func() { policyAfterRead = func() {} })
			for name, op := range map[string]func() error{
				"ReplaceOwned": func() error {
					_, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, io.Discard)
					return err
				},
				"RemoveInstalled": func() error { _, err := RemoveInstalled(Config{}); return err },
			} {
				withDeadline(t, name, func() {
					if err := op(); err == nil || !strings.Contains(err.Error(), "changed while") {
						t.Errorf("%s over an entry swapped after the look: err = %v", name, err)
					}
				})
				if got, ok := readIfRegular(path); !ok || got != foreign {
					t.Errorf("%s changed the file that was swapped in", name)
				}
			}
		})
		t.Run(k.name+"/RemoveInstalled", func(t *testing.T) {
			path, _ := policySeams(t, 0)
			victim := k.setup(t, path, t.TempDir())
			var before victimSnap
			if victim != "" {
				before = snapVictim(t, victim)
			}
			var err error
			withDeadline(t, "RemoveInstalled", func() { _, err = RemoveInstalled(Config{}) })
			if err != nil {
				t.Fatalf("RemoveInstalled: %v", err)
			}
			if _, lerr := os.Lstat(path); !os.IsNotExist(lerr) {
				t.Errorf("the entry is still there: %v", lerr)
			}
			if victim != "" && !sameVictim(before, snapVictim(t, victim)) {
				t.Errorf("the link's target was changed")
			}
		})
		t.Run(k.name+"/hats rules unchanged", func(t *testing.T) {
			path, _ := policySeams(t, 0)
			k.setup(t, path, t.TempDir())
			before, _ := os.Lstat(path)
			withDeadline(t, "InstallOwned", func() {
				if _, err := InstallOwned(Config{}, []byte(bodyPlist), "hats:abc"); err == nil {
					t.Error("InstallOwned replaced an entry it cannot read")
				}
				if _, err := Remove("hats:abc"); err == nil {
					t.Error("Remove removed an entry it cannot read")
				}
			})
			if now, err := os.Lstat(path); err != nil || !os.SameFile(before, now) {
				t.Errorf("the entry was changed: %v", err)
			}
		})
	}
}

// A folder at the path cannot be replaced by a rename: a clear error, nothing touched.
func TestPolicyWriter_FolderAtThePathIsAnError(t *testing.T) {
	for _, op := range []string{"ReplaceOwned", "RemoveInstalled"} {
		path, _ := policySeams(t, 0)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		inside := filepath.Join(path, "inside")
		_ = os.WriteFile(inside, []byte("keep"), 0o600)
		var err error
		if op == "ReplaceOwned" {
			_, err = ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, io.Discard)
		} else {
			_, err = RemoveInstalled(Config{})
		}
		if err == nil || !strings.Contains(err.Error(), "is a folder") || !strings.Contains(err.Error(), "nothing changed") {
			t.Errorf("%s: err = %v", op, err)
		}
		if string(read(t, inside)) != "keep" {
			t.Errorf("%s: the folder's contents changed", op)
		}
		if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
			t.Errorf("%s: leftover names: %v", op, ents)
		}
	}
}

// An oversized regular file that has the immutable flag still has it cleared (through
// a descriptor) so that it can be replaced; one without the flag is not opened at all.
func TestPolicyWriter_OversizedImmutableFileHasItsFlagCleared(t *testing.T) {
	path, _ := policySeams(t, 0)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), maxPolicyFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	policyImmutable = func(os.FileInfo) bool { return true }
	t.Cleanup(func() { policyImmutable = fileImmutable })
	old, _ := os.Lstat(path)
	if _, err := ReplaceOwned(Config{}, []byte(bodyPlist), integrationOwner, io.Discard); err != nil {
		t.Fatal(err)
	}
	if setOn(old, false) != 1 {
		t.Errorf("the flag of the oversized file was not cleared: %v", flagSets)
	}
}

// ── the difference ────────────────────────────────────────────────────────────

func TestPolicyWriter_DifferenceNamesChangedValuesNeverValues(t *testing.T) {
	// A made-up proxy address with a password in it, joined at run time so the
	// source holds no address that a secret scanner reads as a credential.
	proxy := "http://user:" + "SECRETPW" + "@proxy"
	old := "<dict>\n<key>DnsOverHttpsMode</key>\n<string>automatic</string>\n<key>ProxyServer</key>\n<string>" + proxy + "</string>\n</dict>\n"
	next := "<dict>\n<key>DnsOverHttpsMode</key>\n<string>off</string>\n<key>ProxyServer</key>\n<string>" + proxy + "</string>\n<key>New</key>\n<true/>\n</dict>\n"
	d := PolicyDifference([]byte(old), true, []byte(next))
	for _, want := range []string{"~ DnsOverHttpsMode (value changed)", "+ New"} {
		if !strings.Contains(d, want) {
			t.Errorf("difference lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "ProxyServer") {
		t.Errorf("an unchanged key is named:\n%s", d)
	}
	for _, leak := range []string{"automatic", "SECRETPW", "<string>"} {
		if strings.Contains(d, leak) {
			t.Errorf("the difference prints a value (%q):\n%s", leak, d)
		}
	}
	// A value changed on its own is named (it was reported as "same keys" before).
	d = PolicyDifference([]byte("<dict>\n<key>A</key>\n<string>x</string>\n</dict>\n"), true, []byte("<dict>\n<key>A</key>\n<string>y</string>\n</dict>\n"))
	if !strings.Contains(d, "~ A (value changed)") {
		t.Errorf("a changed value alone is not named:\n%s", d)
	}
}

func TestPolicyWriter_DifferenceSaysWhenOnlyTheMarkerDiffers(t *testing.T) {
	plain := "<dict>\n    <key>A</key>\n    <true/>\n</dict>\n"
	marked, _ := withOwnerMarker([]byte(plain), "integration")
	for name, pair := range map[string][2][]byte{"unmarked to marked": {[]byte(plain), marked}, "other owner to ours": {[]byte(strings.Replace(string(marked), "integration", "hats:abc", 1)), marked}} {
		d := PolicyDifference(pair[0], true, pair[1])
		if !strings.Contains(d, "only the owner marker differs") || strings.Contains(d, "  + ") || strings.Contains(d, "  - ") || strings.Contains(d, "content changed") {
			t.Errorf("%s:\n%s", name, d)
		}
	}
	// A real change next to a marker change is not reported as marker-only.
	d := PolicyDifference([]byte(plain), true, []byte(strings.Replace(string(marked), "<true/>", "<false/>", 1)))
	if strings.Contains(d, "only the owner marker") || !strings.Contains(d, "~ A (value changed)") {
		t.Errorf("marker plus value change:\n%s", d)
	}
}

func TestPolicyWriter_DifferenceStripsControlBytesAndNamesAKeyOnce(t *testing.T) {
	old := "<dict>\n<key>\x1b]0;pwned\x07\x1b[2J</key>\n<key>R</key><key>R</key><key>R</key>\n</dict>\n"
	d := PolicyDifference([]byte(old), true, []byte("<dict>\n<key>B</key>\n</dict>\n"))
	for _, c := range d {
		if c < 0x20 && c != '\n' || c == 0x7f {
			t.Fatalf("a control byte reached the output: %q", d)
		}
	}
	if n := strings.Count(d, "- R\n"); n != 1 {
		t.Errorf("a repeated key is named %d times:\n%s", n, d)
	}
	long := strings.Repeat("k", 5000)
	d = PolicyDifference([]byte("<dict>\n<key>"+long+"</key>\n</dict>\n"), true, []byte("<dict>\n</dict>\n"))
	if len(d) > 1000 {
		t.Errorf("a long key was printed whole (%d bytes)", len(d))
	}
}
