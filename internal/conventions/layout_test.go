package conventions_test

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
	"testing"
)

func (f goFile) line(pos token.Pos) int {
	return f.set.PositionFor(pos, false).Line
}

// reviewStyle applies the conventions introduced during the package reviews.
// Add each package after applying the conventions in its review.
func reviewStyle(f goFile) bool {
	switch f.dir {
	case "api", "internal/errors", "internal/markdown", "internal/nfc":
		return true
	}
	switch f.name {
	case "plan/plan.go", "plan/front.go", "plan/fields.go", "plan/gate.go",
		"plan/front_test.go", "plan/keys_test.go":
		return true
	}
	return laterReviewStyle(f)
}

func laterReviewStyle(f goFile) bool {
	switch f.dir {
	case "internal/gate", "internal/files", "internal/git", "internal/git/gitfake", "internal/proc", "scope", "status":
		return true
	}
	switch f.name {
	case "plan/body.go", "plan/block.go", "plan/unread.go",
		"plan/body_test.go", "plan/block_test.go", "plan/unclosed_test.go",
		"plan/id.go", "plan/id_test.go", "plan/hashed.go", "plan/hashed_test.go",
		"plan/record.go", "plan/record_test.go", "plan/row.go", "plan/row_test.go",
		"plan/fixture_test.go", "plan/fuzz_test.go",
		"plan/edit.go", "plan/check.go", "plan/edit_test.go", "plan/check_test.go",
		"plan/front_edit_test.go", "plan/review_edit_test.go", "plan/beside_test.go",
		"plan/compose_test.go", "plan/edit_bench_test.go", "plan/edit_fuzz_test.go",
		"plan/export_test.go", "plan/main_test.go",
		"engine/engine.go", "engine/overview.go", "engine/detail.go", "engine/log.go", "engine/check.go",
		"engine/engine_test.go", "engine/detail_gate_test.go", "engine/main_test.go",
		"engine/append.go", "engine/change.go", "engine/init.go", "engine/runlock.go", "engine/settings.go", "engine/write.go",
		"engine/append_test.go", "engine/export_test.go", "engine/init_test.go", "engine/relist_test.go",
		"engine/runlock_test.go", "engine/write_test.go",
		"engine/todos.go", "engine/ids.go", "engine/ack.go", "engine/channel.go",
		"engine/todos_test.go", "engine/ack_test.go", "engine/ack_processes_test.go", "engine/channel_test.go":
		return true
	default:
		return false
	}
}

// declarationFaults checks struct layout throughout the module and the new
// documentation and call layout rules in packages that have adopted them.
func declarationFaults(f goFile) []string {
	var faults []string
	report := func(node ast.Node, message string) {
		faults = append(faults, f.at(node)+": "+message)
	}
	if laterReviewStyle(f) {
		for i := 1; i < len(f.ast.Decls); i++ {
			previous, prevOK := f.ast.Decls[i-1].(*ast.GenDecl)
			current, currOK := f.ast.Decls[i].(*ast.GenDecl)
			if prevOK && currOK && standaloneConst(previous) && standaloneConst(current) &&
				!slices.ContainsFunc(f.ast.Comments, func(comment *ast.CommentGroup) bool {
					return previous.End() <= comment.Pos() && comment.End() <= current.Pos()
				}) {
				report(current, "group adjacent standalone constants")
			}
		}
	}
	if f.dir == "internal/proc" && !f.test || f.name == "internal/gate/deliver.go" {
		for _, name := range durationNames(f) {
			if name.Name != "_" && !strings.HasSuffix(name.Name, "Duration") {
				report(name, "suffix duration constants and fields with Duration")
			}
		}
	}
	ast.Inspect(f.ast, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.StructType:
			previous := n.Fields.Opening
			for _, field := range n.Fields.List {
				if len(field.Names) > 1 || f.line(previous) == f.line(field.Pos()) ||
					f.line(field.End()) == f.line(n.Fields.Closing) {
					report(field, "declare one struct field per line")
				}
				previous = field.End()
			}
		case *ast.TypeSpec:
			if !reviewStyle(f) {
				return true
			}
			if _, function := ast.Unparen(n.Type).(*ast.FuncType); function && !strings.HasSuffix(n.Name.Name, "Func") {
				report(n.Name, "suffix named function types with Func")
			}
			if n.Name.IsExported() {
				for _, member := range typeMembers(n.Type) {
					names := member.Names
					if _, structType := n.Type.(*ast.StructType); structType && len(names) == 0 {
						if name := embeddedName(member.Type); name != nil {
							names = []*ast.Ident{name}
						}
					}
					for _, name := range names {
						if name.IsExported() && !strings.HasPrefix(member.Doc.Text(), name.Name+" ") {
							report(name, "document "+n.Name.Name+"."+name.Name+" in its own comment")
						}
					}
				}
			}
		case *ast.ValueSpec:
			for i, value := range n.Values {
				if i < len(n.Names) && strings.HasSuffix(n.Names[i].Name, "Bytes") && usesLeftShift(value) {
					report(n.Names[i], "use multiplication for byte sizes")
				}
			}
		case *ast.CallExpr:
			if reviewStyle(f) && improperlyWrapped(f, n) {
				report(n, "put each wrapped argument and the closing parenthesis on separate lines")
			}
		}
		return true
	})
	return faults
}

func usesLeftShift(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		if binary, ok := node.(*ast.BinaryExpr); ok && binary.Op == token.SHL {
			found = true
		}
		return !found
	})
	return found
}

func standaloneConst(decl *ast.GenDecl) bool {
	return decl.Tok == token.CONST && !decl.Lparen.IsValid() && decl.Doc == nil
}

func typeMembers(expr ast.Expr) []*ast.Field {
	switch shape := expr.(type) {
	case *ast.StructType:
		return shape.Fields.List
	case *ast.InterfaceType:
		return shape.Methods.List
	default:
		return nil
	}
}

func embeddedName(expr ast.Expr) *ast.Ident {
	switch n := expr.(type) {
	case *ast.Ident:
		return n
	case *ast.SelectorExpr:
		return n.Sel
	case *ast.StarExpr:
		return embeddedName(n.X)
	case *ast.IndexExpr:
		return embeddedName(n.X)
	case *ast.IndexListExpr:
		return embeddedName(n.X)
	default:
		return nil
	}
}

// A multiline expression, such as a closure, can be passed inline. The
// argument list is wrapped when a line break separates any two arguments or
// separates the first argument from the opening parenthesis.
func improperlyWrapped(f goFile, call *ast.CallExpr) bool {
	wrapped, crowded := false, false
	previous := call.Lparen
	for _, arg := range call.Args {
		if f.line(previous) == f.line(arg.Pos()) {
			crowded = true
		} else {
			wrapped = true
		}
		previous = arg.End()
	}
	return wrapped && (crowded || f.line(previous) == f.line(call.Rparen))
}

type typeRef struct {
	file goFile
	expr ast.Expr
}

type typeIndex struct {
	packages map[string]map[string]typeRef
	imports  map[string]string
}

func packageKey(f goFile) string {
	return f.dir + "/" + f.ast.Name.Name
}

func indexTypes(files []goFile) typeIndex {
	index := typeIndex{
		packages: map[string]map[string]typeRef{},
		imports:  map[string]string{},
	}
	for _, f := range files {
		pkg := packageKey(f)
		if !f.test {
			index.imports[f.dir] = pkg
		}
		if index.packages[pkg] == nil {
			index.packages[pkg] = map[string]typeRef{}
		}
		for _, spec := range f.ast.Decls {
			if decl, ok := spec.(*ast.GenDecl); ok && decl.Tok == token.TYPE {
				for _, spec := range decl.Specs {
					declared := spec.(*ast.TypeSpec)
					index.packages[pkg][declared.Name.Name] = typeRef{file: f, expr: declared.Type}
				}
			}
		}
	}
	return index
}

func (index typeIndex) definition(ref typeRef) typeRef {
	switch expr := ref.expr.(type) {
	case *ast.Ident:
		if expr.Obj != nil {
			if spec, ok := expr.Obj.Decl.(*ast.TypeSpec); ok {
				return typeRef{file: ref.file, expr: spec.Type}
			}
			return typeRef{}
		}
		return index.packages[packageKey(ref.file)][expr.Name]
	case *ast.SelectorExpr:
		name, ok := expr.X.(*ast.Ident)
		if !ok {
			return typeRef{}
		}
		for spec, imported := range ref.file.imports() {
			dir, own := moduleDir(imported)
			pkg := index.imports[dir]
			_, importedName, _ := strings.Cut(pkg, dir+"/")
			if spec.Name != nil {
				importedName = spec.Name.Name
			}
			if own && importedName == name.Name {
				return index.packages[pkg][expr.Sel.Name]
			}
		}
	case *ast.IndexExpr:
		return typeRef{file: ref.file, expr: expr.X}
	case *ast.IndexListExpr:
		return typeRef{file: ref.file, expr: expr.X}
	case *ast.StarExpr:
		return typeRef{file: ref.file, expr: expr.X}
	case *ast.ParenExpr:
		return typeRef{file: ref.file, expr: expr.X}
	}
	return typeRef{}
}

// shape resolves source types in this module. Vet also checks unkeyed imported
// struct literals, with exemptions for certain standard library types.
func (index typeIndex) shape(ref typeRef) typeRef {
	seen := map[ast.Expr]struct{}{}
	for ref.expr != nil {
		switch ref.expr.(type) {
		case *ast.StructType, *ast.ArrayType, *ast.MapType:
			return ref
		}
		if _, repeated := seen[ref.expr]; repeated {
			break
		}
		seen[ref.expr] = struct{}{}
		ref = index.definition(ref)
	}
	return typeRef{}
}

func multilineFunction(f goFile, expr ast.Expr) bool {
	pair, ok := expr.(*ast.KeyValueExpr)
	if !ok {
		return false
	}
	function, ok := pair.Value.(*ast.FuncLit)
	return ok && f.line(function.Pos()) != f.line(function.End())
}

func arrayItem(expr ast.Expr) ast.Expr {
	if pair, ok := expr.(*ast.KeyValueExpr); ok {
		return pair.Value
	}
	return expr
}

func splitStructCases(f goFile, elements []ast.Expr) bool {
	return slices.ContainsFunc(elements, func(expr ast.Expr) bool {
		lit, ok := arrayItem(expr).(*ast.CompositeLit)
		return ok && len(lit.Elts) > 0 && f.line(lit.Lbrace) != f.line(lit.Rbrace)
	})
}

// literalFaults follows collection elements to check table cases even when Go
// elides their types.
func literalFaults(f goFile, index typeIndex) []string {
	var faults []string
	laterStyle := laterReviewStyle(f)
	inferred := map[*ast.CompositeLit]typeRef{}
	splitFields := map[*ast.CompositeLit]struct{}{}
	remember := func(item ast.Expr, ref typeRef, split bool) {
		if address, ok := item.(*ast.UnaryExpr); ok && address.Op == token.AND {
			item = address.X
		}
		if literal, ok := item.(*ast.CompositeLit); ok {
			inferred[literal] = ref
			if split {
				splitFields[literal] = struct{}{}
			}
		}
	}
	ast.Inspect(f.ast, func(node ast.Node) bool {
		lit, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		ref := inferred[lit]
		if lit.Type != nil {
			ref = index.shape(typeRef{file: f, expr: lit.Type})
		}
		var element ast.Expr
		var key typeRef
		switch shape := ref.expr.(type) {
		case *ast.StructType:
			var unkeyed, crowded ast.Expr
			_, table := splitFields[lit]
			split := table
			if laterStyle {
				split = split || slices.ContainsFunc(lit.Elts, func(expr ast.Expr) bool {
					return multilineFunction(f, expr)
				})
			}
			previous := lit.Lbrace
			for _, value := range lit.Elts {
				if _, keyed := value.(*ast.KeyValueExpr); !keyed && unkeyed == nil {
					unkeyed = value
				}
				if split && crowded == nil && f.line(previous) == f.line(value.Pos()) {
					crowded = value
				}
				previous = value.End()
			}
			if unkeyed != nil {
				faults = append(faults, f.at(unkeyed)+": label every struct field in this literal")
			}
			if f.test && table && crowded != nil {
				faults = append(faults, f.at(crowded)+": put each test case field on its own line")
			} else if laterStyle && split && (crowded != nil || len(lit.Elts) > 0 && f.line(previous) == f.line(lit.Rbrace)) {
				faults = append(faults, f.at(lit)+": put each struct field and the closing brace on separate lines")
			}
			return true
		case *ast.ArrayType:
			element = shape.Elt
			if laterStyle && mixedListLayout(f, lit.Elts) {
				faults = append(faults, f.at(lit)+": put each element of a wrapped list on its own line")
			}
		case *ast.MapType:
			element = shape.Value
			key = index.shape(typeRef{file: ref.file, expr: shape.Key})
		default:
			return true
		}
		child := index.shape(typeRef{file: ref.file, expr: element})
		_, structCase := child.expr.(*ast.StructType)
		_, list := ref.expr.(*ast.ArrayType)
		split := structCase && (f.test || laterStyle && list && splitStructCases(f, lit.Elts))
		for _, item := range lit.Elts {
			if pair, ok := item.(*ast.KeyValueExpr); ok {
				remember(pair.Key, key, false)
				item = pair.Value
			}
			remember(item, child, split)
		}
		return true
	})
	return faults
}

func mixedListLayout(f goFile, elements []ast.Expr) bool {
	var shared, separate bool
	for i := 1; i < len(elements); i++ {
		if f.line(elements[i-1].End()) == f.line(elements[i].Pos()) {
			shared = true
		} else {
			separate = true
		}
	}
	return shared && separate
}

func sourceLayoutFaults(files []goFile) []string {
	index := indexTypes(files)
	var faults []string
	for _, f := range files {
		faults = append(faults, declarationFaults(f)...)
		faults = append(faults, literalFaults(f, index)...)
	}
	slices.Sort(faults)
	return faults
}

func TestSourceFollowsLayoutConventions(t *testing.T) {
	t.Parallel()

	files := goFiles(t, root)
	if !slices.ContainsFunc(files, reviewStyle) {
		t.Fatal("found no Go files that have adopted the review conventions")
	}
	for _, fault := range sourceLayoutFaults(files) {
		t.Error(fault)
	}
}

func TestSourceConventionViolationsAreFound(t *testing.T) {
	t.Parallel()

	tree := t.TempDir()
	for name, content := range fixtureFiles(t, "layout") {
		write(t, tree, name, content)
	}
	want := []string{
		"internal/markdown/source.go:6: move the enum documentation to its type",
		"internal/markdown/source.go:15: document Block.End in its own comment",
		"internal/markdown/source.go:16: document Block.Range in its own comment",
		"internal/markdown/source.go:22: document Parser.Parse in its own comment",
		"internal/markdown/source.go:27: put each wrapped argument and the closing parenthesis on separate lines",
		"internal/markdown/source_test.go:6: declare one struct field per line",
		"internal/markdown/source_test.go:8: label every struct field in this literal",
		"internal/markdown/source_test.go:8: put each test case field on its own line",
		"internal/markdown/source_test.go:10: put each test case field on its own line",
		"internal/markdown/source_test.go:18: label every struct field in this literal",
		"internal/gate/line.go:4: use multiplication for byte sizes",
		"internal/proc/proc.go:6: suffix duration constants and fields with Duration",
		"internal/proc/proc.go:7: suffix duration constants and fields with Duration",
		"internal/proc/proc.go:13: suffix duration constants and fields with Duration",
		"plan/body.go:5: group adjacent standalone constants",
		"plan/body.go:13: put each struct field and the closing brace on separate lines",
		"plan/body.go:16: put each struct field and the closing brace on separate lines",
		"plan/body.go:31: put each element of a wrapped list on its own line",
		"plan/edit.go:3: suffix named function types with Func",
		"plan/edit.go:5: suffix named function types with Func",
		"plan/row.go:8: document EventClose in its own comment",
	}
	enums, _ := enumFaults(t, tree)
	got := append(sourceLayoutFaults(goFiles(t, tree)), enums...)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("faults:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
