package main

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

// Wire 生成物とミドルウェアも含め、パッケージ間の依存方向を検査する。
func TestLayerBoundaries(t *testing.T) {
	const root = "github.com/traPtitech/traQ/"
	for _, rule := range []struct {
		dir       string
		forbidden []string
	}{
		{"router", []string{root + "repository", "gorm.io", "database/sql", "github.com/go-sql-driver/mysql"}},
		{"repository", []string{root + "event", "github.com/leandro-lugaresi/hub"}},
	} {
		t.Run(rule.dir, func(t *testing.T) {
			files := token.NewFileSet()
			err := filepath.WalkDir(rule.dir, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || !strings.HasSuffix(path, ".go") {
					return nil
				}
				// Repository の結合テストはイベントを購読して発行タイミングを検証する。
				if rule.dir == "repository" && strings.HasSuffix(path, "_test.go") {
					return nil
				}
				file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
				if err != nil {
					return err
				}
				for _, spec := range file.Imports {
					name, err := strconv.Unquote(spec.Path.Value)
					if err != nil {
						return err
					}
					for _, pkg := range rule.forbidden {
						if name == pkg || strings.HasPrefix(name, pkg+"/") {
							t.Errorf("%s must not import %s", files.Position(spec.Pos()), name)
						}
					}
				}
				if rule.dir == "repository" && filepath.ToSlash(path) != "repository/gorm/transaction.go" {
					ast.Inspect(file, func(node ast.Node) bool {
						call, ok := node.(*ast.CallExpr)
						if !ok {
							return true
						}
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
							switch sel.Sel.Name {
							case "Begin", "BeginTx", "Transaction", "WithinTransaction", "Commit", "Rollback":
								t.Errorf("%s transaction boundary belongs in a service", files.Position(call.Pos()))
							}
						}
						return true
					})
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
