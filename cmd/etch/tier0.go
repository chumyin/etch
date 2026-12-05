package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	goimporter "go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ekesti/etch"
)

const etchImportPath = "github.com/ekesti/etch"

type listedModule struct {
	Path string `json:"Path"`
	Dir  string `json:"Dir"`
	Main bool   `json:"Main"`
}

type listedPackage struct {
	ImportPath string            `json:"ImportPath"`
	Name       string            `json:"Name"`
	Dir        string            `json:"Dir"`
	GoFiles    []string          `json:"GoFiles"`
	Export     string            `json:"Export"`
	ImportMap  map[string]string `json:"ImportMap"`
	Deps       []string          `json:"Deps"`
	Module     *listedModule     `json:"Module"`
}

type astCandidate struct {
	start   int
	end     int
	astKind string // "int", "float", "string", "bool"
	rawText string
	expr    ast.Expr
}

type astFileExtract struct {
	tokens []string
	cands  []astCandidate
}

type tier0Slot struct {
	id           uint32
	candIdx      int
	start        int
	end          int
	typeExpr     string
	kind         string // "int", "uint", "float", "string", "bool"
	currentValue string
}

type instrumentedFile struct {
	absPath   string
	tokens    []string
	cands     []astCandidate
	slotMask  []bool
	slotsByC  map[int]*tier0Slot
	slots     []*tier0Slot
}

type tier0Engine struct {
	workDir    string
	pkg        string
	tags       string
	overlayDir string

	mu         sync.Mutex
	nextID     uint32
	files      map[string]*instrumentedFile
	cacheValid bool
	pkgList    []listedPackage
	exportMap  map[string]string
	etchDeps   map[string]struct{}
}

func newTier0Engine(workDir, pkg, tags, overlayDir string) *tier0Engine {
	return &tier0Engine{
		workDir:    workDir,
		pkg:        pkg,
		tags:       tags,
		overlayDir: overlayDir,
		nextID:     1,
		files:      make(map[string]*instrumentedFile),
	}
}

func (e *tier0Engine) InvalidateCache() {
	e.mu.Lock()
	e.cacheValid = false
	e.pkgList = nil
	e.exportMap = nil
	e.etchDeps = nil
	e.mu.Unlock()
}

func (e *tier0Engine) PrepareOverlay(ctx context.Context) (overlayJSONPath string, slotCount int, err error) {
	if err := os.MkdirAll(e.overlayDir, 0o755); err != nil {
		return "", 0, err
	}

	pkgs, exportMap, etchDeps, err := e.loadPackageGraph(ctx)
	if err != nil {
		return "", 0, err
	}
	if _, usesEtch := etchDeps[etchImportPath]; !usesEtch {
		return "", 0, nil
	}

	fset := token.NewFileSet()
	newFiles := make(map[string]*instrumentedFile)
	replaceMap := make(map[string]string)
	nextID := uint32(1)
	overlaySeq := 0
	totalSlots := 0

	for _, lp := range pkgs {
		if lp.Module == nil || !lp.Module.Main || lp.Name == "" || len(lp.GoFiles) == 0 {
			continue
		}
		if _, skip := etchDeps[lp.ImportPath]; skip {
			continue
		}

		parsedFiles := make([]*ast.File, 0, len(lp.GoFiles))
		absPaths := make([]string, 0, len(lp.GoFiles))
		rawSources := make([][]byte, 0, len(lp.GoFiles))
		var parseErr error
		for _, gf := range lp.GoFiles {
			ap := filepath.Clean(filepath.Join(lp.Dir, gf))
			src, rerr := os.ReadFile(ap)
			if rerr != nil {
				parseErr = rerr
				break
			}
			pf, perr := parser.ParseFile(fset, ap, src, parser.ParseComments)
			if perr != nil {
				parseErr = perr
				break
			}
			parsedFiles = append(parsedFiles, pf)
			absPaths = append(absPaths, ap)
			rawSources = append(rawSources, src)
		}
		if parseErr != nil || len(parsedFiles) == 0 {
			continue
		}

		info := &types.Info{
			Types: make(map[ast.Expr]types.TypeAndValue),
			Uses:  make(map[*ast.Ident]types.Object),
		}
		imp := goimporter.ForCompiler(fset, "gc", func(impPath string) (io.ReadCloser, error) {
			resolved := impPath
			if mapped, ok := lp.ImportMap[impPath]; ok && mapped != "" {
				resolved = mapped
			}
			if exp := exportMap[resolved]; exp != "" {
				return os.Open(exp)
			}
			if exp := exportMap[impPath]; exp != "" {
				return os.Open(exp)
			}
			return nil, fmt.Errorf("no export data for %s", impPath)
		})
		conf := types.Config{
			Importer: imp,
			Error:    func(error) {},
		}
		pkgTypes, checkErr := conf.Check(lp.ImportPath, fset, parsedFiles, info)
		if checkErr != nil || pkgTypes == nil {
			continue
		}

		for fi, pf := range parsedFiles {
			ap := absPaths[fi]
			src := rawSources[fi]
			tf := fset.File(pf.Package)
			if tf == nil {
				continue
			}

			extracted := extractFileAST(pf, tf)
			fileImports := collectFileImports(pf)
			slotMask := make([]bool, len(extracted.cands))
			slotsByC := make(map[int]*tier0Slot, len(extracted.cands))
			var slots []*tier0Slot

			for ci, cand := range extracted.cands {
				if cand.astKind == "bool" {
					if id, ok := cand.expr.(*ast.Ident); ok {
						if obj, uok := info.Uses[id].(*types.Const); !uok || obj.Pkg() != nil {
							continue
						}
					}
				}
				tv, ok := info.Types[cand.expr]
				if !ok || tv.Type == nil {
					continue
				}
				typeExpr, valKind, tok := resolveScalarTypeExpr(tv.Type, pkgTypes, fileImports)
				if !tok || typeExpr == "" {
					continue
				}
				normVal, nok := normalizeLiteral(valKind, cand.astKind, cand.rawText)
				if !nok {
					continue
				}
				id := nextID
				nextID++
				slot := &tier0Slot{
					id:           id,
					candIdx:      ci,
					start:        cand.start,
					end:          cand.end,
					typeExpr:     typeExpr,
					kind:         valKind,
					currentValue: normVal,
				}
				slotMask[ci] = true
				slotsByC[ci] = slot
				slots = append(slots, slot)
			}

			inst := &instrumentedFile{
				absPath:  ap,
				tokens:   extracted.tokens,
				cands:    extracted.cands,
				slotMask: slotMask,
				slotsByC: slotsByC,
				slots:    slots,
			}
			newFiles[ap] = inst

			if len(slots) == 0 {
				continue
			}

			instSrc := applyInstrumentSplices(src, tf.Offset(pf.Name.End()), slots)
			overlaySeq++
			outFile := filepath.Join(e.overlayDir, fmt.Sprintf("%d_%s", overlaySeq, filepath.Base(ap)))
			if werr := os.WriteFile(outFile, instSrc, 0o600); werr != nil {
				return "", 0, werr
			}
			replaceMap[ap] = outFile
			totalSlots += len(slots)
		}
	}

	overlayPath := filepath.Join(e.overlayDir, "overlay.json")
	ovPayload, err := json.Marshal(struct {
		Replace map[string]string `json:"Replace"`
	}{Replace: replaceMap})
	if err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(overlayPath, ovPayload, 0o600); err != nil {
		return "", 0, err
	}

	e.mu.Lock()
	e.nextID = nextID
	e.files = newFiles
	e.mu.Unlock()

	if len(replaceMap) == 0 {
		return "", 0, nil
	}
	return overlayPath, totalSlots, nil
}

func (e *tier0Engine) loadPackageGraph(ctx context.Context) ([]listedPackage, map[string]string, map[string]struct{}, error) {
	args := []string{"list", "-export", "-deps", "-json"}
	if e.tags != "" {
		args = append(args, "-tags", e.tags)
	}
	args = append(args, e.pkg)

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = e.workDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, nil, nil, fmt.Errorf("go list -export: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	var pkgs []listedPackage
	pkgByPath := make(map[string]listedPackage, 64)
	exportMap := make(map[string]string, 64)
	dec := json.NewDecoder(&stdout)
	for dec.More() {
		var lp listedPackage
		if err := dec.Decode(&lp); err != nil {
			return nil, nil, nil, err
		}
		pkgs = append(pkgs, lp)
		pkgByPath[lp.ImportPath] = lp
		if lp.Export != "" {
			exportMap[lp.ImportPath] = lp.Export
		}
	}

	etchDeps := make(map[string]struct{})
	if etchPkg, ok := pkgByPath[etchImportPath]; ok {
		etchDeps[etchImportPath] = struct{}{}
		for _, dep := range etchPkg.Deps {
			etchDeps[dep] = struct{}{}
		}
	}

	e.mu.Lock()
	e.cacheValid = true
	e.pkgList = pkgs
	e.exportMap = exportMap
	e.etchDeps = etchDeps
	e.mu.Unlock()

	return pkgs, exportMap, etchDeps, nil
}

// DiffFiles analyzes changedGoFiles against the active instrumented AST snapshots.
// It returns patches when only instrumented scalar literals changed, an empty slice
// with canTier0=true for comment/whitespace-only edits, or canTier0=false on any
// structural edit, new/deleted file, syntax error, or incompatible literal kind.
func (e *tier0Engine) DiffFiles(changedGoFiles []string) (patches []etch.DevParamPatch, canTier0 bool, reason string) {
	if len(changedGoFiles) == 0 {
		return nil, true, ""
	}
	e.mu.Lock()
	filesSnap := e.files
	e.mu.Unlock()
	if len(filesSnap) == 0 {
		return nil, false, "tier 0 overlay not prepared"
	}

	fset := token.NewFileSet()
	for _, rawPath := range changedGoFiles {
		ap := filepath.Clean(rawPath)
		inst, ok := filesSnap[ap]
		if !ok {
			return nil, false, filepath.Base(ap) + " not tracked in Tier 0"
		}
		src, err := os.ReadFile(ap)
		if err != nil {
			return nil, false, "read error"
		}
		pf, err := parser.ParseFile(fset, ap, src, 0)
		if err != nil {
			return nil, false, "syntax error"
		}
		tf := fset.File(pf.Package)
		if tf == nil {
			return nil, false, "parse metadata missing"
		}
		cur := extractFileAST(pf, tf)
		if !slices.Equal(cur.tokens, inst.tokens) {
			return nil, false, firstTokenDiff(inst.tokens, cur.tokens)
		}
		if len(cur.cands) != len(inst.cands) {
			return nil, false, "slot count changed"
		}
		for ci, cand := range cur.cands {
			if !inst.slotMask[ci] {
				if cand.rawText != inst.cands[ci].rawText || cand.astKind != inst.cands[ci].astKind {
					return nil, false, "non-instrumented literal changed"
				}
				continue
			}
			slot := inst.slotsByC[ci]
			if slot == nil {
				return nil, false, "missing slot metadata"
			}
			normVal, ok := normalizeLiteral(slot.kind, cand.astKind, cand.rawText)
			if !ok {
				return nil, false, "incompatible literal type"
			}
			if normVal != slot.currentValue {
				patches = append(patches, etch.DevParamPatch{
					ID:    slot.id,
					Kind:  slot.kind,
					Value: normVal,
				})
			}
		}
	}
	return patches, true, ""
}

// CommitPatches advances cached literal values after Process B applies patches cleanly.
func (e *tier0Engine) CommitPatches(patches []etch.DevParamPatch) {
	if len(patches) == 0 {
		return
	}
	byID := make(map[uint32]string, len(patches))
	for _, p := range patches {
		byID[p.ID] = p.Value
	}
	e.mu.Lock()
	for _, inst := range e.files {
		for _, slot := range inst.slots {
			if next, ok := byID[slot.id]; ok {
				slot.currentValue = next
			}
		}
	}
	e.mu.Unlock()
}

func applyInstrumentSplices(orig []byte, pkgNameEnd int, slots []*tier0Slot) []byte {
	type splice struct {
		start int
		end   int
		text  string
	}
	splices := make([]splice, 0, len(slots)+1)
	splices = append(splices, splice{
		start: pkgNameEnd,
		end:   pkgNameEnd,
		text:  fmt.Sprintf("; import __etchdev %q", etchImportPath),
	})
	for _, sl := range slots {
		splices = append(splices, splice{
			start: sl.start,
			end:   sl.end,
			text:  fmt.Sprintf("__etchdev.DevParam[%s](%d, %s)", sl.typeExpr, sl.id, orig[sl.start:sl.end]),
		})
	}
	// Apply in ascending byte order via clean streaming buffer copy.
	slices.SortFunc(splices, func(a, b splice) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	var buf bytes.Buffer
	buf.Grow(len(orig) + len(splices)*32)
	cursor := 0
	for _, sp := range splices {
		if sp.start > cursor {
			buf.Write(orig[cursor:sp.start])
		}
		buf.WriteString(sp.text)
		cursor = sp.end
	}
	if cursor < len(orig) {
		buf.Write(orig[cursor:])
	}
	return buf.Bytes()
}

func collectFileImports(f *ast.File) map[string]string {
	m := make(map[string]string, len(f.Imports))
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p == "" {
			continue
		}
		localName := ""
		if imp.Name != nil {
			localName = imp.Name.Name
		} else {
			if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
				localName = p[idx+1:]
			} else {
				localName = p
			}
		}
		if localName == "" || localName == "_" || localName == "." {
			continue
		}
		m[p] = localName
	}
	return m
}

func resolveScalarTypeExpr(t types.Type, curPkg *types.Package, fileImports map[string]string) (typeExpr, kind string, ok bool) {
	if t == nil {
		return "", "", false
	}
	switch tv := t.(type) {
	case *types.Basic:
		k, bok := basicScalarKind(tv.Kind())
		if !bok {
			return "", "", false
		}
		return tv.Name(), k, true

	case *types.Named:
		obj := tv.Obj()
		if obj == nil {
			return "", "", false
		}
		u, uok := tv.Underlying().(*types.Basic)
		if !uok {
			return "", "", false
		}
		k, bok := basicScalarKind(u.Kind())
		if !bok {
			return "", "", false
		}
		return qualifyObjectTypeExpr(obj, k, curPkg, fileImports)

	case *types.Alias:
		obj := tv.Obj()
		if obj != nil {
			u, uok := types.Unalias(tv).Underlying().(*types.Basic)
			if uok {
				if k, bok := basicScalarKind(u.Kind()); bok {
					if expr, qk, qok := qualifyObjectTypeExpr(obj, k, curPkg, fileImports); qok {
						return expr, qk, true
					}
				}
			}
		}
		return resolveScalarTypeExpr(types.Unalias(tv), curPkg, fileImports)
	}
	return "", "", false
}

func qualifyObjectTypeExpr(obj *types.TypeName, kind string, curPkg *types.Package, fileImports map[string]string) (string, string, bool) {
	if obj.Pkg() == nil {
		// Universe built-in alias such as byte or rune.
		return obj.Name(), kind, true
	}
	if obj.Pkg() == curPkg {
		return obj.Name(), kind, true
	}
	if !obj.Exported() {
		return "", "", false
	}
	alias, imported := fileImports[obj.Pkg().Path()]
	if !imported || alias == "" {
		return "", "", false
	}
	return alias + "." + obj.Name(), kind, true
}

func basicScalarKind(bk types.BasicKind) (string, bool) {
	switch bk {
	case types.Int, types.Int8, types.Int16, types.Int32, types.Int64:
		return "int", true
	case types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64, types.Uintptr:
		return "uint", true
	case types.Float32, types.Float64:
		return "float", true
	case types.String:
		return "string", true
	case types.Bool:
		return "bool", true
	default:
		return "", false
	}
}

func normalizeLiteral(slotKind, astKind, rawText string) (string, bool) {
	switch slotKind {
	case "int":
		if astKind != "int" {
			return "", false
		}
		v, err := strconv.ParseInt(rawText, 0, 64)
		if err != nil {
			return "", false
		}
		return strconv.FormatInt(v, 10), true

	case "uint":
		if astKind != "int" || strings.HasPrefix(rawText, "-") {
			return "", false
		}
		v, err := strconv.ParseUint(rawText, 0, 64)
		if err != nil {
			return "", false
		}
		return strconv.FormatUint(v, 10), true

	case "float":
		if astKind != "int" && astKind != "float" {
			return "", false
		}
		v, err := strconv.ParseFloat(rawText, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return "", false
		}
		if v == 0 {
			v = 0
		}
		return strconv.FormatFloat(v, 'g', -1, 64), true

	case "string":
		if astKind != "string" {
			return "", false
		}
		s, err := strconv.Unquote(rawText)
		if err != nil {
			return "", false
		}
		return s, true

	case "bool":
		if astKind != "bool" {
			return "", false
		}
		if rawText == "true" || rawText == "false" {
			return rawText, true
		}
		return "", false

	default:
		return "", false
	}
}

type astExtractor struct {
	tf     *token.File
	tokens []string
	cands  []astCandidate
	scopes []map[string]struct{}
}

func extractFileAST(f *ast.File, tf *token.File) astFileExtract {
	ex := &astExtractor{tf: tf}
	ex.pushScope()
	ex.emit("PKG:" + f.Name.Name)
	for _, imp := range f.Imports {
		ex.emit("IMP")
		if imp.Name != nil {
			ex.emit(imp.Name.Name)
		}
		ex.emit(imp.Path.Value)
	}
	for _, d := range f.Decls {
		ex.walkDecl(d, false)
	}
	ex.popScope()
	return astFileExtract{tokens: ex.tokens, cands: ex.cands}
}

func (ex *astExtractor) emit(tok string) {
	ex.tokens = append(ex.tokens, tok)
}

func (ex *astExtractor) pushScope() {
	ex.scopes = append(ex.scopes, make(map[string]struct{}))
}

func (ex *astExtractor) popScope() {
	if len(ex.scopes) > 0 {
		ex.scopes = ex.scopes[:len(ex.scopes)-1]
	}
}

func (ex *astExtractor) bindIdent(id *ast.Ident) {
	if id == nil || id.Name == "_" || len(ex.scopes) == 0 {
		return
	}
	ex.scopes[len(ex.scopes)-1][id.Name] = struct{}{}
}

func (ex *astExtractor) isShadowed(name string) bool {
	for i := len(ex.scopes) - 1; i >= 0; i-- {
		if _, ok := ex.scopes[i][name]; ok {
			return true
		}
	}
	return false
}

func (ex *astExtractor) walkDecl(d ast.Decl, insideFunc bool) {
	switch decl := d.(type) {
	case *ast.GenDecl:
		ex.emit("GEN:" + decl.Tok.String())
		// Never instrument const or type declarations, nor package-level initializers.
		liftSpecs := insideFunc && decl.Tok == token.VAR
		for _, sp := range decl.Specs {
			switch s := sp.(type) {
			case *ast.ImportSpec:
				ex.emit("ISPEC")
			case *ast.ValueSpec:
				ex.emit("VSPEC")
				for _, nm := range s.Names {
					ex.emit("ID:" + nm.Name)
					ex.bindIdent(nm)
				}
				if s.Type != nil {
					ex.walkType(s.Type)
				}
				for _, val := range s.Values {
					ex.walkExpr(val, liftSpecs)
				}
			case *ast.TypeSpec:
				ex.emit("TSPEC:" + s.Name.Name)
				ex.bindIdent(s.Name)
				if s.TypeParams != nil {
					ex.walkFieldList(s.TypeParams, false)
				}
				if s.Assign.IsValid() {
					ex.emit("=")
				}
				ex.walkType(s.Type)
			}
		}

	case *ast.FuncDecl:
		ex.emit("FUNC:" + decl.Name.Name)
		ex.bindIdent(decl.Name)
		ex.pushScope()
		if decl.Recv != nil {
			ex.emit("RECV")
			ex.walkFieldList(decl.Recv, true)
		}
		ex.walkFuncType(decl.Type, true)
		if decl.Body != nil {
			ex.walkStmt(decl.Body, true)
		}
		ex.popScope()

	case *ast.BadDecl:
		ex.emit("BADDECL")
	}
}

func (ex *astExtractor) walkFuncType(ft *ast.FuncType, bindNames bool) {
	ex.emit("FTYPE")
	if ft.TypeParams != nil {
		ex.walkFieldList(ft.TypeParams, false)
	}
	if ft.Params != nil {
		ex.walkFieldList(ft.Params, bindNames)
	}
	if ft.Results != nil {
		ex.walkFieldList(ft.Results, bindNames)
	}
}

func (ex *astExtractor) walkFieldList(fl *ast.FieldList, bindNames bool) {
	ex.emit("FL")
	for _, f := range fl.List {
		ex.emit("FLD")
		for _, nm := range f.Names {
			ex.emit("ID:" + nm.Name)
			if bindNames {
				ex.bindIdent(nm)
			}
		}
		ex.walkType(f.Type)
		if f.Tag != nil {
			ex.emit("TAG:" + f.Tag.Value)
		}
	}
}

func (ex *astExtractor) walkType(expr ast.Expr) {
	if expr == nil {
		return
	}
	switch t := expr.(type) {
	case *ast.Ident:
		ex.emit("TID:" + t.Name)
	case *ast.SelectorExpr:
		ex.emit("TSEL")
		ex.walkType(t.X)
		ex.emit("." + t.Sel.Name)
	case *ast.StarExpr:
		ex.emit("TPTR")
		ex.walkType(t.X)
	case *ast.ArrayType:
		ex.emit("TARR")
		if t.Len != nil {
			ex.walkExpr(t.Len, false)
		}
		ex.walkType(t.Elt)
	case *ast.MapType:
		ex.emit("TMAP")
		ex.walkType(t.Key)
		ex.walkType(t.Value)
	case *ast.ChanType:
		ex.emit(fmt.Sprintf("TCHAN:%d", t.Dir))
		ex.walkType(t.Value)
	case *ast.StructType:
		ex.emit("TSTRUCT")
		ex.walkFieldList(t.Fields, false)
	case *ast.InterfaceType:
		ex.emit("TIFACE")
		ex.walkFieldList(t.Methods, false)
	case *ast.FuncType:
		ex.walkFuncType(t, false)
	case *ast.IndexExpr:
		ex.emit("TIDX")
		ex.walkType(t.X)
		ex.walkType(t.Index)
	case *ast.IndexListExpr:
		ex.emit("TIDXS")
		ex.walkType(t.X)
		for _, ind := range t.Indices {
			ex.walkType(ind)
		}
	case *ast.Ellipsis:
		ex.emit("TDOTS")
		ex.walkType(t.Elt)
	case *ast.ParenExpr:
		ex.emit("TPAREN")
		ex.walkType(t.X)
	default:
		ex.walkExpr(expr, false)
	}
}

func (ex *astExtractor) walkStmt(stmt ast.Stmt, lift bool) {
	if stmt == nil {
		ex.emit("NILSTMT")
		return
	}
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		ex.emit("{")
		ex.pushScope()
		for _, st := range s.List {
			ex.walkStmt(st, lift)
		}
		ex.popScope()
		ex.emit("}")
	case *ast.DeclStmt:
		ex.walkDecl(s.Decl, lift)
	case *ast.EmptyStmt:
		ex.emit(";")
	case *ast.LabeledStmt:
		ex.emit("LBL:" + s.Label.Name)
		ex.walkStmt(s.Stmt, lift)
	case *ast.ExprStmt:
		ex.emit("ESTMT")
		ex.walkExpr(s.X, lift)
	case *ast.SendStmt:
		ex.emit("<-")
		ex.walkExpr(s.Chan, lift)
		ex.walkExpr(s.Value, lift)
	case *ast.IncDecStmt:
		ex.emit("INCDEC:" + s.Tok.String())
		ex.walkExpr(s.X, lift)
	case *ast.AssignStmt:
		ex.emit("ASGN:" + s.Tok.String())
		for _, rhs := range s.Rhs {
			ex.walkExpr(rhs, lift)
		}
		for _, lhs := range s.Lhs {
			if s.Tok == token.DEFINE {
				if id, ok := lhs.(*ast.Ident); ok {
					ex.bindIdent(id)
				}
			}
			ex.walkExpr(lhs, false)
		}
	case *ast.GoStmt:
		ex.emit("GO")
		ex.walkExpr(s.Call, lift)
	case *ast.DeferStmt:
		ex.emit("DEFER")
		ex.walkExpr(s.Call, lift)
	case *ast.ReturnStmt:
		ex.emit("RET")
		for _, r := range s.Results {
			ex.walkExpr(r, lift)
		}
	case *ast.BranchStmt:
		ex.emit("BR:" + s.Tok.String())
		if s.Label != nil {
			ex.emit(s.Label.Name)
		}
	case *ast.IfStmt:
		ex.emit("IF")
		ex.pushScope()
		if s.Init != nil {
			ex.walkStmt(s.Init, lift)
		}
		ex.walkExpr(s.Cond, lift)
		ex.walkStmt(s.Body, lift)
		if s.Else != nil {
			ex.emit("ELSE")
			ex.walkStmt(s.Else, lift)
		}
		ex.popScope()
	case *ast.SwitchStmt:
		ex.emit("SW")
		ex.pushScope()
		if s.Init != nil {
			ex.walkStmt(s.Init, lift)
		}
		if s.Tag != nil {
			ex.walkExpr(s.Tag, lift)
		}
		ex.walkStmt(s.Body, lift)
		ex.popScope()
	case *ast.CaseClause:
		ex.emit("CASE")
		for _, ce := range s.List {
			ex.walkExpr(ce, false)
		}
		ex.pushScope()
		for _, st := range s.Body {
			ex.walkStmt(st, lift)
		}
		ex.popScope()
	case *ast.TypeSwitchStmt:
		ex.emit("TSW")
		ex.pushScope()
		if s.Init != nil {
			ex.walkStmt(s.Init, lift)
		}
		ex.walkStmt(s.Assign, lift)
		ex.walkStmt(s.Body, lift)
		ex.popScope()
	case *ast.SelectStmt:
		ex.emit("SEL")
		ex.walkStmt(s.Body, lift)
	case *ast.CommClause:
		ex.emit("COMM")
		if s.Comm != nil {
			ex.walkStmt(s.Comm, lift)
		}
		ex.pushScope()
		for _, st := range s.Body {
			ex.walkStmt(st, lift)
		}
		ex.popScope()
	case *ast.ForStmt:
		ex.emit("FOR")
		ex.pushScope()
		if s.Init != nil {
			ex.walkStmt(s.Init, lift)
		}
		if s.Cond != nil {
			ex.walkExpr(s.Cond, lift)
		}
		if s.Post != nil {
			ex.walkStmt(s.Post, lift)
		}
		ex.walkStmt(s.Body, lift)
		ex.popScope()
	case *ast.RangeStmt:
		ex.emit("RANGE:" + s.Tok.String())
		ex.pushScope()
		ex.walkExpr(s.X, lift)
		if s.Key != nil {
			if s.Tok == token.DEFINE {
				if id, ok := s.Key.(*ast.Ident); ok {
					ex.bindIdent(id)
				}
			}
			ex.walkExpr(s.Key, false)
		}
		if s.Value != nil {
			if s.Tok == token.DEFINE {
				if id, ok := s.Value.(*ast.Ident); ok {
					ex.bindIdent(id)
				}
			}
			ex.walkExpr(s.Value, false)
		}
		ex.walkStmt(s.Body, lift)
		ex.popScope()
	default:
		ex.emit(fmt.Sprintf("STMT:%T", stmt))
	}
}

func (ex *astExtractor) addCandidate(astKind, rawText string, expr ast.Expr) {
	ex.emit("__CAND__")
	ex.cands = append(ex.cands, astCandidate{
		start:   ex.tf.Offset(expr.Pos()),
		end:     ex.tf.Offset(expr.End()),
		astKind: astKind,
		rawText: rawText,
		expr:    expr,
	})
}

func (ex *astExtractor) walkExpr(expr ast.Expr, lift bool) {
	if expr == nil {
		ex.emit("NILEXPR")
		return
	}
	switch e := expr.(type) {
	case *ast.UnaryExpr:
		if lift && e.Op == token.SUB {
			if lit, ok := e.X.(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
				kind := "int"
				if lit.Kind == token.FLOAT {
					kind = "float"
				}
				ex.addCandidate(kind, "-"+lit.Value, e)
				return
			}
		}
		ex.emit("UNARY:" + e.Op.String())
		ex.walkExpr(e.X, lift)

	case *ast.BasicLit:
		if lift {
			switch e.Kind {
			case token.INT:
				ex.addCandidate("int", e.Value, e)
				return
			case token.FLOAT:
				ex.addCandidate("float", e.Value, e)
				return
			case token.STRING:
				ex.addCandidate("string", e.Value, e)
				return
			}
		}
		ex.emit("LIT:" + e.Kind.String() + ":" + e.Value)

	case *ast.Ident:
		if lift && (e.Name == "true" || e.Name == "false") && !ex.isShadowed(e.Name) {
			ex.addCandidate("bool", e.Name, e)
			return
		}
		ex.emit("ID:" + e.Name)

	case *ast.BinaryExpr:
		ex.emit("BIN:" + e.Op.String())
		childLift := lift && e.Op != token.SHL && e.Op != token.SHR
		ex.walkExpr(e.X, childLift)
		ex.walkExpr(e.Y, childLift)

	case *ast.ParenExpr:
		ex.emit("()")
		ex.walkExpr(e.X, lift)

	case *ast.CallExpr:
		ex.emit("CALL")
		ex.walkExpr(e.Fun, lift)
		argLift := lift && !isRestrictedCall(e.Fun)
		for _, a := range e.Args {
			ex.walkExpr(a, argLift)
		}
		if e.Ellipsis.IsValid() {
			ex.emit("...")
		}

	case *ast.SelectorExpr:
		ex.emit("SEL")
		ex.walkExpr(e.X, lift)
		ex.emit("." + e.Sel.Name)

	case *ast.IndexExpr:
		ex.emit("IDX")
		ex.walkExpr(e.X, lift)
		ex.walkExpr(e.Index, lift)

	case *ast.IndexListExpr:
		ex.emit("IDXS")
		ex.walkExpr(e.X, lift)
		for _, ind := range e.Indices {
			ex.walkExpr(ind, false)
		}

	case *ast.SliceExpr:
		ex.emit(fmt.Sprintf("SLICE:%v", e.Slice3))
		ex.walkExpr(e.X, lift)
		ex.walkExpr(e.Low, lift)
		ex.walkExpr(e.High, lift)
		ex.walkExpr(e.Max, lift)

	case *ast.TypeAssertExpr:
		ex.emit("ASSERT")
		ex.walkExpr(e.X, lift)
		ex.walkType(e.Type)

	case *ast.CompositeLit:
		ex.emit("COMP")
		ex.walkType(e.Type)
		for _, el := range e.Elts {
			ex.walkExpr(el, lift)
		}

	case *ast.KeyValueExpr:
		ex.emit("KV")
		ex.walkExpr(e.Key, false)
		ex.walkExpr(e.Value, lift)

	case *ast.StarExpr:
		ex.emit("DEREF")
		ex.walkExpr(e.X, lift)

	case *ast.FuncLit:
		ex.emit("FLIT")
		ex.pushScope()
		ex.walkFuncType(e.Type, true)
		ex.walkStmt(e.Body, true)
		ex.popScope()

	case *ast.Ellipsis:
		ex.emit("DOTS")
		ex.walkType(e.Elt)

	default:
		ex.emit(fmt.Sprintf("EXPR:%T", expr))
	}
}

func isRestrictedCall(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		switch f.Name {
		case "complex", "real", "imag", "new":
			return true
		}
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok && id.Name == "unsafe" {
			return true
		}
	}
	return false
}

func firstTokenDiff(prev, cur []string) string {
	n := min(len(prev), len(cur))
	for i := range n {
		if prev[i] != cur[i] {
			return fmt.Sprintf("structure changed at token %d (%q -> %q)", i, prev[i], cur[i])
		}
	}
	return fmt.Sprintf("structure changed (tokens %d -> %d)", len(prev), len(cur))
}
