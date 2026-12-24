package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// policy says which packages the analyzer checks, and which uses it
// allows there.
type policy struct {
	// scope holds the import paths of the packages to check. A path that
	// ends in "/..." matches every package under it too.
	scope []string
	// skip holds packages of scope that the analyzer does not check, with
	// the reason.
	skip map[string]string
	// exceptions holds the uses that the analyzer allows.
	exceptions []exception
}

// exception allows the uses that break the rules in the files of the
// package pkg.
type exception struct {
	pkg string
	// files holds the base names of the files. If it is empty, the
	// exception holds for every file of pkg.
	files []string
	// rules holds the names of the rules, as in [rules].
	rules []string
	// reason says why the uses are allowed.
	reason string
}

// inScope reports whether the analyzer checks the package path.
func (p *policy) inScope(path string) bool {
	if _, ok := p.skip[path]; ok {
		return false
	}
	return p.matches(path)
}

// matches reports whether path matches a pattern of scope.
func (p *policy) matches(path string) bool {
	for _, s := range p.scope {
		if base, ok := strings.CutSuffix(s, "/..."); ok {
			if path == base || strings.HasPrefix(path, base+"/") {
				return true
			}
		} else if path == s {
			return true
		}
	}
	return false
}

// excepted reports whether an exception allows a use that breaks rule in
// the file name of the package pkg.
func (p *policy) excepted(pkg, name, rule string) bool {
	for _, e := range p.exceptions {
		if e.pkg == pkg && slices.Contains(e.rules, rule) &&
			(len(e.files) == 0 || slices.Contains(e.files, name)) {
			return true
		}
	}
	return false
}

// newAnalyzer returns an analyzer that checks the packages of p.
func newAnalyzer(p *policy) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: "appletvet",
		Doc:  "check that the applets keep the rules of D49 and D56",
		URL:  "https://github.com/xo/hail/blob/main/docs/decisions/README.md",
		Run: func(pass *analysis.Pass) (any, error) {
			// the main package of a test, which go test writes, has
			// a path that ends in .test
			path := pass.Pkg.Path()
			if !p.inScope(path) || strings.HasSuffix(path, ".test") {
				return nil, nil
			}
			c := &vetter{pass: pass, policy: p}
			c.run()
			return nil, nil
		},
	}
}

// vetter checks one package.
type vetter struct {
	pass   *analysis.Pass
	policy *policy
	// files holds the files to check: every file that is not a test.
	files []*ast.File
	// initOnly holds the functions of the package that only the init
	// functions call, directly or through other such functions.
	initOnly map[*types.Func]bool
}

// run checks every file of the package.
func (c *vetter) run() {
	for _, f := range c.pass.Files {
		if !strings.HasSuffix(c.pass.Fset.File(f.Pos()).Name(), "_test.go") {
			c.files = append(c.files, f)
		}
	}
	c.findInitOnly()
	for _, f := range c.files {
		c.imports(f)
		c.directives(f)
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				// a package variable gets its first value at init
				c.walk(d, true, false)
			case *ast.FuncDecl:
				init := d.Recv == nil && d.Name.Name == "init"
				obj, _ := c.pass.TypesInfo.Defs[d.Name].(*types.Func)
				only := init || obj != nil && c.initOnly[obj]
				c.walk(d, only, only)
			}
		}
	}
}

// report reports the use at pos that breaks rule, unless an exception
// allows it.
func (c *vetter) report(pos token.Pos, rule, format string, args ...any) {
	name := filepath.Base(c.pass.Fset.File(pos).Name())
	if c.policy.excepted(c.pass.Pkg.Path(), name, rule) {
		return
	}
	info := rules[rule]
	c.pass.Reportf(pos, "%s: %s (%s, %s)", fmt.Sprintf(format, args...), info.text, rule, info.source)
}

// imports checks the imports of f.
func (c *vetter) imports(f *ast.File) {
	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		// a package of members is allowed, and the uses of its
		// functions and variables are checked one by one
		_, checked := members[path]
		switch {
		case denyImports[path] != "":
			c.report(spec.Pos(), denyImports[path], "import %q", path)
		case !checked && !allowImports[path] && !c.policy.matches(path):
			c.report(spec.Pos(), "import", "import %q", path)
		}
	}
}

// directives checks the comments of f for go:linkname.
func (c *vetter) directives(f *ast.File) {
	for _, group := range f.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname") {
				c.report(comment.Pos(), "linkname", "go:linkname")
			}
		}
	}
}

// walk checks the uses, the writes and the go statements under n. init
// is true in code that runs only at init. effects is true in the body of
// an init function and of a function that only init calls, where a call
// for its effect is checked.
func (c *vetter) walk(n ast.Node, init, effects bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			c.report(n.Go, "go", "go statement")
		case *ast.Ident:
			c.use(n)
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				for _, lhs := range n.Lhs {
					c.write(lhs, init)
				}
			}
		case *ast.IncDecStmt:
			c.write(n.X, init)
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				c.write(n.Key, init)
				c.write(n.Value, init)
			}
		case *ast.SendStmt:
			c.write(n.Chan, init)
		case *ast.CallExpr:
			c.call(n, init)
			if lit, ok := ast.Unparen(n.Fun).(*ast.FuncLit); ok {
				// a function literal that is called at once runs where
				// it stands
				c.walk(lit.Body, init, effects)
				for _, arg := range n.Args {
					c.walk(arg, init, effects)
				}
				return false
			}
		case *ast.ExprStmt:
			if call, ok := n.X.(*ast.CallExpr); ok && effects && !c.initCall(call) {
				c.report(call.Pos(), "init", "call of %s in init", types.ExprString(call.Fun))
			}
		case *ast.FuncLit:
			// any other function literal can run after init
			if init {
				c.walk(n.Body, false, false)
				return false
			}
		}
		return true
	})
}

// use checks the use of the object that id names.
func (c *vetter) use(id *ast.Ident) {
	obj := c.pass.TypesInfo.Uses[id]
	if obj == nil {
		return
	}
	if b, ok := obj.(*types.Builtin); ok {
		if rule := builtins[b.Name()]; rule != "" {
			c.report(id.Pos(), rule, "%s", b.Name())
		}
		return
	}
	pkg := obj.Pkg()
	if pkg == nil || pkg == c.pass.Pkg {
		return
	}
	switch obj := obj.(type) {
	case *types.Func:
		sig, _ := obj.Type().(*types.Signature)
		if sig != nil && sig.Recv() != nil {
			if rule := methods[obj.FullName()]; rule != "" {
				c.report(id.Pos(), rule, "%s", obj.FullName())
			}
			return
		}
		if rule := memberRule(pkg.Path(), obj.Name(), true); rule != "" {
			c.report(id.Pos(), rule, "%s.%s", pkg.Path(), obj.Name())
		}
	case *types.Var:
		if obj.IsField() || obj.Parent() != pkg.Scope() {
			return
		}
		if rule := memberRule(pkg.Path(), obj.Name(), false); rule != "" {
			c.report(id.Pos(), rule, "%s.%s", pkg.Path(), obj.Name())
		}
	}
}

// memberRule returns the rule that a use of the function or the variable
// name of the package path breaks, or "".
func memberRule(path, name string, isFunc bool) string {
	m, ok := members[path]
	if !ok {
		return ""
	}
	if rule := m.deny[name]; rule != "" {
		return rule
	}
	if isFunc && !m.allow[name] {
		return m.other
	}
	return ""
}

// call checks the writes of the call n: the first argument of delete,
// clear and copy, the receiver of a method with a pointer receiver, and
// the address of a variable that n hands to another package, as
// ox.Bind(&v) does. The analyzer does not follow an address that the
// package keeps, such as p := &v.
func (c *vetter) call(n *ast.CallExpr, init bool) {
	info := c.pass.TypesInfo
	fun := ast.Unparen(n.Fun)
	if c.foreign(fun) {
		for _, arg := range n.Args {
			if u, ok := ast.Unparen(arg).(*ast.UnaryExpr); ok && u.Op == token.AND {
				c.write(u.X, init)
			}
		}
	}
	if id, ok := fun.(*ast.Ident); ok {
		if b, ok := info.Uses[id].(*types.Builtin); ok && len(n.Args) > 0 {
			switch b.Name() {
			case "delete", "clear", "copy":
				c.write(n.Args[0], init)
			}
		}
		return
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	s := info.Selections[sel]
	if s == nil || s.Kind() != types.MethodVal {
		return
	}
	sig, _ := s.Obj().Type().(*types.Signature)
	if sig == nil || sig.Recv() == nil {
		return
	}
	if _, ptr := sig.Recv().Type().(*types.Pointer); !ptr {
		return
	}
	// a method with a pointer receiver on a value takes its address
	if _, ptr := info.TypeOf(sel.X).Underlying().(*types.Pointer); !ptr {
		c.write(sel.X, init)
	}
}

// foreign reports whether the function fun can be code of another
// package: a function or a method of another package, or a function
// value.
func (c *vetter) foreign(fun ast.Expr) bool {
	var id *ast.Ident
	switch f := fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	case *ast.IndexExpr:
		// a generic function, or a function in a slice or a map
		return c.foreign(ast.Unparen(f.X))
	case *ast.IndexListExpr:
		return c.foreign(ast.Unparen(f.X))
	case *ast.CallExpr:
		// a function that a call returns
		return true
	default:
		// a function literal, or a conversion
		return false
	}
	switch obj := c.pass.TypesInfo.Uses[id].(type) {
	case *types.Func:
		return obj.Pkg() != c.pass.Pkg
	case *types.Var:
		return true
	}
	// a builtin, or a conversion
	return false
}

// write checks a write to the expression e: a variable, or a field, an
// element or the target of a pointer under it.
func (c *vetter) write(e ast.Expr, init bool) {
	v := c.root(e)
	if v == nil {
		return
	}
	switch {
	case v.Pkg() != c.pass.Pkg:
		if init {
			c.report(e.Pos(), "init", "write to %s.%s in init", v.Pkg().Path(), v.Name())
		} else {
			c.report(e.Pos(), "state", "write to %s.%s", v.Pkg().Path(), v.Name())
		}
	case !init:
		c.report(e.Pos(), "state", "write to the package variable %s", v.Name())
	}
}

// root returns the package variable under the expression e, or nil.
func (c *vetter) root(e ast.Expr) *types.Var {
	info := c.pass.TypesInfo
	for e != nil {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.SliceExpr:
			e = x.X
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				if _, ok := info.Uses[id].(*types.PkgName); ok {
					e = x.Sel
					continue
				}
			}
			if s := info.Selections[x]; s == nil || s.Kind() != types.FieldVal {
				return nil
			}
			e = x.X
		case *ast.Ident:
			v, ok := info.Uses[x].(*types.Var)
			if !ok || v.IsField() || v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
				return nil
			}
			return v
		default:
			return nil
		}
	}
	return nil
}

// initCall reports whether init may make the call n for its effect: a
// call of a function or a method of the package, of a builtin, of sort,
// slices or maps, or of a method on a variable of the package.
func (c *vetter) initCall(n *ast.CallExpr) bool {
	info := c.pass.TypesInfo
	fun := ast.Unparen(n.Fun)
	var id *ast.Ident
	switch f := fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
		if s := info.Selections[f]; s != nil && s.Kind() == types.MethodVal {
			if v := c.root(f.X); v != nil && v.Pkg() == c.pass.Pkg {
				return true
			}
		}
	default:
		return false
	}
	switch obj := info.Uses[id].(type) {
	case *types.Builtin:
		return true
	case *types.Func:
		if obj.Pkg() == c.pass.Pkg {
			return true
		}
		switch obj.Pkg().Path() {
		case "sort", "slices", "maps":
			return true
		}
	}
	return false
}

// findInitOnly finds the functions of the package that only init calls.
// An unexported function belongs when init reaches it, and each reference
// to it is a call in an init function, in the value of a package variable,
// or in another such function. A reference that is not a call, or that is
// in a function literal, can run after init.
func (c *vetter) findInitOnly() {
	// later stands for code that can run after init
	later := &types.Func{}
	// refs maps each function to the functions that call it. nil stands
	// for an init function or the value of a package variable.
	refs := map[*types.Func][]*types.Func{}
	for _, f := range c.files {
		for _, decl := range f.Decls {
			var from *types.Func
			if d, ok := decl.(*ast.FuncDecl); ok && (d.Recv != nil || d.Name.Name != "init") {
				from, _ = c.pass.TypesInfo.Defs[d.Name].(*types.Func)
				if d.Recv != nil {
					// a method can run at any time
					from = later
				}
			}
			callees := map[*ast.Ident]bool{}
			var stack []ast.Node
			lits := 0
			ast.Inspect(decl, func(n ast.Node) bool {
				if n == nil {
					if _, ok := stack[len(stack)-1].(*ast.FuncLit); ok {
						lits--
					}
					stack = stack[:len(stack)-1]
					return true
				}
				stack = append(stack, n)
				switch n := n.(type) {
				case *ast.FuncLit:
					lits++
				case *ast.CallExpr:
					if id, ok := ast.Unparen(n.Fun).(*ast.Ident); ok {
						callees[id] = true
					}
				case *ast.Ident:
					fn, ok := c.pass.TypesInfo.Uses[n].(*types.Func)
					if !ok || fn.Pkg() != c.pass.Pkg || fn.Type().(*types.Signature).Recv() != nil {
						break
					}
					switch {
					case lits > 0 || !callees[n]:
						refs[fn] = append(refs[fn], later)
					default:
						refs[fn] = append(refs[fn], from)
					}
				}
				return true
			})
		}
	}
	// another package can call an exported function at any time, and the
	// runtime calls main
	c.initOnly = map[*types.Func]bool{}
	for _, f := range c.files {
		for _, decl := range f.Decls {
			d, ok := decl.(*ast.FuncDecl)
			if !ok || d.Recv != nil || d.Name.Name == "init" || d.Name.IsExported() ||
				d.Name.Name == "main" && c.pass.Pkg.Name() == "main" {
				continue
			}
			if fn, ok := c.pass.TypesInfo.Defs[d.Name].(*types.Func); ok {
				c.initOnly[fn] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for fn := range c.initOnly {
			for _, from := range refs[fn] {
				if from != nil && from != fn && !c.initOnly[from] {
					delete(c.initOnly, fn)
					changed = true
					break
				}
			}
		}
	}
	// A function that no init function reaches does not run at init. It can
	// be plain code that only a build for another system calls.
	reached := map[*types.Func]bool{}
	for changed := true; changed; {
		changed = false
		for fn := range c.initOnly {
			if reached[fn] {
				continue
			}
			for _, from := range refs[fn] {
				if from == nil || reached[from] {
					reached[fn] = true
					changed = true
					break
				}
			}
		}
	}
	c.initOnly = reached
}
