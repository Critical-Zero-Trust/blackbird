package hatsconfig

// Deleting by identity: WriteInstallRecord's error paths never delete by name.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteInstallRecord_NoDeleteByName(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "hatsconfig.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "WriteInstallRecord" {
			continue
		}
		found = true
		ast.Inspect(fn, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "os" && strings.HasPrefix(s.Sel.Name, "Remove") {
					t.Errorf("WriteInstallRecord calls os.%s at %s", s.Sel.Name, fset.Position(c.Pos()))
				}
			}
			return true
		})
	}
	if !found {
		t.Fatal("WriteInstallRecord not found")
	}
}

// A successful write leaves exactly the record: no temporary file.
func TestWriteInstallRecord_SuccessLeavesOnlyTheRecord(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, InstallRecordName)
	if err := WriteInstallRecord(p, &InstallRecord{}); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(dir)
	if len(es) != 1 || es[0].Name() != InstallRecordName {
		t.Errorf("directory holds %v", es)
	}
}
