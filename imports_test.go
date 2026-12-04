package etch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

const modulePrefix = "github.com/ekesti/etch/"

func TestSemanticTierImportDAG(t *testing.T) {
	fset := token.NewFileSet()
	for _, tier := range []string{"gfx", "rt", "ui", "internal"} {
		err := filepath.WalkDir(tier, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if d == nil && tier == "ui" {
					return nil
				}
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse imports %s: %v", p, err)
			}
			relPkg := filepath.ToSlash(filepath.Dir(p))
			for _, imp := range file.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if !strings.HasPrefix(impPath, modulePrefix) {
					continue
				}
				relImp := strings.TrimPrefix(impPath, modulePrefix)

				if relPkg == "gfx/geom" {
					if strings.HasPrefix(relImp, "internal/") || relImp == "internal" ||
						relImp == "rt" || strings.HasPrefix(relImp, "rt/") ||
						relImp == "ui" || strings.HasPrefix(relImp, "ui/") {
						t.Errorf("%s (%s): gfx/geom must not import %s", p, relPkg, impPath)
					}
					continue
				}

				if tier == "gfx" {
					if relImp == "rt" || strings.HasPrefix(relImp, "rt/") ||
						relImp == "ui" || strings.HasPrefix(relImp, "ui/") ||
						relImp == "internal" || strings.HasPrefix(relImp, "internal/") {
						t.Errorf("%s (%s): gfx tier must not import %s", p, relPkg, impPath)
					}
				}

				if tier == "rt" {
					if relImp == "ui" || strings.HasPrefix(relImp, "ui/") ||
						isOSBackendImport(relImp) {
						t.Errorf("%s (%s): rt tier must not import %s", p, relPkg, impPath)
					}
					if relPkg != "rt/enginetest" && (relImp == "internal/os/mock" || strings.HasPrefix(relImp, "internal/os/mock/")) {
						t.Errorf("%s (%s): production rt package must not import %s", p, relPkg, impPath)
					}
				}

				if relPkg == "ui" {
					if relImp == "internal" || strings.HasPrefix(relImp, "internal/") ||
						relImp == "rt/enginetest" || strings.HasPrefix(relImp, "rt/enginetest/") {
						t.Errorf("%s (%s): ui tier must not import %s", p, relPkg, impPath)
					}
				}

				if tier == "internal" && isOSBackendImport(relPkg) {
					if relImp == "rt" || strings.HasPrefix(relImp, "rt/") ||
						relImp == "ui" || strings.HasPrefix(relImp, "ui/") {
						t.Errorf("%s (%s): OS backend must not import %s", p, relPkg, impPath)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", tier, err)
		}
	}
}

func TestNoExportedInternalTypeLeaks(t *testing.T) {
	fset := token.NewFileSet()
	for _, tier := range []string{"gfx", "rt", "ui"} {
		err := filepath.WalkDir(tier, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if d == nil && tier == "ui" {
					return nil
				}
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", p, err)
			}
			internalAliases := make(map[string]string)
			for _, imp := range file.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if !strings.HasPrefix(impPath, modulePrefix+"internal/") && impPath != modulePrefix+"internal" {
					continue
				}
				alias := path.Base(impPath)
				if imp.Name != nil {
					if imp.Name.Name == "_" {
						continue
					}
					if imp.Name.Name == "." {
						t.Errorf("%s: dot-import of internal package %s is disallowed", p, impPath)
						continue
					}
					alias = imp.Name.Name
				}
				internalAliases[alias] = impPath
			}
			if len(internalAliases) == 0 {
				return nil
			}
			relPkg := filepath.ToSlash(filepath.Dir(p))
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							if !ast.IsExported(s.Name.Name) {
								continue
							}
							if s.TypeParams != nil {
								checkExportedTypeExpr(t, p, "type "+s.Name.Name, s.TypeParams, internalAliases)
							}
							checkExportedTypeExpr(t, p, "type "+s.Name.Name, s.Type, internalAliases)
						case *ast.ValueSpec:
							hasExported := false
							for _, n := range s.Names {
								if ast.IsExported(n.Name) {
									hasExported = true
									break
								}
							}
							if hasExported && s.Type != nil {
								checkExportedTypeExpr(t, p, "var/const", s.Type, internalAliases)
							}
						}
					}
				case *ast.FuncDecl:
					if !ast.IsExported(d.Name.Name) {
						continue
					}
					recvName := receiverTypeName(d.Recv)
					if d.Recv != nil && !ast.IsExported(recvName) {
						continue
					}
					// Allowlist only the sealed content.Content attachment entrypoint on rt/engine.Surface.
					if relPkg == "rt/engine" && recvName == "Surface" && d.Name.Name == "AttachContent" {
						continue
					}
					checkExportedTypeExpr(t, p, "func "+d.Name.Name, d.Type, internalAliases)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", tier, err)
		}
	}
}

func isOSBackendImport(relImp string) bool {
	for _, prefix := range []string{"internal/os/darwin", "internal/os/windows", "internal/os/linux"} {
		if relImp == prefix || strings.HasPrefix(relImp, prefix+"/") {
			return true
		}
	}
	return false
}

func receiverTypeName(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	expr := recv.List[0].Type
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		default:
			return ""
		}
	}
}

func checkExportedTypeExpr(t *testing.T, filePath, declDesc string, node ast.Node, internalAliases map[string]string) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *ast.FieldList:
		if n == nil || len(n.List) == 0 {
			return
		}
	case *ast.StructType:
		if n.Fields == nil {
			return
		}
		for _, f := range n.Fields.List {
			if len(f.Names) == 0 {
				// Embedded field: exported if its base type name is exported.
				if ast.IsExported(baseIdentName(f.Type)) {
					checkExportedTypeExpr(t, filePath, declDesc, f.Type, internalAliases)
				}
				continue
			}
			for _, name := range f.Names {
				if ast.IsExported(name.Name) {
					checkExportedTypeExpr(t, filePath, declDesc+"."+name.Name, f.Type, internalAliases)
					break
				}
			}
		}
		return
	case *ast.InterfaceType:
		if n.Methods == nil {
			return
		}
		for _, m := range n.Methods.List {
			if len(m.Names) == 0 {
				checkExportedTypeExpr(t, filePath, declDesc, m.Type, internalAliases)
				continue
			}
			for _, name := range m.Names {
				if ast.IsExported(name.Name) {
					checkExportedTypeExpr(t, filePath, declDesc+"."+name.Name, m.Type, internalAliases)
					break
				}
			}
		}
		return
	}
	ast.Inspect(node, func(sub ast.Node) bool {
		if st, ok := sub.(*ast.StructType); ok {
			checkExportedTypeExpr(t, filePath, declDesc, st, internalAliases)
			return false
		}
		if it, ok := sub.(*ast.InterfaceType); ok {
			checkExportedTypeExpr(t, filePath, declDesc, it, internalAliases)
			return false
		}
		sel, ok := sub.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if pkgPath, isInternal := internalAliases[id.Name]; isInternal {
			t.Errorf("%s: exported %s references internal type %s.%s (%s)", filePath, declDesc, id.Name, sel.Sel.Name, pkgPath)
		}
		return true
	})
}

func baseIdentName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.StarExpr:
			expr = e.X
		case *ast.SelectorExpr:
			return e.Sel.Name
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return e.Name
		default:
			return ""
		}
	}
}
