package browser

// Tests for refusals that no earlier test reached (found by comparing every
// message with the tests). Each test reaches the refusal itself, checks its text, and checks that
// nothing was removed. Temporary folders and a temporary home only.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wantErr(t *testing.T, err error, text, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: not refused", what)
	}
	if !strings.Contains(err.Error(), text) {
		t.Errorf("%s: error %q does not hold %q", what, err.Error(), text)
	}
}

// The inspect output is scanned before it is returned; a secret-shaped value fails
// closed and no result comes back. A harmless value passes (control).
func TestInspectProfile_SecretShapedValueFailsClosed(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "Default"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "Default", "Cookies"), []byte("db"), 0o600))
	prev := sqliteQueryFn
	t.Cleanup(func() { sqliteQueryFn = prev })

	sqliteQueryFn = func(_, query string) ([]string, error) {
		if strings.Contains(query, "host_key") {
			return []string{strings.Repeat("A", 48) + ".example.test|5|13200000000000000"}, nil
		}
		return nil, nil
	}
	r, err := InspectProfile(dir)
	wantErr(t, err, "fail-closed: projection contains a secret-shaped value", "secret-shaped domain")
	if r.Exists || len(r.CookieDomains) != 0 {
		t.Errorf("a result came back with the refusal: %+v", r)
	}

	sqliteQueryFn = func(_, query string) ([]string, error) {
		if strings.Contains(query, "host_key") {
			return []string{"example.test|5|13200000000000000"}, nil
		}
		return nil, nil
	}
	r, err = InspectProfile(dir)
	if err != nil || len(r.CookieDomains) != 1 {
		t.Fatalf("control: a harmless value was refused: %+v %v", r, err)
	}
}

// FlushHat with no hat name on the marker-based guard refuses and removes nothing.
func TestFlushHat_EmptyNameRefusedNothingRemoved(t *testing.T) {
	f := newIDFixture(t, "durable",
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", "durable"))
	cfg := f.cfg(testInstallationID, false)
	err := FlushHat(cfg, Hat{Name: "", Durability: "durable", ProfileDir: f.dir}, FlushFull)
	wantErr(t, err, "the hat has no name", "empty hat name")
	survives(t, f.victim, "flush with an empty hat name")
	survives(t, filepath.Join(f.root, RootMarkerName), "flush with an empty hat name")
}

// The purge inside a managed root refuses a folder that is not named hat-<name>.
func TestPurgeThrowaway_NotAHatFolderNameRefused(t *testing.T) {
	f := newIDFixture(t, "throwaway",
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", "throwaway"))
	for _, name := range []string{"scratch", "hat-"} {
		dir := filepath.Join(f.root, name)
		victim := filepath.Join(dir, "victim")
		plantFile(t, victim)
		err := purgeThrowawayProfileFolderLog(dir, f.root, Owner{ID: testInstallationID}, "", true, nil)
		wantErr(t, err, "not a profile directory of this tool (name must start with", "folder "+name)
		survives(t, victim, "purge of "+name)
	}
}

// ValidateManagedRoot: each malformed root is refused with its own sentence; a deep
// absolute folder under a fresh home is accepted (control).
func TestValidateManagedRoot_MalformedRootsRefused(t *testing.T) {
	home := tempHome(t)
	for _, c := range []struct{ root, text string }{
		{"", "managed root must be an absolute path"},
		{"rel/path", "managed root must be an absolute path"},
		{"/a/../b", "managed root must not contain .. elements"},
		{"/", "managed root is too shallow to be a dedicated directory"},
		{"/x", "managed root is too shallow to be a dedicated directory"},
	} {
		wantErr(t, ValidateManagedRoot(c.root, home), c.text, "root "+c.root)
	}
	if err := ValidateManagedRoot(filepath.Join(home, "data", "profiles"), home); err != nil {
		t.Errorf("control: a deep absolute root was refused: %v", err)
	}
}

// A class that is neither durable nor throwaway is refused by profileState,
// profileStateIn and RemoveHatData, and nothing is touched. The configuration loader
// refuses such a class first, so only a direct call reaches these.
func TestClassOtherThanDurableOrThrowawayRefused(t *testing.T) {
	f := newIDFixture(t, "durable",
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", "durable"))
	rh, err := openManagedRoot(f.root, managedHomes(), false, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	const text = "class must be durable or throwaway"
	_, err = profileState(rh, "tmp", "hardened")
	wantErr(t, err, text, "profileState")
	ph, err := os.OpenRoot(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ph.Close()
	_, err = profileStateIn(ph, testOwner, "tmp", "hardened")
	wantErr(t, err, text, "profileStateIn")

	cfg := f.cfg(testInstallationID, false)
	cfg.Hats[0].Durability = "hardened"
	_, err = RemoveHatData(cfg, "tmp", false, Deps{}, never)
	wantErr(t, err, text, "RemoveHatData")
	survives(t, f.victim, "class refusals")
}

// A folder whose marker is this installation's but names another hat is refused by
// profileState and profileStateIn; remove and flush leave the folder.
func TestMarkerNamingAnotherHatRefused(t *testing.T) {
	// The marker body names hat "tmp"; it is planted in the folder of hat "other".
	f := newIDFixture(t, "durable",
		markerBody(2, testInstallationID, "root", ""),
		markerBody(2, testInstallationID, "profile", "durable"))
	otherDir := filepath.Join(f.root, ManagedProfileDirName("other"))
	otherVictim := filepath.Join(otherDir, "victim")
	putMarker(t, filepath.Join(otherDir, ProfileMarkerName), markerBody(2, testInstallationID, "profile", "durable"))
	plantFile(t, otherVictim)

	rh, err := openManagedRoot(f.root, managedHomes(), false, testOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer rh.Close()
	const text = "carries a marker for a different hat; it will not be deleted"
	_, err = profileState(rh, "other", "durable")
	wantErr(t, err, text, "profileState")
	ph, err := os.OpenRoot(otherDir)
	if err != nil {
		t.Fatal(err)
	}
	defer ph.Close()
	_, err = profileStateIn(ph, testOwner, "other", "durable")
	wantErr(t, err, text, "profileStateIn")
	// Control: the same call for the hat the marker names is accepted.
	if st, err := profileState(rh, "tmp", "durable"); err != nil || st != profOwned {
		t.Errorf("control: the hat named by the marker: %q %v", st, err)
	}

	cfg := f.cfg(testInstallationID, false)
	cfg.Hats = append(cfg.Hats, Hat{Name: "other", Durability: "durable", ProfileDir: otherDir})
	_, err = RemoveHatData(cfg, "other", false, Deps{}, never)
	wantErr(t, err, text, "RemoveHatData")
	err = FlushHat(cfg, cfg.Hats[1], FlushFull)
	if err == nil {
		t.Error("FlushHat accepted a folder whose marker names another hat")
	}
	survives(t, otherVictim, "remove and flush of a folder marked for another hat")
}

// withOwnerMarker has three refusals besides the valid case; Remove has the owner check too.
func TestWithOwnerMarker_RefusalsAndRemoveOwner(t *testing.T) {
	const plist = "<plist>\n<dict>\n    <key>A</key>\n</dict>\n</plist>\n"
	for _, c := range []struct {
		what, owner, in, text string
	}{
		{"empty owner", "", plist, "is not valid (1 to 128 of letters, digits and . _ : -)"},
		{"owner of 129 characters", strings.Repeat("a", 129), plist, "is not valid (1 to 128 of letters, digits and . _ : -)"},
		{"owner with a space", "a b", plist, "is not valid (1 to 128 of letters, digits and . _ : -)"},
		{"text that already has a marker", "hats:x", "<dict>\n    <!-- policy-owner: other -->\n</dict>\n", "already carries an owner marker; refusing"},
		{"text with no dict line", "hats:x", "<plist></plist>\n", "has no <dict> line to place the owner marker after"},
	} {
		out, err := withOwnerMarker([]byte(c.in), c.owner)
		wantErr(t, err, c.text, c.what)
		if out != nil {
			t.Errorf("%s: output returned with the refusal", c.what)
		}
	}
	out, err := withOwnerMarker([]byte(plist), "hats:x")
	if err != nil || !strings.Contains(string(out), "<!-- policy-owner: hats:x -->") {
		t.Errorf("control: a valid owner was refused: %v", err)
	}

	// Remove checks the owner name too (as root, through the stand-in for the user check).
	prev := installGeteuid
	installGeteuid = func() int { return 0 }
	t.Cleanup(func() { installGeteuid = prev })
	prevPath := installedPolicyPath
	installedPolicyPath = filepath.Join(t.TempDir(), "com.google.Chrome.plist")
	t.Cleanup(func() { installedPolicyPath = prevPath })
	must(t, os.WriteFile(installedPolicyPath, []byte(plist), 0o644))
	for _, owner := range []string{"", "a b", strings.Repeat("a", 129)} {
		_, err := Remove(owner)
		wantErr(t, err, "is not valid (1 to 128 of letters, digits and . _ : -)", "Remove("+owner+")")
	}
	survives(t, installedPolicyPath, "Remove with an invalid owner")
}
