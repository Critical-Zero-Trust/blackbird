package hats

import (
	"os"
	"path/filepath"
)

// Paths from this package's folder to the pages and packages of the module. The tests use these
// and do not spell a path to a page or to another package themselves.
var (
	pagesPath         = ".." // the folder of README.md, SECURITY.md and the other pages beside them
	modulePath        = ".." // the module's root
	internalPath      = "internal"
	blackbirdPath     = filepath.Join("..", "cmd", "blackbird")
	installScriptPath = filepath.Join("..", "install.sh")
	recipePath        = filepath.Join("..", "Formula", "blackbird.rb")
)

// Scripts whose check ids the claims page names. When they are not present, none of these files
// exists and the checks that need them are skipped.
var (
	scenarioTier1File = "no-such-scenario-file"
	scenarioTier2Glob = "no-such-scenario-file-*"
	journeyFiles      = []string{"no-such-journey-file"}
)

// readDoc reads a page.
var readDoc = os.ReadFile

// rootFile is the path of a page that sits at the root of the repository (README.md,
// SECURITY.md, MAINTENANCE.md, CHANGELOG.md, CONTRIBUTING.md).
func rootFile(name string) string { return filepath.Join(pagesPath, name) }

// installScript is the path of install.sh.
func installScript() string { return installScriptPath }

// formulaPath is the path of the Homebrew recipe.
func formulaPath() string { return recipePath }

// internalDir is the path of an internal package.
func internalDir(name string) string { return filepath.Join(internalPath, name) }

// moduleFile is the path of a file named as CLAIMS.md names it: relative to the module's root.
func moduleFile(rel string) string { return filepath.Join(modulePath, filepath.FromSlash(rel)) }

// blackbirdDir is the folder of the blackbird program's main package.
func blackbirdDir() string { return blackbirdPath }
