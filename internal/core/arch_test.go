package core_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoreArchitectureDependencyDirection(t *testing.T) {
	// Arrange
	fset := token.NewFileSet()
	allowedPrefix := "github.com/tai-kun/kura/internal/core/"
	inspectedCount := 0

	// Act & Assert
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		inspectedCount++
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(importPath, ".") && !strings.HasPrefix(importPath, allowedPrefix) {
				t.Errorf("core file %s imports forbidden external/adapter package %q", path, importPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk core packages: %v", err)
	}
	if inspectedCount == 0 {
		t.Fatalf("vacuously true guard: expected to inspect at least 1 core Go file")
	}
}
