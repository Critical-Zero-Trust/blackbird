package hats

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

type policyCalls struct {
	installs []string // owners
	removes  []string
	plist    []byte
	fail     error
}

func (e *env) recordPolicy() *policyCalls {
	c := &policyCalls{}
	e.a.policyInstall = func(_ browser.Config, plist []byte, owner string) (string, error) {
		c.installs = append(c.installs, owner)
		c.plist = plist
		return "installed (test)", c.fail
	}
	e.a.policyRemove = func(owner string) (string, error) {
		c.removes = append(c.removes, owner)
		return "removed (test)", c.fail
	}
	return c
}

func TestPolicy_InstallStatesEffectThenWritesOnce(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	rc, out, er := e.run("policy", "install", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, er)
	}
	for _, want := range []string{"EVERY Chrome profile", "password manager", "file system read and\n    write access", "administrator rights", "hats:" + testInstallationID, "installed (test)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "password manager") > strings.Index(out, "installed (test)") {
		t.Error("the effect is stated after the write")
	}
	if len(c.installs) != 1 || c.installs[0] != "hats:"+testInstallationID {
		t.Errorf("installs = %v", c.installs)
	}
	if !strings.Contains(string(c.plist), "<dict>") {
		t.Error("no plist was passed to the writer")
	}
}

func TestPolicy_DryRunWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	rc, out, _ := e.run("policy", "install", "--dry-run", "--config", e.cfgPath)
	if rc != 0 || len(c.installs) != 0 || !strings.Contains(out, "dry run: nothing written") {
		t.Errorf("rc=%d installs=%v out=%s", rc, c.installs, out)
	}
}

func TestPolicy_RemoveUsesThisInstallationsOwner(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	if rc, _, er := e.run("policy", "remove", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("rc=%d %s", rc, er)
	}
	if len(c.removes) != 1 || c.removes[0] != "hats:"+testInstallationID {
		t.Errorf("removes = %v", c.removes)
	}
}

// A refusal from the writer is a runtime failure with the reason on stderr.
func TestPolicy_RefusalIsReported(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	c.fail = errors.New("another tool owns it")
	for _, sub := range []string{"install", "remove"} {
		rc, _, er := e.run("policy", sub, "--config", e.cfgPath)
		if rc != 1 || !strings.Contains(er, "another tool owns it") {
			t.Errorf("%s: rc=%d %q", sub, rc, er)
		}
	}
}

func TestPolicy_UsageErrors(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	for _, args := range [][]string{
		{"policy"}, {"policy", "bogus"}, {"policy", "install", "extra"}, {"policy", "remove", "--dry-run"},
	} {
		if rc, _, _ := e.run(append(args, "--config", e.cfgPath)...); rc != 2 {
			t.Errorf("%v: rc=%d, want 2", args, rc)
		}
	}
	if len(c.installs)+len(c.removes) != 0 {
		t.Error("a usage error reached the writer")
	}
}

// plan and status never write the policy; plan states its effect.
func TestPolicy_PlanStatesEffectAndNeverWrites(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	_, plan, _ := e.run("plan", "--config", e.cfgPath)
	e.run("status", "--config", e.cfgPath)
	e.run("launch", "keep", "--config", e.cfgPath)
	if !strings.Contains(plan, "EVERY Chrome profile") || !strings.Contains(plan, "administrator rights") {
		t.Errorf("plan does not state the effect:\n%s", plan)
	}
	if len(c.installs)+len(c.removes) != 0 {
		t.Error("plan, status or launch reached the policy writer")
	}
}

// plan names what is there now, and an unreadable file is not called another tool's.
func TestPolicy_PlanStateText(t *testing.T) {
	own := "hats:" + testInstallationID
	for name, c := range map[string]struct {
		state browser.PolicyInfo
		want  string
	}{
		"absent":     {browser.PolicyInfo{}, "no file"},
		"unreadable": {browser.PolicyInfo{Exists: true, Err: errors.New("permission denied")}, "cannot be read (permission denied)"},
		"unmarked":   {browser.PolicyInfo{Exists: true}, "present, no owner marker (another tool owns it"},
		"malformed":  {browser.PolicyInfo{Exists: true, Malformed: true}, "present, its owner marker is unreadable"},
		"foreign":    {browser.PolicyInfo{Exists: true, Marked: true, Owner: "other"}, "present, marked as owned by other (another owner; blackbird hats would refuse"},
		"ours":       {browser.PolicyInfo{Exists: true, Marked: true, Owner: own}, "present, marked as owned by " + own + " (this installation)"},
	} {
		e := newEnv(t)
		e.writeConfig("")
		st := c.state
		e.a.policyState = func() browser.PolicyInfo { return st }
		_, out, _ := e.run("plan", "--config", e.cfgPath)
		if !strings.Contains(out, "state now: "+c.want) {
			t.Errorf("%s: plan lacks %q:\n%s", name, c.want, out)
		}
	}
}

// --dry-run says when a real install would be refused, and counts the marker.
func TestPolicy_DryRunSaysWhenRefused(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	e.a.euid = func() int { return 0 }
	c := e.recordPolicy()
	e.run("policy", "install", "--config", e.cfgPath)
	_, clean, _ := e.run("policy", "install", "--dry-run", "--config", e.cfgPath)
	if strings.Contains(clean, "would be refused") {
		t.Errorf("a clean dry run predicts a refusal:\n%s", clean)
	}
	e.a.euid = func() int { return 501 }
	e.a.policyState = func() browser.PolicyInfo { return browser.PolicyInfo{Exists: true} }
	_, out, _ := e.run("policy", "install", "--dry-run", "--config", e.cfgPath)
	for _, want := range []string{"it needs root", "no owner marker"} {
		if !strings.Contains(out, "a real install would be refused: ") || !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	marked, _ := browser.MarkedPolicy(c.plist, "hats:"+testInstallationID)
	if !strings.Contains(clean, strconv.Itoa(len(marked))+" bytes of policy, with the owner marker") {
		t.Errorf("dry run does not count the marker (%d bytes):\n%s", len(marked), clean)
	}
}

// The effect text names only settings the policy file really holds: sign-in, secure DNS, WebRTC,
// extension installation and the download folder are written; the home page and the new tab page are not.
func TestPolicy_EffectTextNamesOnlyWrittenSettings(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	c := e.recordPolicy()
	rc, out, er := e.run("policy", "install", "--config", e.cfgPath)
	if rc != 0 {
		t.Fatalf("rc=%d %s", rc, er)
	}
	plist := string(c.plist)
	for _, key := range []string{"BrowserSignin", "DnsOverHttpsMode", "WebRtcIPHandling", "ExtensionInstallBlocklist", "DownloadDirectory"} {
		if !strings.Contains(plist, "<key>"+key+"</key>") {
			t.Errorf("the policy file does not hold %s", key)
		}
	}
	for _, key := range []string{"HomepageLocation", "NewTabPageLocation"} {
		if strings.Contains(plist, "<key>"+key+"</key>") {
			t.Errorf("the policy file holds %s: the effect text must then name it", key)
		}
	}
	for _, word := range []string{"home page", "new tab page", "extension installation"} {
		has := strings.Contains(out, word)
		if word == "extension installation" && !has {
			t.Errorf("the effect text does not name %q", word)
		}
		if word != "extension installation" && has {
			t.Errorf("the effect text names %q, which the policy file does not hold:\n%s", word, out)
		}
	}
}
