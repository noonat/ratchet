package conventions_test

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// enumConstant is one constant of a package, and the syntax that gives it a
// type.
type enumConstant struct {
	name string
	at   string
	// blockDoc locates a comment on the const block itself.
	blockDoc string
	// needsDoc marks variants missing an individual comment.
	needsDoc bool
	// declared is the type of the declaration, and nil when the value gives the
	// type or there is none.
	declared ast.Expr
	value    ast.Expr
}

// enumPackage is what one package declares. A folder can hold a package and its
// external test package, which are two packages.
type enumPackage struct {
	// types holds the defined types. An alias is another name for a type, so it
	// is not one.
	types     map[string]bool
	constants []enumConstant
	// byName finds the constant that a value refers to.
	byName map[string]enumConstant
}

// typeOfConstant returns the name of the package's type that the constant has,
// or "" for a constant of any other type and for an untyped one.
func (p *enumPackage) typeOfConstant(c enumConstant, seen map[string]bool) string {
	if c.declared != nil {
		if name, ok := c.declared.(*ast.Ident); ok && p.types[name.Name] {
			return name.Name
		}
		return ""
	}
	return p.typeOfValue(c.value, seen)
}

// typeOfValue reads the type from a value: a conversion, a reference to another
// constant, or an expression of either.
func (p *enumPackage) typeOfValue(value ast.Expr, seen map[string]bool) string {
	switch v := value.(type) {
	case *ast.CallExpr:
		if name, ok := ast.Unparen(v.Fun).(*ast.Ident); ok && p.types[name.Name] {
			return name.Name
		}
	case *ast.Ident:
		if c, ok := p.byName[v.Name]; ok && !seen[v.Name] {
			seen[v.Name] = true
			return p.typeOfConstant(c, seen)
		}
	case *ast.ParenExpr:
		return p.typeOfValue(v.X, seen)
	case *ast.UnaryExpr:
		return p.typeOfValue(v.X, seen)
	case *ast.BinaryExpr:
		switch v.Op {
		// A comparison is an untyped bool.
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return ""
		// A shift has the type of its left operand.
		case token.SHL, token.SHR:
			return p.typeOfValue(v.X, seen)
		}
		if name := p.typeOfValue(v.X, seen); name != "" {
			return name
		}
		return p.typeOfValue(v.Y, seen)
	}
	return ""
}

// add records the constants of one const declaration. A line with neither a type
// nor a value repeats those of the line above, as in a list that uses iota.
func (p *enumPackage) add(f goFile, decl *ast.GenDecl) {
	var blockDoc string
	if reviewStyle(f) && decl.Lparen.IsValid() && decl.Doc.Text() != "" {
		blockDoc = f.at(decl.Doc)
	}
	var above *ast.ValueSpec
	for _, spec := range decl.Specs {
		spec, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		if spec.Type != nil || len(spec.Values) > 0 {
			above = spec
		}
		for i, name := range spec.Names {
			if name.Name == "_" || above == nil {
				continue
			}
			c := enumConstant{
				name:     name.Name,
				at:       f.at(name),
				blockDoc: blockDoc,
				needsDoc: f.name == "plan/row.go" && !strings.HasPrefix(spec.Doc.Text(), name.Name+" "),
				declared: above.Type,
			}
			if i < len(above.Values) {
				c.value = above.Values[i]
			}
			p.constants = append(p.constants, c)
			p.byName[c.name] = c
		}
	}
}

// startsWithType reports whether the constant's name starts with its type's
// name, with the first letter in the case of the constant's own export. The type
// state does not begin the name statement.
func startsWithType(constant, typeName string) bool {
	first, size := utf8.DecodeRuneInString(typeName)
	if ast.IsExported(constant) {
		first = unicode.ToUpper(first)
	} else {
		first = unicode.ToLower(first)
	}
	rest, ok := strings.CutPrefix(constant, string(first)+typeName[size:])
	next, _ := utf8.DecodeRuneInString(rest)
	return ok && !unicode.IsLower(next)
}

// enumFaults returns naming and documentation faults and the number of
// enumerations found. An enumeration is two or more constants that one package
// declares with one type that it defines.
func enumFaults(t *testing.T, tree string) (faults []string, enums int) {
	t.Helper()
	packages := map[string]*enumPackage{}
	files := goFiles(t, tree)
	in := func(f goFile) *enumPackage {
		key := f.dir + " " + f.ast.Name.Name
		if packages[key] == nil {
			packages[key] = &enumPackage{types: map[string]bool{}, byName: map[string]enumConstant{}}
		}
		return packages[key]
	}
	for _, f := range files {
		p := in(f)
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeSpec:
				if !n.Assign.IsValid() {
					p.types[n.Name.Name] = true
				}
			case *ast.GenDecl:
				if n.Tok == token.CONST {
					p.add(f, n)
				}
			}
			return true
		})
	}
	documentedBlocks := map[string]struct{}{}
	for _, p := range packages {
		byType := map[string][]enumConstant{}
		for _, c := range p.constants {
			if typeName := p.typeOfConstant(c, map[string]bool{c.name: true}); typeName != "" {
				byType[typeName] = append(byType[typeName], c)
			}
		}
		for typeName, constants := range byType {
			// Two files for two platforms can each declare the one constant.
			names := map[string]bool{}
			for _, c := range constants {
				names[c.name] = true
			}
			if len(names) < 2 {
				continue
			}
			enums++
			for _, c := range constants {
				if !startsWithType(c.name, typeName) {
					faults = append(faults, c.at+": "+c.name+" is a constant of "+typeName+", so its name starts with that")
				}
				if c.needsDoc {
					faults = append(faults, c.at+": document "+c.name+" in its own comment")
				}
				if c.blockDoc != "" {
					documentedBlocks[c.blockDoc] = struct{}{}
				}
			}
		}
	}
	for at := range documentedBlocks {
		faults = append(faults, at+": move the enum documentation to its type")
	}
	slices.Sort(faults)
	return faults, enums
}

func TestEnumerationsFollowConventions(t *testing.T) {
	t.Parallel()

	faults, enums := enumFaults(t, root)
	for _, fault := range faults {
		t.Error(fault)
	}
	// The floor fails a walk or a match that found nothing (ENG-10).
	if enums < 3 {
		t.Errorf("found %d enumerations", enums)
	}
}

func TestMisnamedEnumerationConstantsAreFound(t *testing.T) {
	t.Parallel()

	tree := t.TempDir()
	for name, content := range fixtureFiles(t, "enums") {
		write(t, tree, name, content)
	}

	faults, enums := enumFaults(t, tree)
	fault := func(at, name, typeName string) string {
		return at + ": " + name + " is a constant of " + typeName + ", so its name starts with that"
	}
	want := []string{
		fault("bad/a.go:9", "idle", "state"),
		fault("bad/a.go:10", "stateless", "state"),
		fault("bad/a.go:15", "Markdown", "Kind"),
		fault("bad/a.go:16", "textKind", "Kind"),
		fault("bad/a.go:17", "Kindlike", "Kind"),
		fault("bad/a.go:24", "second", "mask"),
		fault("bad/a.go:25", "third", "mask"),
		fault("bad/a_test.go:3", "waiting", "state"),
		fault("bad/b.go:3", "Done", "state"),
	}
	slices.Sort(want)
	// The enumerations are state, Kind and mask of bad, and state, Kind and level
	// of good.
	if !slices.Equal(faults, want) || enums != 6 {
		t.Errorf("found %d enumerations, faults:\n%s\nwant:\n%s", enums, strings.Join(faults, "\n"), strings.Join(want, "\n"))
	}
}
