package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The page shows the hat `home` started it for, through the real parent and
// child processes. The fall-back case: no hat named and the default hat throwaway, so the
// first durable hat is used, and the page names that hat.

func (e *env) writeFallbackConfig() {
	e.t.Helper()
	text := "schema_version: 2\ninstallation_id: " + testInstallationID + "\nprofiles_root: " + e.root + "\ndefault_hat: tmp\nhats:\n" +
		"  - name: tmp\n    class: throwaway\n" +
		"  - name: alpha\n    class: durable\n    display_name: Alpha\n    theme_color: \"#112233\"\n" +
		"  - name: beta\n    class: durable\n    display_name: Beta\n" +
		"browser:\n  binary_path: " + e.fake + "\n"
	if err := os.MkdirAll(filepath.Dir(e.cfgPath), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.cfgPath, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// pageHatOf signs in to the page behind an opener file and returns the page hat it serves.
func pageHatOf(t *testing.T, opener string) (*pageClient, string, map[string]any) {
	t.Helper()
	c, ticket, _ := newPageClient(t, opener)
	code, sess := c.do("POST", "/api/session", map[string]string{"ticket": ticket})
	if code != 200 {
		t.Fatalf("session %d %v", code, sess)
	}
	c.key, _ = sess["key"].(string)
	code, st := c.do("GET", "/api/state", nil)
	if code != 200 {
		t.Fatalf("state %d %v", code, st)
	}
	ph, _ := st["page_hat"].(map[string]any)
	return c, ticket, ph
}

func TestPageHat_FallBackShowsTheHatActuallyUsed(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeFallbackConfig()

	rc, out, er := e.run("home", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, `"alpha"`) {
		t.Fatalf("home rc=%d\n%s\n%s", rc, out, er)
	}
	args := pe.browserArgs()
	if len(args) != 1 || !strings.Contains(args[0], "hat-alpha") {
		t.Fatalf("the browser was not started in the first durable hat: %q", args)
	}
	_, _, ph := pageHatOf(t, pe.openers[0])
	if ph["name"] != "alpha" || ph["label"] != "Alpha" || ph["color"] != "#112233" || ph["listed"] != true {
		t.Errorf("the page does not name the hat it was started in: %v", ph)
	}
	// Control: the default hat (throwaway) and the other durable hat are not what it shows.
	if ph["name"] == "tmp" || ph["name"] == "beta" {
		t.Errorf("control: %v", ph)
	}

	// A second page, named for beta, shows beta; the first still shows alpha.
	rc, out, er = e.run("home", "beta", "--config", e.cfgPath)
	if rc != 0 || !strings.Contains(out, `"beta"`) {
		t.Fatalf("home beta rc=%d\n%s\n%s", rc, out, er)
	}
	if len(pe.openers) != 2 {
		t.Fatalf("openers %v", pe.openers)
	}
	_, _, ph2 := pageHatOf(t, pe.openers[1])
	if ph2["name"] != "beta" || ph2["label"] != "Beta" {
		t.Errorf("the second page: %v", ph2)
	}
	// Control: the check made of the first page fails on the second.
	if ph2["name"] == "alpha" {
		t.Error("control: the second page names the first page's hat")
	}
	for _, p := range pe.pids {
		stopPage(t, p)
	}
}

// The ticket in the opener file is bound to the hat `home` started: presented for another
// hat it is refused and stays usable; presented for its own hat it opens the session.
func TestPageHat_TicketFromHomeIsBoundToItsHat(t *testing.T) {
	pe := newPageEnv(t)
	e := pe.env
	e.writeFallbackConfig()
	if rc, _, er := e.run("home", "beta", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("home rc=%d %s", rc, er)
	}
	c, ticket, _ := newPageClient(t, pe.openers[0])
	if code, ans := c.do("POST", "/api/session", map[string]string{"ticket": ticket, "hat": "alpha"}); code != 403 || ans["kind"] != "ticket_hat" {
		t.Errorf("another hat: %d %v", code, ans)
	}
	// Control: the same ticket for its own hat.
	if code, ans := c.do("POST", "/api/session", map[string]string{"ticket": ticket, "hat": "beta"}); code != 200 || ans["key"] == nil {
		t.Errorf("own hat: %d %v", code, ans)
	}
	for _, p := range pe.pids {
		stopPage(t, p)
	}
}
