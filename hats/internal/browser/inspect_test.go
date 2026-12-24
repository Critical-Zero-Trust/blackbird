package browser

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ── fixtures ──────────────────────────────────────────────────────────────────

// makeProfileDir creates a temp profile directory tree that mimics a real Chrome
// durable profile. Returns the profile dir path.
//
// Layout:
//
//	<dir>/
//	  Default/
//	    Cookies
//	    Cookies-journal
//	    Network/
//	      Cookies
//	      Cookies-journal
//	    Login Data
//	    Login Data-journal
//	    Login Data For Account
//	    Cache/                   (directory)
//	    Code Cache/
//	    GPUCache/
//	    DawnGraphiteCache/
//	    DawnWebGPUCache/
//	    History
//	    History-journal
//	    Visited Links
//	    Top Sites
//	    Top Sites-journal
//	    Preferences             (should survive all selective flushes)
func makeProfileDir(t *testing.T) string {
	t.Helper()
	dir := legacyBrowserDir(t)
	defaultDir := filepath.Join(dir, "Default")
	networkDir := filepath.Join(defaultDir, "Network")
	must(t, os.MkdirAll(networkDir, 0o700))

	// Sentinel file that must survive selective flushes.
	must(t, os.WriteFile(filepath.Join(defaultDir, "Preferences"), []byte(`{}`), 0o600))

	// Cookies (two locations).
	must(t, os.WriteFile(filepath.Join(defaultDir, "Cookies"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Cookies-journal"), []byte("j"), 0o600))
	must(t, os.WriteFile(filepath.Join(networkDir, "Cookies"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(networkDir, "Cookies-journal"), []byte("j"), 0o600))

	// Logins.
	must(t, os.WriteFile(filepath.Join(defaultDir, "Login Data"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Login Data-journal"), []byte("j"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Login Data For Account"), []byte("db"), 0o600))

	// Cache (directories with a sentinel file inside each).
	for _, d := range []string{"Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache"} {
		cdir := filepath.Join(defaultDir, d)
		must(t, os.MkdirAll(cdir, 0o700))
		must(t, os.WriteFile(filepath.Join(cdir, "data"), []byte("x"), 0o600))
	}

	// History.
	must(t, os.WriteFile(filepath.Join(defaultDir, "History"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "History-journal"), []byte("j"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Visited Links"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Top Sites"), []byte("db"), 0o600))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Top Sites-journal"), []byte("j"), 0o600))

	return dir
}

// legacyBrowserDir returns a not-yet-created profile folder <temp>/legacy-browser/g,
// the shape the flush guard accepts.
func legacyBrowserDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "legacy-browser", "g")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fileExists reports whether path exists (file or directory).
func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// ── FlushProfile tests ────────────────────────────────────────────────────────

func TestFlushProfile_Full_RemovesAllChildren(t *testing.T) {
	dir := makeProfileDir(t)

	if err := FlushProfile(dir, FlushFull); err != nil {
		t.Fatalf("FlushProfile full: %v", err)
	}

	// The dir itself must still exist at 0700.
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("profile dir must still exist after full flush: %v", err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("profile dir perm: got %o, want 0700", fi.Mode().Perm())
	}

	// No children must remain.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Errorf("expected empty dir after full flush; remaining: %v", names)
	}
}

func TestFlushProfile_Full_NonExistentDir_NoError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "legacy-browser", "nonexistent")
	if err := FlushProfile(dir, FlushFull); err != nil {
		t.Fatalf("FlushProfile full on nonexistent dir must not error: %v", err)
	}
}

func TestFlushProfile_Cookies_RemovesCookiesOnly(t *testing.T) {
	dir := makeProfileDir(t)
	defaultDir := filepath.Join(dir, "Default")

	if err := FlushProfile(dir, FlushCookies); err != nil {
		t.Fatalf("FlushProfile cookies: %v", err)
	}

	// Cookies must be gone.
	for _, p := range []string{
		filepath.Join(defaultDir, "Cookies"),
		filepath.Join(defaultDir, "Cookies-journal"),
		filepath.Join(defaultDir, "Network", "Cookies"),
		filepath.Join(defaultDir, "Network", "Cookies-journal"),
	} {
		if fileExists(p) {
			t.Errorf("expected %s to be removed by cookies flush", p)
		}
	}

	// Login Data and History must be intact (from another category).
	for _, p := range []string{
		filepath.Join(defaultDir, "Login Data"),
		filepath.Join(defaultDir, "History"),
		filepath.Join(defaultDir, "Preferences"),
	} {
		if !fileExists(p) {
			t.Errorf("expected %s to survive cookies flush", p)
		}
	}
}

func TestFlushProfile_Logins_RemovesLoginsOnly(t *testing.T) {
	dir := makeProfileDir(t)
	defaultDir := filepath.Join(dir, "Default")

	if err := FlushProfile(dir, FlushLogins); err != nil {
		t.Fatalf("FlushProfile logins: %v", err)
	}

	// Logins must be gone.
	for _, p := range []string{
		filepath.Join(defaultDir, "Login Data"),
		filepath.Join(defaultDir, "Login Data-journal"),
		filepath.Join(defaultDir, "Login Data For Account"),
	} {
		if fileExists(p) {
			t.Errorf("expected %s to be removed by logins flush", p)
		}
	}

	// Cookies, History, Preferences must be intact.
	for _, p := range []string{
		filepath.Join(defaultDir, "Cookies"),
		filepath.Join(defaultDir, "History"),
		filepath.Join(defaultDir, "Preferences"),
	} {
		if !fileExists(p) {
			t.Errorf("expected %s to survive logins flush", p)
		}
	}
}

func TestFlushProfile_Cache_RemovesCacheOnly(t *testing.T) {
	dir := makeProfileDir(t)
	defaultDir := filepath.Join(dir, "Default")

	if err := FlushProfile(dir, FlushCache); err != nil {
		t.Fatalf("FlushProfile cache: %v", err)
	}

	// Cache dirs must be gone.
	for _, d := range []string{"Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache"} {
		if fileExists(filepath.Join(defaultDir, d)) {
			t.Errorf("expected Cache dir %q to be removed", d)
		}
	}

	// Cookies, Login Data, History, Preferences must survive.
	for _, p := range []string{
		filepath.Join(defaultDir, "Cookies"),
		filepath.Join(defaultDir, "Login Data"),
		filepath.Join(defaultDir, "History"),
		filepath.Join(defaultDir, "Preferences"),
	} {
		if !fileExists(p) {
			t.Errorf("expected %s to survive cache flush", p)
		}
	}
}

func TestFlushProfile_History_RemovesHistoryOnly(t *testing.T) {
	dir := makeProfileDir(t)
	defaultDir := filepath.Join(dir, "Default")

	if err := FlushProfile(dir, FlushHistory); err != nil {
		t.Fatalf("FlushProfile history: %v", err)
	}

	// History items must be gone.
	for _, p := range []string{
		filepath.Join(defaultDir, "History"),
		filepath.Join(defaultDir, "History-journal"),
		filepath.Join(defaultDir, "Visited Links"),
		filepath.Join(defaultDir, "Top Sites"),
		filepath.Join(defaultDir, "Top Sites-journal"),
	} {
		if fileExists(p) {
			t.Errorf("expected %s to be removed by history flush", p)
		}
	}

	// Cookies, Login Data, Cache, Preferences must survive.
	for _, p := range []string{
		filepath.Join(defaultDir, "Cookies"),
		filepath.Join(defaultDir, "Login Data"),
		filepath.Join(defaultDir, "Cache"),
		filepath.Join(defaultDir, "Preferences"),
	} {
		if !fileExists(p) {
			t.Errorf("expected %s to survive history flush", p)
		}
	}
}

func TestFlushProfile_SingletonLock_RefusesFlush(t *testing.T) {
	dir := makeProfileDir(t)

	// Place a SingletonLock symlink (Chrome writes a symlink on macOS).
	lockPath := filepath.Join(dir, "SingletonLock")
	if err := os.Symlink("/proc/123", lockPath); err != nil {
		// If symlink fails (e.g. cross-device), try a regular file.
		if err2 := os.WriteFile(lockPath, nil, 0o600); err2 != nil {
			t.Fatalf("create SingletonLock: %v", err)
		}
	}

	// All scopes must refuse.
	for _, scope := range []FlushScope{FlushFull, FlushCookies, FlushLogins, FlushCache, FlushHistory} {
		err := FlushProfile(dir, scope)
		if err == nil {
			t.Errorf("FlushProfile %s: expected error when SingletonLock present, got nil", scope)
		}
		// Must not have deleted the lock file itself.
		if !fileExists(lockPath) {
			t.Errorf("FlushProfile %s: SingletonLock was removed, nothing should be deleted", scope)
		}
		// Verify some content files still exist (nothing was deleted).
		pref := filepath.Join(dir, "Default", "Preferences")
		if !fileExists(pref) {
			t.Errorf("FlushProfile %s: Preferences was deleted despite SingletonLock", scope)
		}
	}
}

func TestFlushProfile_SelectiveIdempotent_MissingPathsOK(t *testing.T) {
	// Flush an empty Default/ dir — all selective paths are missing → no error.
	dir := legacyBrowserDir(t)
	must(t, os.MkdirAll(filepath.Join(dir, "Default"), 0o700))
	for _, scope := range []FlushScope{FlushCookies, FlushLogins, FlushCache, FlushHistory} {
		if err := FlushProfile(dir, scope); err != nil {
			t.Errorf("FlushProfile %s on empty Default/ should not error: %v", scope, err)
		}
	}
}

func TestFlushProfile_UnknownScope_Errors(t *testing.T) {
	dir := makeProfileDir(t)
	if err := FlushProfile(dir, "bogus"); err == nil {
		t.Error("expected error for unknown scope, got nil")
	}
}

// ── InspectProfile tests ──────────────────────────────────────────────────────

// TestInspectProfile_NoDirReturnsNotExists checks that an absent directory is
// handled gracefully (Exists:false, no error).
func TestInspectProfile_NoDirReturnsNotExists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "no-such-profile")
	r, err := InspectProfile(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Exists {
		t.Error("expected Exists:false for absent dir")
	}
}

// TestInspectProfile_NoDBFallback checks the degraded / FS-metadata path when
// no DB files are present (or sqlite3 is absent). Must not error or panic.
func TestInspectProfile_NoDBFallback(t *testing.T) {
	dir := t.TempDir()
	// Install a stub sqliteQueryFn that always errors.
	prev := sqliteQueryFn
	sqliteQueryFn = func(_, _ string) ([]string, error) {
		return nil, fmt.Errorf("sqlite3 stub: not available")
	}
	t.Cleanup(func() { sqliteQueryFn = prev })

	// Profile dir exists but has no DB files → Exists:true, empty results, no error.
	r, err := InspectProfile(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !r.Exists {
		t.Error("expected Exists:true")
	}
	if len(r.CookieDomains) != 0 || len(r.LoginOrigins) != 0 {
		t.Error("expected empty cookie/login results when no DB files present")
	}
}

// TestInspectProfile_DegradedWhenSqliteFails checks that when DBs exist but
// sqlite3 errors, the result is Degraded:true.
func TestInspectProfile_DegradedWhenSqliteFails(t *testing.T) {
	dir := t.TempDir()
	defaultDir := filepath.Join(dir, "Default")
	must(t, os.MkdirAll(defaultDir, 0o700))
	// Write a non-empty Cookies file so cookieDBPath() finds it.
	must(t, os.WriteFile(filepath.Join(defaultDir, "Cookies"), []byte("not a sqlite db"), 0o600))

	// Stub sqlite3 to fail.
	prev := sqliteQueryFn
	sqliteQueryFn = func(_, _ string) ([]string, error) {
		return nil, fmt.Errorf("sqlite3 stub: exec error")
	}
	t.Cleanup(func() { sqliteQueryFn = prev })

	r, err := InspectProfile(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !r.Exists {
		t.Error("expected Exists:true")
	}
	if !r.Degraded {
		t.Error("expected Degraded:true when sqlite3 fails on existing DB")
	}
}

// TestInspectProfile_NoCredentialFields checks that the InspectResult JSON
// contains no password, username, or secret fields.
func TestInspectProfile_NoCredentialFields(t *testing.T) {
	dir := t.TempDir()
	defaultDir := filepath.Join(dir, "Default")
	must(t, os.MkdirAll(defaultDir, 0o700))
	must(t, os.WriteFile(filepath.Join(defaultDir, "Cookies"), []byte("db"), 0o600))

	// Stub sqlite3 to return some benign metadata rows.
	prev := sqliteQueryFn
	sqliteQueryFn = func(dbPath, query string) ([]string, error) {
		if strings.Contains(query, "host_key") {
			return []string{"example.com|5|13200000000000000"}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { sqliteQueryFn = prev })

	r, err := InspectProfile(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	b, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := strings.ToLower(string(b))
	for _, badField := range []string{"password", "username_value", "password_value", "secret"} {
		if strings.Contains(s, badField) {
			t.Errorf("InspectResult JSON contains disallowed field %q", badField)
		}
	}
	// Verify the allowed field is present.
	if !strings.Contains(string(b), "host_key") && !strings.Contains(string(b), "example.com") {
		t.Error("expected host_key or domain in result")
	}
}

// TestInspectProfile_RealSqlite3 uses /usr/bin/sqlite3 to create a tiny fixture
// Cookies database and verifies the real parse path. Skips if sqlite3 is absent.
func TestInspectProfile_RealSqlite3(t *testing.T) {
	const sqlite3Bin = "/usr/bin/sqlite3"
	if _, err := os.Stat(sqlite3Bin); err != nil {
		t.Skipf("skipping: %s not available", sqlite3Bin)
	}

	dir := t.TempDir()
	defaultDir := filepath.Join(dir, "Default")
	must(t, os.MkdirAll(defaultDir, 0o700))

	// Create a minimal Cookies schema + one row via sqlite3.
	cookieDB := filepath.Join(defaultDir, "Cookies")
	createSQL := `CREATE TABLE cookies (
		host_key TEXT,
		last_access_utc INTEGER,
		name TEXT,
		value TEXT
	);
	INSERT INTO cookies VALUES ('example.com', 13200000000000000, 'session', 'abc');
	INSERT INTO cookies VALUES ('example.com', 13200000000000001, 'pref', 'xyz');
	INSERT INTO cookies VALUES ('other.com', 13200000000000002, 'tok', 'tok1');`
	cmd := exec.Command(sqlite3Bin, cookieDB)
	cmd.Stdin = strings.NewReader(createSQL)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create fixture DB: %v\n%s", err, out)
	}

	r, err := InspectProfile(dir)
	if err != nil {
		t.Fatalf("InspectProfile: %v", err)
	}
	if !r.Exists {
		t.Error("expected Exists:true")
	}
	if r.Degraded {
		t.Error("expected Degraded:false with real sqlite3")
	}
	if r.Totals.CookieDomainCount == 0 {
		t.Error("expected at least one cookie domain")
	}
	if r.Totals.CookieTotal == 0 {
		t.Error("expected at least one cookie in total")
	}
	// Verify no credential fields in JSON.
	b, _ := json.Marshal(r)
	s := strings.ToLower(string(b))
	for _, bad := range []string{"password_value", "username_value"} {
		if strings.Contains(s, bad) {
			t.Errorf("result JSON contains disallowed field %q", bad)
		}
	}
}

// TestChromeEpochToRFC3339 tests the epoch conversion helper.
func TestChromeEpochToRFC3339(t *testing.T) {
	// A known Chrome timestamp: 13200000000000000 microseconds since 1601-01-01
	// = 1601-01-01 + 13200000000000000/1e6 - 11644473600 seconds from epoch.
	result := chromeEpochToRFC3339("13200000000000000")
	if result == "" || result == "13200000000000000" {
		t.Errorf("expected RFC3339 string, got %q", result)
	}
	if !strings.Contains(result, "T") {
		t.Errorf("expected ISO timestamp, got %q", result)
	}
	// Zero / empty → empty string.
	if got := chromeEpochToRFC3339("0"); got != "" {
		t.Errorf("chromeEpochToRFC3339(0) = %q, want empty", got)
	}
	if got := chromeEpochToRFC3339(""); got != "" {
		t.Errorf("chromeEpochToRFC3339('') = %q, want empty", got)
	}
}
