package arch

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	rvlawWorkPackage   = "compound/internal/work"
	rvlawWorkEventType = "Event"
	rvlawWorkEventTime = "TS"
)

type rvlawSortSite struct {
	File       string
	Comparator ast.Node
}

func rvlawComparatorArg(call *ast.CallExpr) (ast.Expr, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || len(call.Args) < 2 {
		return nil, false
	}
	switch pkg.Name + "." + sel.Sel.Name {
	case "sort.Slice", "sort.SliceStable", "slices.SortFunc", "slices.SortStableFunc":
		return call.Args[1], true
	}
	return nil, false
}

func rvlawReadsTimeField(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == rvlawWorkEventTime {
			found = true
		}
		return !found
	})
	return found
}

func rvlawSortSites(files map[string]*ast.File) []rvlawSortSite {
	funcs := map[string]*ast.FuncDecl{}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil {
				funcs[fn.Name.Name] = fn
			}
		}
	}
	var sites []rvlawSortSite
	for name, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.FuncDecl:
				if v.Recv != nil && v.Name.Name == "Less" && v.Body != nil && rvlawReadsTimeField(v.Body) {
					sites = append(sites, rvlawSortSite{File: name, Comparator: v.Body})
				}
			case *ast.CallExpr:
				arg, ok := rvlawComparatorArg(v)
				if !ok {
					return true
				}
				var body ast.Node = arg
				if ident, ok := arg.(*ast.Ident); ok && funcs[ident.Name] != nil {
					body = funcs[ident.Name].Body
				}
				if rvlawReadsTimeField(body) {
					sites = append(sites, rvlawSortSite{File: name, Comparator: body})
				}
			}
			return true
		})
	}
	return sites
}

func rvlawIsWorkEventTime(info *types.Info, sel *ast.SelectorExpr) bool {
	selection, ok := info.Selections[sel]
	if !ok || selection.Kind() != types.FieldVal {
		return false
	}
	recv := selection.Recv()
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = ptr.Elem()
	}
	named, ok := recv.(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == rvlawWorkPackage && obj.Name() == rvlawWorkEventType
}

func rvlawPackageEventSorts(fset *token.FileSet, importPath, dir string) ([]string, error) {
	pkg, err := build.ImportDir(dir, 0)
	if err != nil {
		if _, ok := err.(*build.NoGoError); ok {
			return nil, nil
		}
		return nil, err
	}
	files := map[string]*ast.File{}
	for _, name := range pkg.GoFiles {
		path := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files[path] = file
	}
	sites := rvlawSortSites(files)
	if len(sites) == 0 {
		return nil, nil
	}
	ordered := make([]*ast.File, 0, len(files))
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ordered = append(ordered, files[name])
	}
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	var typeErrs []string
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil), FakeImportC: true, Error: func(err error) { typeErrs = append(typeErrs, err.Error()) }}
	_, _ = conf.Check(importPath, fset, ordered, info)
	var out []string
	for _, site := range sites {
		resolved := true
		ast.Inspect(site.Comparator, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != rvlawWorkEventTime {
				return true
			}
			if _, known := info.Selections[sel]; !known {
				resolved = false
			}
			if rvlawIsWorkEventTime(info, sel) {
				out = append(out, fset.Position(sel.Pos()).String())
			}
			return true
		})
		if !resolved && len(typeErrs) > 0 {
			out = append(out, fset.Position(site.Comparator.Pos()).String()+" (could not type-check: "+typeErrs[0]+")")
		}
	}
	return out, nil
}

func rvlawModulePath(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), "\""), nil
		}
	}
	return "", os.ErrNotExist
}

func rvlawScanEventSorts(root string, trees ...string) ([]string, error) {
	dirs := map[string]bool{}
	for _, tree := range trees {
		base := filepath.Join(root, tree)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if name := entry.Name(); name == "testdata" || name == "node_modules" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
				dirs[filepath.Dir(path)] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	ordered := make([]string, 0, len(dirs))
	for dir := range dirs {
		ordered = append(ordered, dir)
	}
	sort.Strings(ordered)
	module, err := rvlawModulePath(root)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var out []string
	for _, dir := range ordered {
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return nil, err
		}
		hits, err := rvlawPackageEventSorts(fset, module+"/"+filepath.ToSlash(rel), dir)
		if err != nil {
			return nil, err
		}
		for _, hit := range hits {
			if rel, err := filepath.Rel(root, hit); err == nil {
				hit = filepath.ToSlash(rel)
			}
			out = append(out, hit)
		}
	}
	sort.Strings(out)
	return out, nil
}

func TestLaw_WorkEventLog_NoReaderOrdersByTime(t *testing.T) {
	root := clockGuardRepoRoot(t)
	hits, err := rvlawScanEventSorts(root, "cmd", "internal")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Fatalf("non-test code sorts work events by their time field. The order of the work event log is the order of writing; the ts field is information only and goes backwards in real history. Read events in log order instead (see the Work event order note in docs/architecture/runtime.md).\n  %s", strings.Join(hits, "\n  "))
	}
}

func TestLaw_WorkEventLog_TimeSortDetectorExact(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module compound\n\ngo 1.22\n")
	write("internal/work/event.go", "package work\n\ntype Event struct {\n\tTS string\n\tTo string\n}\n")
	write("internal/work/order.go", "package work\n\nimport \"sort\"\n\nfunc byPosition(events []Event) {\n\tsort.SliceStable(events, func(i, j int) bool { return events[i].To < events[j].To })\n}\n\nfunc byStamp(events []Event) {\n\tsort.SliceStable(events, func(i, j int) bool { return events[i].TS < events[j].TS })\n}\n")
	write("internal/reader/reader.go", "package reader\n\nimport (\n\t\"slices\"\n\t\"sort\"\n\t\"strings\"\n\n\t\"compound/internal/work\"\n)\n\ntype other struct{ TS string }\n\nfunc byTime(a, b work.Event) int { return strings.Compare(a.TS, b.TS) }\n\nfunc read(events []work.Event, rows []other, ptrs []*work.Event) {\n\tsort.Slice(events, func(i, j int) bool { return events[i].TS < events[j].TS })\n\tslices.SortFunc(events, byTime)\n\tsort.Slice(rows, func(i, j int) bool { return rows[i].TS < rows[j].TS })\n\tsort.Slice(ptrs, func(i, j int) bool { return ptrs[i].TS < ptrs[j].TS })\n}\n")
	write("internal/quiet/quiet.go", "package quiet\n\nimport \"sort\"\n\ntype row struct{ TS string }\n\nfunc read(rows []row) {\n\tsort.Slice(rows, func(i, j int) bool { return rows[i].TS < rows[j].TS })\n}\n")
	t.Chdir(root)
	hits, err := rvlawScanEventSorts(root, "cmd", "internal")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, hit := range hits {
		file, rest, _ := strings.Cut(hit, ":")
		line, _, _ := strings.Cut(rest, ":")
		lines = append(lines, file+":"+line)
	}
	want := "internal/reader/reader.go:13,internal/reader/reader.go:13,internal/reader/reader.go:16,internal/reader/reader.go:16,internal/reader/reader.go:19,internal/reader/reader.go:19,internal/work/order.go:10,internal/work/order.go:10"
	if got := strings.Join(lines, ","); got != want {
		t.Fatalf("detector hits = %s, want %s", got, want)
	}
}
