package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/Kybern-Nexus/kybern-api/internal/"

var businessModules = map[string]struct{}{
	"academy":    {},
	"admin":      {},
	"billing":    {},
	"consulting": {},
	"content":    {},
	"identity":   {},
	"workforce":  {},
}

func TestBusinessModulesDoNotImportEachOther(t *testing.T) {
	internalRoot := filepath.Clean("..")

	err := fs.WalkDir(
		osDirFS(internalRoot),
		".",
		func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}

			parts := strings.Split(filepath.ToSlash(path), "/")
			sourceModule := parts[0]
			if _, ok := businessModules[sourceModule]; !ok {
				return nil
			}

			file, err := parser.ParseFile(
				token.NewFileSet(),
				filepath.Join(internalRoot, path),
				nil,
				parser.ImportsOnly,
			)
			if err != nil {
				return err
			}

			for _, imported := range file.Imports {
				assertAllowedImport(t, sourceModule, imported)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("walk internal packages: %v", err)
	}
}

func assertAllowedImport(
	t *testing.T,
	sourceModule string,
	imported *ast.ImportSpec,
) {
	t.Helper()

	importPath, err := strconv.Unquote(imported.Path.Value)
	if err != nil || !strings.HasPrefix(importPath, modulePath) {
		return
	}

	remainder := strings.TrimPrefix(importPath, modulePath)
	targetModule := strings.Split(remainder, "/")[0]
	if targetModule == "gateway" {
		t.Errorf(
			"%s imports forbidden Gateway package through %s",
			sourceModule,
			importPath,
		)
		return
	}
	if _, isBusinessModule := businessModules[targetModule]; !isBusinessModule {
		return
	}
	if targetModule == sourceModule {
		return
	}

	t.Errorf(
		"%s imports forbidden business module %s through %s",
		sourceModule,
		targetModule,
		importPath,
	)
}

func osDirFS(path string) fs.FS {
	return osDirFSImpl(path)
}
