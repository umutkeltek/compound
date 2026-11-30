package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var flagListLiteral = regexp.MustCompile(`^--[a-z0-9][a-z0-9-]*$`)

var flagListGateMethods = map[string]bool{"require": true, "validate": true, "requireInline": true}

var flagListTokenizers = map[string]bool{"compound/internal/home.ParseCLIArgs": true}

var flagListContainers = map[string]bool{"Contains": true, "stringSliceContains": true, "indexOf": true, "hasExactArgument": true}

type flagListSource struct {
	fset     *token.FileSet
	funcs    map[string]*ast.FuncDecl
	vars     map[string][]ast.Expr
	pkgOf    map[*ast.FuncDecl]string
	imports  map[*ast.FuncDecl]map[string]string
	external map[string]map[string]*ast.FuncDecl
}

func (src *flagListSource) index(pkg string, file *ast.File, into map[string]*ast.FuncDecl) {
	imports := map[string]string{}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		name := path[strings.LastIndex(path, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = path
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil {
			into[fn.Name.Name] = fn
			src.pkgOf[fn] = pkg
			src.imports[fn] = imports
		}
	}
}

func (src *flagListSource) packageFuncs(pkg string) map[string]*ast.FuncDecl {
	if pkg == "main" {
		return src.funcs
	}
	if funcs, ok := src.external[pkg]; ok {
		return funcs
	}
	funcs := map[string]*ast.FuncDecl{}
	src.external[pkg] = funcs
	rel, ok := strings.CutPrefix(pkg, "compound/")
	if !ok {
		return funcs
	}
	names, _ := filepath.Glob(filepath.Join("..", "..", rel, "*.go"))
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(src.fset, name, nil, 0)
		if err != nil {
			continue
		}
		src.index(pkg, file, funcs)
	}
	return funcs
}

func (src *flagListSource) resolve(from *ast.FuncDecl, fun ast.Expr) *ast.FuncDecl {
	switch fun := fun.(type) {
	case *ast.Ident:
		return src.packageFuncs(src.pkgOf[from])[fun.Name]
	case *ast.SelectorExpr:
		pkg, ok := fun.X.(*ast.Ident)
		if !ok {
			return nil
		}
		path, ok := src.imports[from][pkg.Name]
		if !ok || !strings.HasPrefix(path, "compound/") {
			return nil
		}
		return src.packageFuncs(path)[fun.Sel.Name]
	}
	return nil
}

type flagListSite struct {
	command  string
	position string
	allowed  map[string]bool
	inline   map[string]bool
	values   map[string]bool
	partial  bool
	reads    map[string]string
}

type flagListPath struct {
	tags map[string][]string
}

type flagListWalker struct {
	src      *flagListSource
	fn       *ast.FuncDecl
	parents  map[ast.Node]ast.Node
	argsLike map[string]bool
	aliases  map[string]string
	reads    map[string]string
	visited  map[string]bool
	depth    int
}

func loadFlagListSource(t *testing.T) *flagListSource {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	src := &flagListSource{fset: token.NewFileSet(), funcs: map[string]*ast.FuncDecl{}, vars: map[string][]ast.Expr{}, pkgOf: map[*ast.FuncDecl]string{}, imports: map[*ast.FuncDecl]map[string]string{}, external: map[string]map[string]*ast.FuncDecl{}}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(src.fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	for _, file := range files {
		src.index("main", file, src.funcs)
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range value.Names {
						if i < len(value.Values) {
							src.vars[name.Name] = append(src.vars[name.Name], value.Values[i])
						} else {
							src.vars[name.Name] = append(src.vars[name.Name], nil)
						}
					}
				}
			}
		}
	}
	for _, fn := range src.funcs {
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			assign, ok := node.(*ast.AssignStmt)
			if !ok || assign.Tok != token.ASSIGN {
				return true
			}
			for i, lhs := range assign.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok && i < len(assign.Rhs) && src.vars[ident.Name] != nil && !flagListDeclaresLocal(fn, ident.Name) {
					src.vars[ident.Name] = append(src.vars[ident.Name], assign.Rhs[i])
				}
			}
			return true
		})
	}
	return src
}

func flagListDeclaresLocal(fn *ast.FuncDecl, name string) bool {
	found := false
	ast.Inspect(fn, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE {
				for _, lhs := range node.Lhs {
					if ident, ok := lhs.(*ast.Ident); ok && ident.Name == name {
						found = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, ident := range node.Names {
				if ident.Name == name {
					found = true
				}
			}
		case *ast.Field:
			for _, ident := range node.Names {
				if ident.Name == name {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func flagListParents(root ast.Node) map[ast.Node]ast.Node {
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(root, func(node ast.Node) bool {
		if node == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if len(stack) > 0 {
			parents[node] = stack[len(stack)-1]
		}
		stack = append(stack, node)
		return true
	})
	return parents
}

func flagListName(spec string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(spec), " ")
	return name
}

func flagListString(expr ast.Expr) (string, bool) {
	switch expr := expr.(type) {
	case *ast.BasicLit:
		if expr.Kind == token.STRING {
			value, err := strconv.Unquote(expr.Value)
			return value, err == nil
		}
	case *ast.BinaryExpr:
		if expr.Op == token.ADD {
			left, okLeft := flagListString(expr.X)
			right, okRight := flagListString(expr.Y)
			return left + right, okLeft && okRight
		}
	case *ast.ParenExpr:
		return flagListString(expr.X)
	}
	return "", false
}

type flagListEnv struct {
	values map[string]bool
	src    *flagListSource
	fn     *ast.FuncDecl
	locals map[string][]ast.Expr
	seen   map[string]bool
}

func (env *flagListEnv) eval(expr ast.Expr, out map[string]bool) bool {
	complete := true
	switch expr := expr.(type) {
	case nil:
	case *ast.ParenExpr:
		return env.eval(expr.X, out)
	case *ast.CompositeLit:
		for _, element := range expr.Elts {
			if kv, ok := element.(*ast.KeyValueExpr); ok {
				complete = env.eval(kv.Value, out) && complete
				continue
			}
			if text, ok := flagListString(element); ok {
				out[flagListName(text)] = true
				env.noteValue(text)
			} else if _, ok := element.(*ast.CompositeLit); ok {
				complete = env.eval(element, out) && complete
			} else {
				complete = false
			}
		}
	case *ast.Ident:
		if expr.Name == "nil" {
			return true
		}
		if env.seen[expr.Name] {
			return true
		}
		env.seen[expr.Name] = true
		defer delete(env.seen, expr.Name)
		values, ok := env.locals[expr.Name]
		if !ok {
			values, ok = env.src.vars[expr.Name]
		}
		if !ok {
			return false
		}
		for _, value := range values {
			complete = env.eval(value, out) && complete
		}
	case *ast.IndexExpr:
		return env.eval(expr.X, out)
	case *ast.CallExpr:
		switch fun := expr.Fun.(type) {
		case *ast.Ident:
			if fun.Name == "append" {
				for i, arg := range expr.Args {
					if text, ok := flagListString(arg); ok && i > 0 {
						out[flagListName(text)] = true
						env.noteValue(text)
					} else {
						complete = env.eval(arg, out) && complete
					}
				}
				return complete
			}
			if fun.Name == "commandFlags" && len(expr.Args) == 1 {
				return env.eval(expr.Args[0], out)
			}
			if callee := env.src.funcs[fun.Name]; callee != nil && !env.seen["func "+fun.Name] {
				env.seen["func "+fun.Name] = true
				defer delete(env.seen, "func "+fun.Name)
				inner := &flagListEnv{src: env.src, fn: callee, locals: flagListLocals(callee), seen: env.seen, values: env.values}
				ast.Inspect(callee.Body, func(node ast.Node) bool {
					if ret, ok := node.(*ast.ReturnStmt); ok {
						for _, result := range ret.Results {
							complete = inner.eval(result, out) && complete
						}
					}
					_, isLit := node.(*ast.FuncLit)
					return !isLit
				})
				return complete
			}
		case *ast.SelectorExpr:
			if fun.Sel.Name == "Clone" && len(expr.Args) == 1 {
				return env.eval(expr.Args[0], out)
			}
		}
		return false
	default:
		return false
	}
	return complete
}

func flagListLocals(fn *ast.FuncDecl) map[string][]ast.Expr {
	locals := map[string][]ast.Expr{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			if len(node.Rhs) == 1 && len(node.Lhs) == 2 {
				if _, ok := node.Rhs[0].(*ast.IndexExpr); ok {
					if ident, ok := node.Lhs[0].(*ast.Ident); ok {
						locals[ident.Name] = append(locals[ident.Name], node.Rhs[0])
					}
				}
			}
			if len(node.Lhs) != len(node.Rhs) {
				return true
			}
			for i, lhs := range node.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok {
					locals[ident.Name] = append(locals[ident.Name], node.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			for i, ident := range node.Names {
				if i < len(node.Values) {
					locals[ident.Name] = append(locals[ident.Name], node.Values[i])
				} else {
					locals[ident.Name] = append(locals[ident.Name], nil)
				}
			}
		}
		return true
	})
	return locals
}

func flagListTerminates(stmt ast.Stmt) bool {
	switch stmt := stmt.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.ExprStmt:
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			return fun.Name == "panic"
		case *ast.SelectorExpr:
			text := types.ExprString(fun)
			return text == "os.Exit" || text == "log.Fatal" || text == "log.Fatalf"
		}
	case *ast.BlockStmt:
		return len(stmt.List) > 0 && flagListTerminates(stmt.List[len(stmt.List)-1])
	case *ast.IfStmt:
		return stmt.Else != nil && flagListTerminates(stmt.Body) && flagListTerminates(stmt.Else)
	}
	return false
}

func flagListBlockTerminates(list []ast.Stmt) bool {
	return len(list) > 0 && flagListTerminates(list[len(list)-1])
}

func (w *flagListWalker) tag(expr ast.Expr) string {
	text := types.ExprString(expr)
	for i := 0; i < 8; i++ {
		alias, ok := w.aliases[text]
		if !ok {
			break
		}
		text = alias
	}
	return text
}

func (w *flagListWalker) rootArgsLike(expr ast.Expr) bool {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return w.argsLike[e.Name]
		case *ast.SliceExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.CallExpr:
			if len(e.Args) == 0 {
				return false
			}
			expr = e.Args[0]
		default:
			return false
		}
	}
}

func (w *flagListWalker) record(lit *ast.BasicLit, how string) {
	text, ok := flagListString(lit)
	if !ok || !flagListLiteral.MatchString(text) || text == "--help" {
		return
	}
	if previous, seen := w.reads[text]; !seen || (strings.HasPrefix(how, "inline-") && !strings.HasPrefix(previous, "inline-")) {
		w.reads[text] = how + " " + w.src.fset.Position(lit.Pos()).String()
	}
}

func (w *flagListWalker) collect(node ast.Node, path flagListPath) {
	if node == nil {
		return
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			_, defined := w.parents[n].(*ast.AssignStmt)
			return !defined
		case *ast.CompositeLit:
			if ident, ok := n.Type.(*ast.Ident); ok && ident.Name == "commandFlags" {
				return false
			}
		case *ast.SwitchStmt:
			if n.Tag != nil {
				if values, ok := path.tags[w.tag(n.Tag)]; ok {
					w.collect(n.Init, path)
					for _, clause := range w.matchingClauses(n, values) {
						for _, stmt := range clause.Body {
							w.collect(stmt, path)
						}
					}
					return false
				}
			}
			if assign, ok := n.Init.(*ast.AssignStmt); ok && len(assign.Lhs) == len(assign.Rhs) {
				for i, lhs := range assign.Lhs {
					if ident, ok := lhs.(*ast.Ident); ok && w.rootArgsLike(assign.Rhs[i]) {
						w.argsLike[ident.Name] = true
					}
				}
			}
			if n.Tag != nil && w.rootArgsLike(n.Tag) {
				for _, stmt := range n.Body.List {
					for _, value := range stmt.(*ast.CaseClause).List {
						if lit, ok := value.(*ast.BasicLit); ok {
							w.record(lit, "case")
						}
					}
				}
			}
		case *ast.IfStmt:
			if taken, decided := w.branchTaken(n.Cond, path); decided {
				w.collect(n.Init, path)
				if taken {
					w.collect(n.Body, path)
				} else {
					w.collect(n.Else, path)
				}
				return false
			}
		case *ast.RangeStmt:
			if w.rootArgsLike(n.X) {
				if ident, ok := n.Value.(*ast.Ident); ok {
					w.argsLike[ident.Name] = true
				}
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, lhs := range n.Lhs {
					ident, ok := lhs.(*ast.Ident)
					if !ok {
						continue
					}
					if w.rootArgsLike(n.Rhs[i]) {
						w.argsLike[ident.Name] = true
					}
				}
			}
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				if lit, ok := n.Y.(*ast.BasicLit); ok && w.rootArgsLike(n.X) {
					w.record(lit, "compare")
				}
				if lit, ok := n.X.(*ast.BasicLit); ok && w.rootArgsLike(n.Y) {
					w.record(lit, "compare")
				}
			}
		case *ast.CallExpr:
			w.call(n, path)
		}
		return true
	})
}

func (w *flagListWalker) ifTagLiteral(cond ast.Expr) (string, string, token.Token, bool) {
	switch c := cond.(type) {
	case *ast.ParenExpr:
		return w.ifTagLiteral(c.X)
	case *ast.UnaryExpr:
		if c.Op == token.NOT {
			lit, tag, op, ok := w.ifTagLiteral(c.X)
			if op == token.EQL {
				op = token.NEQ
			} else {
				op = token.EQL
			}
			return lit, tag, op, ok
		}
	case *ast.CallExpr:
		if ident, ok := c.Fun.(*ast.Ident); ok && ident.Name == "hasFlag" && len(c.Args) == 2 {
			if text, ok := flagListString(c.Args[1]); ok {
				return "true", "has:" + text, token.EQL, true
			}
		}
	case *ast.BinaryExpr:
		if c.Op == token.LAND {
			if lit, tag, op, ok := w.ifTagLiteral(c.X); ok && op == token.EQL {
				return lit, tag, token.LAND, true
			}
			return "", "", 0, false
		}
		if c.Op != token.EQL && c.Op != token.NEQ {
			return "", "", 0, false
		}
		if text, ok := flagListString(c.Y); ok {
			return text, w.tag(c.X), c.Op, true
		}
	}
	return "", "", 0, false
}

func (w *flagListWalker) branchTaken(cond ast.Expr, path flagListPath) (taken, decided bool) {
	lit, tag, op, ok := w.ifTagLiteral(cond)
	if !ok {
		return false, false
	}
	values, known := path.tags[tag]
	if !known {
		return false, false
	}
	matches := false
	for _, value := range values {
		if value == lit {
			matches = true
		}
	}
	switch op {
	case token.NEQ:
		return !matches, true
	case token.LAND:
		if !matches {
			return false, true
		}
		return false, false
	}
	return matches, true
}

func (w *flagListWalker) matchingClauses(sw *ast.SwitchStmt, values []string) []*ast.CaseClause {
	var matched []*ast.CaseClause
	var fallback *ast.CaseClause
	for _, stmt := range sw.Body.List {
		clause := stmt.(*ast.CaseClause)
		if clause.List == nil {
			fallback = clause
			continue
		}
		for _, expr := range clause.List {
			text, ok := flagListString(expr)
			if !ok {
				matched = append(matched, clause)
				break
			}
			hit := false
			for _, value := range values {
				if value == text {
					hit = true
				}
			}
			if hit {
				matched = append(matched, clause)
				break
			}
		}
	}
	if len(matched) == 0 && fallback != nil {
		matched = append(matched, fallback)
	}
	return matched
}

func (w *flagListWalker) call(call *ast.CallExpr, path flagListPath) {
	var name string
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		name = fun.Name
	case *ast.SelectorExpr:
		if flagListContainers[fun.Sel.Name] && len(call.Args) == 2 && w.rootArgsLike(call.Args[0]) {
			if lit, ok := call.Args[1].(*ast.BasicLit); ok {
				w.record(lit, "contains")
			}
			return
		}
		name = types.ExprString(fun)
	default:
		return
	}
	if name == "append" || name == "commandFlags" {
		return
	}
	callee := w.src.resolve(w.fn, call.Fun)
	if callee != nil && flagListTokenizers[w.src.pkgOf[callee]+"."+callee.Name.Name] {
		return
	}
	if callee == nil {
		if _, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
			return
		}
		if flagListContainers[name] && len(call.Args) == 2 && w.rootArgsLike(call.Args[0]) {
			if lit, ok := call.Args[1].(*ast.BasicLit); ok {
				w.record(lit, "contains")
			}
			return
		}
		if w.isLocalReader(name) {
			how := "reader " + name
			if lit := flagListClosure(w.fn, name); lit != nil && flagListAcceptsInline(lit.Body) {
				how = "inline-reader " + name
			}
			for _, arg := range call.Args {
				if lit, ok := arg.(*ast.BasicLit); ok {
					w.record(lit, how)
				}
			}
			return
		}
		if lit := flagListClosure(w.fn, name); lit != nil && !w.visited[w.fn.Name.Name+"."+name] {
			w.visited[w.fn.Name.Name+"."+name] = true
			w.collect(lit.Body, path)
		}
		return
	}
	passesArgs := false
	var calleeArgs []string
	params := flagListParamNames(callee)
	for i, arg := range call.Args {
		if w.rootArgsLike(arg) {
			passesArgs = true
			if i < len(params) {
				calleeArgs = append(calleeArgs, params[i])
			} else if len(params) > 0 {
				calleeArgs = append(calleeArgs, params[len(params)-1])
			}
		}
	}
	if !passesArgs {
		return
	}
	how := "reader " + name
	if flagListAcceptsInline(callee.Body) {
		how = "inline-reader " + name
	}
	for _, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok {
			w.record(lit, how)
		}
	}
	key := w.src.fset.Position(callee.Pos()).String()
	if w.depth >= 5 || w.visited[key] || flagListOwnsGate(callee) {
		return
	}
	w.visited[key] = true
	inner := &flagListWalker{src: w.src, fn: callee, parents: flagListParents(callee.Body), argsLike: map[string]bool{}, aliases: flagListAliases(callee), reads: w.reads, visited: w.visited, depth: w.depth + 1}
	for _, param := range calleeArgs {
		inner.argsLike[param] = true
	}
	mapped := flagListPath{tags: map[string][]string{}}
	for key, values := range path.tags {
		if strings.HasPrefix(key, "has:") {
			mapped.tags[key] = values
		}
	}
	for i, arg := range call.Args {
		ident, ok := arg.(*ast.Ident)
		if !ok || i >= len(params) {
			continue
		}
		for key, values := range path.tags {
			if key == w.tag(ident) {
				mapped.tags[params[i]] = values
			}
			if rest, ok := strings.CutPrefix(key, w.tag(ident)+"["); ok {
				mapped.tags[params[i]+"["+rest] = values
			}
		}
	}
	inner.collect(callee.Body, mapped)
}

func flagListOwnsGate(fn *ast.FuncDecl) bool {
	owns := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && flagListGateMethods[sel.Sel.Name] && flagListIsCommandFlags(sel.X) {
			owns = true
		}
		if ident, ok := call.Fun.(*ast.Ident); ok && (ident.Name == "validateKnownFlags" || ident.Name == "enforceKnownFlags") {
			owns = true
		}
		return !owns
	})
	return owns
}

func flagListIsCommandFlags(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CompositeLit:
			if ident, ok := node.Type.(*ast.Ident); ok && ident.Name == "commandFlags" {
				found = true
			}
		case *ast.Ident:
			if strings.HasSuffix(node.Name, "Flags") || node.Name == "flags" {
				found = true
			}
		}
		return !found
	})
	return found
}

func (w *flagListWalker) isLocalReader(name string) bool {
	reader := false
	ast.Inspect(w.fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != len(assign.Rhs) {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok || ident.Name != name {
				continue
			}
			lit, ok := assign.Rhs[i].(*ast.FuncLit)
			if !ok {
				continue
			}
			ast.Inspect(lit.Body, func(inner ast.Node) bool {
				if call, ok := inner.(*ast.CallExpr); ok {
					for _, arg := range call.Args {
						if w.rootArgsLike(arg) {
							reader = true
						}
					}
				}
				return !reader
			})
		}
		return !reader
	})
	return reader
}

func flagListParamNames(fn *ast.FuncDecl) []string {
	var names []string
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
		if len(field.Names) == 0 {
			names = append(names, "_")
		}
	}
	return names
}

func flagListStringSliceParams(fn *ast.FuncDecl) []string {
	var names []string
	for _, field := range fn.Type.Params.List {
		if types.ExprString(field.Type) != "[]string" {
			continue
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

func (w *flagListWalker) collectPath(start ast.Node, seed map[string][]string) {
	path := flagListPath{tags: map[string][]string{}}
	for key, values := range seed {
		path.tags[key] = values
	}
	var chain []ast.Node
	for node := start; node != nil; node = w.parents[node] {
		chain = append(chain, node)
		if node == w.fn.Body {
			break
		}
	}
	for i := 1; i < len(chain); i++ {
		child := chain[i-1]
		switch parent := chain[i].(type) {
		case *ast.CaseClause:
			if sw, ok := w.parents[w.parents[parent]].(*ast.SwitchStmt); ok && sw.Tag != nil {
				var values []string
				for _, expr := range parent.List {
					if text, ok := flagListString(expr); ok {
						values = append(values, text)
					}
				}
				if len(values) > 0 {
					path.tags[w.tag(sw.Tag)] = values
				}
			}
		case *ast.IfStmt:
			if lit, tag, op, ok := w.ifTagLiteral(parent.Cond); ok {
				if child == parent.Body && (op == token.EQL || op == token.LAND) {
					path.tags[tag] = []string{lit}
				}
				if child == parent.Else && op == token.EQL && lit == "true" {
					path.tags[tag] = []string{"false"}
				}
			}
		}
	}
	terminated := false
	for i := 1; i < len(chain); i++ {
		child := chain[i-1]
		var list []ast.Stmt
		switch parent := chain[i].(type) {
		case *ast.BlockStmt:
			switch w.parents[parent].(type) {
			case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
				continue
			}
			list = parent.List
		case *ast.CaseClause:
			list = parent.Body
		case *ast.CommClause:
			list = parent.Body
		case *ast.IfStmt:
			w.collect(parent.Init, path)
			if _, _, op, simple := w.ifTagLiteral(parent.Cond); child == parent.Else && simple && op != token.LAND {
			} else if child != parent.Body {
				w.collect(parent.Cond, path)
			} else if _, _, op, simple := w.ifTagLiteral(parent.Cond); !simple || op == token.LAND {
				w.collect(parent.Cond, path)
			} else if lit, tag, _, _ := w.ifTagLiteral(parent.Cond); strings.HasPrefix(tag, "has:") && lit == "true" {
				w.reads[strings.TrimPrefix(tag, "has:")] = "condition " + w.src.fset.Position(parent.Cond.Pos()).String()
			}
			continue
		case *ast.SwitchStmt:
			w.collect(parent.Init, path)
			w.collect(parent.Tag, path)
			continue
		case *ast.ForStmt:
			w.collect(parent.Init, path)
			w.collect(parent.Cond, path)
			w.collect(parent.Post, path)
			w.collect(parent.Body, path)
			continue
		case *ast.RangeStmt:
			w.collect(parent.X, path)
			w.collect(parent.Body, path)
			continue
		default:
			continue
		}
		index := -1
		for j, stmt := range list {
			if stmt == child {
				index = j
			}
		}
		if index < 0 {
			continue
		}
		for j := 0; j < index; j++ {
			w.collectBefore(list[j], path)
		}
		if i == 1 {
			w.collect(list[index], path)
		}
		if !terminated {
			for j := index + 1; j < len(list); j++ {
				w.collect(list[j], path)
				if w.stops(list[j], path) {
					terminated = true
					break
				}
			}
		}
	}
}

func (w *flagListWalker) collectBefore(stmt ast.Stmt, path flagListPath) {
	switch stmt := stmt.(type) {
	case *ast.IfStmt:
		if _, decided := w.branchTaken(stmt.Cond, path); decided {
			w.collect(stmt, path)
			return
		}
		w.collect(stmt.Init, path)
		if _, _, op, simple := w.ifTagLiteral(stmt.Cond); !simple || op == token.LAND || !flagListTerminates(stmt.Body) {
			w.collect(stmt.Cond, path)
		}
		if !flagListTerminates(stmt.Body) {
			w.collect(stmt.Body, path)
		}
		if stmt.Else != nil && !flagListTerminates(stmt.Else) {
			w.collect(stmt.Else, path)
		}
	case *ast.SwitchStmt:
		if stmt.Tag != nil {
			if _, known := path.tags[w.tag(stmt.Tag)]; known {
				w.collect(stmt, path)
				return
			}
		}
		w.collect(stmt.Init, path)
		w.collect(stmt.Tag, path)
		for _, clause := range stmt.Body.List {
			body := clause.(*ast.CaseClause).Body
			if !flagListBlockTerminates(body) {
				for _, inner := range body {
					w.collect(inner, path)
				}
			}
		}
	default:
		w.collect(stmt, path)
	}
}

type flagListGate struct {
	call     *ast.CallExpr
	receiver ast.Expr
	command  string
	closure  string
	inline   bool
}

func flagListGates(src *flagListSource, fn *ast.FuncDecl, parents map[ast.Node]ast.Node) []flagListGate {
	var gates []flagListGate
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !flagListGateMethods[sel.Sel.Name] || len(call.Args) != 2 || !flagListIsCommandFlags(sel.X) {
			return true
		}
		command := types.ExprString(call.Args[0])
		if text, ok := flagListString(call.Args[0]); ok {
			command = text
		}
		gate := flagListGate{call: call, receiver: sel.X, command: command, inline: sel.Sel.Name == "requireInline"}
		for node := ast.Node(call); node != nil; node = parents[node] {
			if lit, ok := node.(*ast.FuncLit); ok {
				if assign, ok := parents[lit].(*ast.AssignStmt); ok && len(assign.Lhs) == 1 {
					gate.closure = types.ExprString(assign.Lhs[0])
				}
				break
			}
		}
		gates = append(gates, gate)
		return true
	})
	return gates
}

func flagListReferencedLocals(expr ast.Expr, locals map[string][]ast.Expr) []string {
	var names []string
	ast.Inspect(expr, func(node ast.Node) bool {
		if ident, ok := node.(*ast.Ident); ok && len(locals[ident.Name]) > 1 {
			names = append(names, ident.Name)
		}
		return true
	})
	return names
}

func flagListSites(t *testing.T, src *flagListSource) []flagListSite {
	t.Helper()
	var sites []flagListSite
	names := make([]string, 0, len(src.funcs))
	for name := range src.funcs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fn := src.funcs[name]
		if flagListGateMethods[name] {
			continue
		}
		parents := flagListParents(fn.Body)
		locals := flagListLocals(fn)
		for _, gate := range flagListGates(src, fn, parents) {
			type origin struct {
				at     ast.Node
				locals map[string][]ast.Expr
				tags   map[string][]string
				inline []ast.Expr
			}
			var origins []origin
			if gate.closure != "" {
				ast.Inspect(fn.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok || types.ExprString(call.Fun) != gate.closure {
						return true
					}
					override := map[string][]ast.Expr{}
					for k, v := range locals {
						override[k] = v
					}
					lit := flagListClosure(fn, gate.closure)
					params := lit.Type.Params.List
					inlineParams := flagListInlineParams(lit)
					var inline []ast.Expr
					index := 0
					for _, field := range params {
						for _, param := range field.Names {
							if index < len(call.Args) {
								override[param.Name] = []ast.Expr{call.Args[index]}
								if inlineParams[param.Name] {
									inline = append(inline, call.Args[index])
								}
							}
							index++
						}
					}
					origins = append(origins, origin{at: call, locals: override, tags: map[string][]string{}, inline: inline})
					return true
				})
			} else if multi := flagListReferencedLocals(gate.receiver, locals); len(multi) > 0 {
				variable := multi[0]
				ast.Inspect(fn.Body, func(node ast.Node) bool {
					var rhs ast.Expr
					switch node := node.(type) {
					case *ast.AssignStmt:
						for i, lhs := range node.Lhs {
							if ident, ok := lhs.(*ast.Ident); ok && ident.Name == variable && i < len(node.Rhs) {
								rhs = node.Rhs[i]
							}
						}
					default:
						return true
					}
					if rhs == nil {
						return true
					}
					if ident, ok := rhs.(*ast.Ident); ok && ident.Name == "nil" {
						return true
					}
					override := map[string][]ast.Expr{}
					for k, v := range locals {
						override[k] = v
					}
					self := false
					ast.Inspect(rhs, func(inner ast.Node) bool {
						if ident, ok := inner.(*ast.Ident); ok && ident.Name == variable {
							self = true
						}
						return true
					})
					if self {
						return true
					}
					override[variable] = append([]ast.Expr{rhs}, flagListSelfAppends(fn, variable, flagListEnclosingClause(parents, node))...)
					origins = append(origins, origin{at: node, locals: override, tags: map[string][]string{}})
					return true
				})
			} else if index, ok := flagListIndexReceiver(gate.receiver, locals); ok && flagListMapKeys(src, locals, index) != nil {
				for key, value := range flagListMapKeys(src, locals, index) {
					override := map[string][]ast.Expr{}
					for k, v := range locals {
						override[k] = v
					}
					name := flagListRootIdent(index.X)
					for k, v := range flagListLocals(fn) {
						override[k] = v
					}
					override[name] = []ast.Expr{value}
					origins = append(origins, origin{at: gate.call, locals: override, tags: map[string][]string{types.ExprString(index.Index): {key}}})
				}
			} else {
				origins = append(origins, origin{at: gate.call, locals: locals, tags: map[string][]string{}})
			}
			for _, o := range origins {
				env := &flagListEnv{src: src, fn: fn, locals: o.locals, seen: map[string]bool{}, values: map[string]bool{}}
				allowed := map[string]bool{}
				receiver := gate.receiver
				if index, ok := flagListIndexReceiver(receiver, locals); ok && len(o.tags) > 0 {
					receiver = index.X
				}
				complete := env.eval(receiver, allowed)
				inline := map[string]bool{}
				for _, expr := range o.inline {
					env.eval(expr, inline)
				}
				if gate.inline {
					env.eval(receiver, inline)
				}
				for flag := range flagListInlineLiterals(fn) {
					inline[flag] = true
				}
				walker := &flagListWalker{src: src, fn: fn, parents: parents, argsLike: map[string]bool{}, aliases: map[string]string{}, reads: map[string]string{}, visited: map[string]bool{name: true}}
				for _, param := range flagListStringSliceParams(fn) {
					walker.argsLike[param] = true
				}
				for _, arg := range gate.call.Args[1:] {
					if ident := flagListRootIdent(arg); ident != "" {
						walker.argsLike[ident] = true
					}
				}
				for local, values := range locals {
					if len(values) == 1 && values[0] != nil && walker.rootArgsLike(values[0]) {
						switch values[0].(type) {
						case *ast.IndexExpr, *ast.SliceExpr:
							walker.argsLike[local] = true
						}
					}
				}
				walker.aliases = flagListAliases(fn)
				for key, values := range o.tags {
					o.tags[walker.tag(&ast.Ident{Name: key})] = values
				}
				walker.collectPath(o.at, o.tags)
				sites = append(sites, flagListSite{
					command:  gate.command,
					position: src.fset.Position(o.at.Pos()).String(),
					allowed:  allowed,
					inline:   inline,
					values:   env.values,
					partial:  !complete,
					reads:    walker.reads,
				})
			}
		}
	}
	return sites
}

func flagListRootIdent(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.SliceExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		default:
			return ""
		}
	}
}

func flagListClosure(fn *ast.FuncDecl, name string) *ast.FuncLit {
	var found *ast.FuncLit
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || types.ExprString(assign.Lhs[0]) != name {
			return true
		}
		if lit, ok := assign.Rhs[0].(*ast.FuncLit); ok {
			found = lit
		}
		return found == nil
	})
	return found
}

func TestLaw_CommandFlags_EveryFlagAHandlerReadsIsAllowed(t *testing.T) {
	src := loadFlagListSource(t)
	sites := flagListSites(t, src)
	if len(sites) < 150 {
		t.Fatalf("found %d commandFlags gates; the parser walk lost its way", len(sites))
	}
	var misses, unread []string
	for _, site := range sites {
		for flag, where := range site.reads {
			if !site.allowed[flag] && !flagListReadElsewhere[site.command+" "+flag] {
				misses = append(misses, fmt.Sprintf("%s (%s) reads %s at %s but does not allow it", site.command, site.position, flag, where))
			} else if strings.HasPrefix(where, "inline-") && flagListTakesValue(site, flag) && !site.inline[flag] {
				misses = append(misses, fmt.Sprintf("%s (%s) reads %s=VALUE at %s but refuses that form", site.command, site.position, flag, where))
			}
		}
		for flag := range site.allowed {
			if _, read := site.reads[flag]; !read && !site.partial {
				unread = append(unread, fmt.Sprintf("%s (%s) allows %s", site.command, site.position, flag))
			}
		}
	}
	sort.Strings(misses)
	sort.Strings(unread)
	if out := os.Getenv("COMPOUND_FLAG_LIST_REPORT"); out != "" {
		var report strings.Builder
		for _, site := range sites {
			var allowed, reads []string
			for flag := range site.allowed {
				allowed = append(allowed, flag)
			}
			for flag, where := range site.reads {
				reads = append(reads, flag+"@"+where)
			}
			sort.Strings(allowed)
			sort.Strings(reads)
			fmt.Fprintf(&report, "SITE\t%s\t%s\tpartial=%v\tallowed=%s\treads=%s\n", site.command, site.position, site.partial, strings.Join(allowed, ","), strings.Join(reads, " "))
		}
		for _, line := range unread {
			fmt.Fprintf(&report, "UNREAD\t%s\n", line)
		}
		if err := os.WriteFile(out, []byte(report.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(misses) > 0 {
		t.Fatalf("%d flags a handler reads but its commandFlags list refuses:\n%s", len(misses), strings.Join(misses, "\n"))
	}
}

var flagListReadElsewhere = map[string]bool{
	"harness --apply":   true,
	"harness --harness": true,
	"harness --home":    true,
	"harness --json":    true,
	"harness --skill":   true,
}

func flagListInlineLiterals(fn *ast.FuncDecl) map[string]bool {
	flags := map[string]bool{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if lit, ok := node.(*ast.BasicLit); ok {
			if text, ok := flagListString(lit); ok && strings.HasSuffix(text, "=") && flagListLiteral.MatchString(strings.TrimSuffix(text, "=")) {
				flags[strings.TrimSuffix(text, "=")] = true
			}
		}
		return true
	})
	return flags
}

func flagListEnclosingClause(parents map[ast.Node]ast.Node, node ast.Node) ast.Node {
	for current := parents[node]; current != nil; current = parents[current] {
		if clause, ok := current.(*ast.CaseClause); ok {
			return clause
		}
	}
	return nil
}

func flagListSelfAppends(fn *ast.FuncDecl, variable string, clause ast.Node) []ast.Expr {
	var extra []ast.Expr
	parents := flagListParents(fn.Body)
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != len(assign.Rhs) || flagListEnclosingClause(parents, assign) != clause {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok || ident.Name != variable {
				continue
			}
			call, ok := assign.Rhs[i].(*ast.CallExpr)
			if !ok || types.ExprString(call.Fun) != "append" || len(call.Args) == 0 || types.ExprString(call.Args[0]) != variable {
				continue
			}
			extra = append(extra, &ast.CallExpr{Fun: ast.NewIdent("append"), Args: append([]ast.Expr{ast.NewIdent("nil")}, call.Args[1:]...)})
		}
		return true
	})
	return extra
}

func flagListMapKeys(src *flagListSource, locals map[string][]ast.Expr, index *ast.IndexExpr) map[string]ast.Expr {
	name := flagListRootIdent(index.X)
	values := locals[name]
	if len(values) == 0 {
		values = src.vars[name]
	}
	if len(values) != 1 {
		return nil
	}
	lit, ok := values[0].(*ast.CompositeLit)
	if !ok {
		return nil
	}
	if _, isMap := lit.Type.(*ast.MapType); !isMap {
		return nil
	}
	keys := map[string]ast.Expr{}
	for _, element := range lit.Elts {
		kv, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		key, ok := flagListString(kv.Key)
		if !ok {
			return nil
		}
		keys[key] = kv.Value
	}
	return keys
}

func flagListAliases(fn *ast.FuncDecl) map[string]string {
	aliases := map[string]string{}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != len(assign.Rhs) {
			return true
		}
		for i, lhs := range assign.Lhs {
			ident, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			switch assign.Rhs[i].(type) {
			case *ast.IndexExpr, *ast.Ident:
				if _, exists := aliases[ident.Name]; !exists && types.ExprString(assign.Rhs[i]) != ident.Name {
					aliases[ident.Name] = types.ExprString(assign.Rhs[i])
				}
			}
		}
		return true
	})
	return aliases
}

func flagListIndexReceiver(receiver ast.Expr, locals map[string][]ast.Expr) (*ast.IndexExpr, bool) {
	if index, ok := receiver.(*ast.IndexExpr); ok {
		return index, true
	}
	if ident, ok := receiver.(*ast.Ident); ok && len(locals[ident.Name]) == 1 {
		index, ok := locals[ident.Name][0].(*ast.IndexExpr)
		return index, ok
	}
	return nil, false
}

func (w *flagListWalker) stops(stmt ast.Stmt, path flagListPath) bool {
	if flagListTerminates(stmt) {
		return true
	}
	switch stmt := stmt.(type) {
	case *ast.IfStmt:
		taken, decided := w.branchTaken(stmt.Cond, path)
		if !decided {
			return false
		}
		if taken {
			return flagListTerminates(stmt.Body)
		}
		return stmt.Else != nil && flagListTerminates(stmt.Else)
	case *ast.SwitchStmt:
		if stmt.Tag == nil {
			return false
		}
		values, known := path.tags[w.tag(stmt.Tag)]
		if !known {
			return false
		}
		clauses := w.matchingClauses(stmt, values)
		for _, clause := range clauses {
			if !flagListBlockTerminates(clause.Body) {
				return false
			}
		}
		return len(clauses) > 0
	}
	return false
}

func flagListAcceptsInline(body ast.Node) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if binary, ok := node.(*ast.BinaryExpr); ok && binary.Op == token.ADD {
			if text, ok := flagListString(binary.Y); ok && text == "=" {
				found = true
			}
		}
		if call, ok := node.(*ast.CallExpr); ok && len(call.Args) == 2 {
			if text, ok := flagListString(call.Args[1]); ok && text == "=" && strings.HasSuffix(types.ExprString(call.Fun), "Cut") {
				found = true
			}
		}
		return !found
	})
	return found
}

func flagListInlineParams(lit *ast.FuncLit) map[string]bool {
	params := map[string]bool{}
	ast.Inspect(lit.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && types.ExprString(call.Fun) == "slices.ContainsFunc" && len(call.Args) == 2 {
			if ident, ok := call.Args[0].(*ast.Ident); ok {
				params[ident.Name] = true
			}
		}
		return true
	})
	return params
}

func flagListTakesValue(site flagListSite, flag string) bool {
	return site.values[flag]
}

func (env *flagListEnv) noteValue(spec string) {
	if strings.Contains(strings.TrimSpace(spec), " ") && env.values != nil {
		env.values[flagListName(spec)] = true
	}
}
