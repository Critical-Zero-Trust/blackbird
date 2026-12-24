package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

// Tests of the legacy purge rule and the flush guard use one fixed folder name. These
// helpers supply it, so the tests can call the functions with a folder path only; the
// production code takes the name from Config.Names.LegacyFolder.

const testLegacyFolder = "legacy-browser"

var testNames = Names{LegacyFolder: testLegacyFolder}

func namesFile() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "testdata", "names-neutral.json")
}

// fullTestNames is a complete set of example names, read from testdata/names-neutral.json.
func fullTestNames() Names {
	b, err := os.ReadFile(namesFile())
	if err != nil {
		panic(err)
	}
	var n Names
	if err := json.Unmarshal(b, &n); err != nil {
		panic(err)
	}
	return n
}

func safeToPurge(dir string) bool { return safeToPurgeFolder(dir, testLegacyFolder) }

func safeToPurgeIn(dir, root string) bool { return safeToPurgeInFolder(dir, root, testLegacyFolder) }

func purgeThrowawayProfile(dir string) error {
	return purgeThrowawayProfileIn(dir, "", Owner{})
}

func purgeThrowawayProfileIn(dir, root string, own Owner) error {
	return purgeThrowawayProfileFolder(dir, root, own, testLegacyFolder)
}

func flushPathGuard(dir string) error {
	_, err := flushGuardResolved(dir, testLegacyFolder)
	return err
}

func FlushProfile(dir string, scope FlushScope) error {
	return Config{Names: testNames}.FlushProfile(dir, scope)
}

func InspectProfile(dir string) (InspectResult, error) {
	return Config{Names: testNames}.InspectProfile(dir)
}
