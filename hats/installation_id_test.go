package hats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/browser"
)

const otherInstallationID = "fedcba9876543210fedcba9876543210"

func rootBody(id string) string {
	s := `{"tool":"hats-managed","version":`
	if id == "" {
		return s + `1,"kind":"root"}` + "\n"
	}
	return s + `2,"installation":"` + id + `","kind":"root"}` + "\n"
}

func keepBody(id string) string {
	s := `{"tool":"hats-managed","version":`
	if id == "" {
		return s + `1,"kind":"profile","hat":"keep","class":"durable"}` + "\n"
	}
	return s + `2,"installation":"` + id + `","kind":"profile","hat":"keep","class":"durable"}` + "\n"
}

// plantMarkedRoot writes the root and the "keep" profile markers as raw bytes (id ""
// means version 1) and a victim file in the profile.
func plantMarkedRoot(t *testing.T, e *env, id string) (victim string) {
	t.Helper()
	for p, b := range map[string]string{
		filepath.Join(e.root, browser.RootMarkerName):                rootBody(id),
		filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName): keepBody(id),
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return plant(t, filepath.Join(e.root, "hat-keep"))
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLaunchRefusesRootMarkedByAnotherInstallation(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	original := readFile(t, e.cfgPath)
	victim := plantMarkedRoot(t, e, testInstallationID)
	args := filepath.Join(filepath.Dir(e.fake), "args.txt")

	foreign := strings.Replace(original, testInstallationID, otherInstallationID, 1)
	if foreign == original {
		t.Fatal("fixture did not change the id")
	}
	if err := os.WriteFile(e.cfgPath, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{{}, {"--adopt-legacy-markers"}} {
		rc, _, er := e.run(append([]string{"launch", "keep", "--config", e.cfgPath}, extra...)...)
		if rc != 1 || er == "" || !strings.Contains(er, "another installation") {
			t.Errorf("%v: launch against another installation's root: rc=%d %q", extra, rc, er)
		}
		if !exists(victim) || exists(args) {
			t.Errorf("%v: victim survives=%v, browser started=%v", extra, exists(victim), exists(args))
		}
	}
	for _, cmd := range []string{"plan", "status"} {
		rc, out, _ := e.run(cmd, "--config", e.cfgPath)
		if rc != 0 || !strings.Contains(out, "NOT OWNED") || !strings.Contains(out, "launch will refuse") {
			t.Errorf("%s does not show the refusal: rc=%d\n%s", cmd, rc, out)
		}
	}

	// negative control: the owning installation launches against the same root.
	if err := os.WriteFile(e.cfgPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
		t.Fatalf("owner launch rc=%d %s", rc, er)
	}
	if !exists(victim) || !exists(args) {
		t.Errorf("owner launch: victim survives=%v, browser started=%v", exists(victim), exists(args))
	}
}

func TestLaunchAdoptLegacyMarkersIsExplicit(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	victim := plantMarkedRoot(t, e, "")
	args := filepath.Join(filepath.Dir(e.fake), "args.txt")
	rootMarker := filepath.Join(e.root, browser.RootMarkerName)
	profMarker := filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName)

	rc, _, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 1 || er == "" || exists(args) || !exists(victim) {
		t.Fatalf("plain launch against version 1 markers: rc=%d %q started=%v victim=%v", rc, er, exists(args), exists(victim))
	}
	if !strings.Contains(er, "adoption") {
		t.Errorf("the refusal does not name the adoption option: %q", er)
	}
	if readFile(t, rootMarker) != rootBody("") || readFile(t, profMarker) != keepBody("") {
		t.Error("a refused launch rewrote the markers")
	}
	for _, cmd := range []string{"plan", "status"} {
		if _, out, _ := e.run(cmd, "--config", e.cfgPath); !strings.Contains(out, "NOT OWNED") {
			t.Errorf("%s does not show the refusal:\n%s", cmd, out)
		}
	}

	// negative control: with the explicit option the same launch proceeds and rewrites.
	rc, _, er = e.run("launch", "keep", "--config", e.cfgPath, "--adopt-legacy-markers")
	if rc != 0 {
		t.Fatalf("adopting launch rc=%d %s", rc, er)
	}
	if !exists(args) || !exists(victim) {
		t.Errorf("adopting launch: started=%v victim=%v", exists(args), exists(victim))
	}
	if readFile(t, rootMarker) != rootBody(testInstallationID) || readFile(t, profMarker) != keepBody(testInstallationID) {
		t.Error("markers were not rewritten as version 2 with the configured id")
	}
	// afterwards no option is needed.
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 {
		t.Errorf("launch after adoption rc=%d %s", rc, er)
	}
}

func TestPlanShowsVersion1ProfileMarkerRefusal(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	victim := plantMarkedRoot(t, e, testInstallationID)
	if err := os.WriteFile(filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName), []byte(keepBody("")), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"plan", "status"} {
		_, out, _ := e.run(cmd, "--config", e.cfgPath)
		if !strings.Contains(out, "INVALID (launch will refuse)") || !strings.Contains(out, "version 1 marker") {
			t.Errorf("%s does not show the version 1 profile refusal:\n%s", cmd, out)
		}
	}
	if rc, _, _ := e.run("launch", "keep", "--config", e.cfgPath); rc != 1 || !exists(victim) {
		t.Errorf("launch against a version 1 profile marker: rc=%d victim=%v", rc, exists(victim))
	}
	// control: the same profile with a version 2 marker is shown as owned.
	if err := os.WriteFile(filepath.Join(e.root, "hat-keep", browser.ProfileMarkerName), []byte(keepBody(testInstallationID)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := e.run("plan", "--config", e.cfgPath); !strings.Contains(out, "carries this tool's ownership marker") {
		t.Errorf("plan does not show the owned profile:\n%s", out)
	}
}

func TestLaunchRefusesVersion1Config(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	text := strings.Replace(readFile(t, e.cfgPath), "schema_version: 2\ninstallation_id: "+testInstallationID+"\n", "schema_version: 1\n", 1)
	if err := os.WriteFile(e.cfgPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, _, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "installation_id") || exists(e.root) {
		t.Errorf("version 1 config: rc=%d %q root created=%v", rc, er, exists(e.root))
	}

	// control: the same environment with the version 2 configuration launches.
	e.writeConfig("")
	if rc, _, er := e.run("launch", "keep", "--config", e.cfgPath); rc != 0 || !exists(e.root) {
		t.Errorf("control: version 2 config: rc=%d %q root created=%v", rc, er, exists(e.root))
	}
}

// The refusal a user sees for a version 1 marker names the exact option.
func TestLaunchVersion1RefusalText(t *testing.T) {
	e := newEnv(t)
	e.writeConfig("")
	plantMarkedRoot(t, e, "")
	rc, _, er := e.run("launch", "keep", "--config", e.cfgPath)
	if rc != 1 || !strings.Contains(er, "version 1 marker") || !strings.Contains(er, "blackbird hats launch --adopt-legacy-markers") || strings.Contains(er, "Choose a new or empty") {
		t.Errorf("version 1 refusal: rc=%d %q", rc, er)
	}
	// control: a configuration that owns the markers gets no refusal.
	e2 := newEnv(t)
	e2.writeConfig("")
	plantMarkedRoot(t, e2, testInstallationID)
	if rc, _, er := e2.run("launch", "keep", "--config", e2.cfgPath); rc != 0 {
		t.Errorf("control launch rc=%d %q", rc, er)
	}
}
