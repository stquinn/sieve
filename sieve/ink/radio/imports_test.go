package radio

import (
	"strings"
	"testing"

	"sieve/sieve/clocktest"
)

const radioPackage = "sieve/ink/radio"

// bluetoothLibraries are importable only by the radio package.
var bluetoothLibraries = []string{"tinygo.org/x/bluetooth", "github.com/tinygo-org/cbgo"}

func TestImportWalls(t *testing.T) {
	tree := clocktest.FindModuleTree(t)
	imports := tree.Imports(t)
	if len(imports) == 0 {
		t.Fatal("no packages found")
	}
	for pkg, imported := range imports {
		for _, path := range imported {
			for _, library := range bluetoothLibraries {
				if (path == library || strings.HasPrefix(path, library+"/")) && pkg != tree.Path+"/"+radioPackage {
					t.Errorf("package %s imports %s; only %s may", pkg, path, tree.Path+"/"+radioPackage)
				}
			}
			if pkg == tree.Path+"/sieve/ink/link" && (path == tree.Path || strings.HasPrefix(path, tree.Path+"/")) {
				t.Errorf("package %s imports %s; the link protocol imports nothing from this module", pkg, path)
			}
		}
	}
}
