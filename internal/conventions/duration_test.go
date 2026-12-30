package conventions_test

import (
	"go/ast"
	"go/token"
)

// durationNames finds duration constants and fields in a file, including
// constants whose values use the units from time directly.
func durationNames(f goFile) []*ast.Ident {
	var timeName string
	for spec, path := range f.imports() {
		if path == "time" {
			timeName = "time"
			if spec.Name != nil {
				timeName = spec.Name.Name
			}
			break
		}
	}
	if timeName == "" {
		return nil
	}
	selector := func(expr ast.Expr) string {
		if expr, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok {
			if name, ok := expr.X.(*ast.Ident); ok && name.Name == timeName {
				return expr.Sel.Name
			}
		}
		return ""
	}
	var usesUnit func(ast.Expr) bool
	usesUnit = func(expr ast.Expr) bool {
		switch expr := ast.Unparen(expr).(type) {
		case *ast.BinaryExpr:
			switch expr.Op {
			case token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ:
				return false
			case token.SHL, token.SHR:
				return usesUnit(expr.X)
			}
			return usesUnit(expr.X) || usesUnit(expr.Y)
		case *ast.UnaryExpr:
			return usesUnit(expr.X)
		default:
			switch selector(expr) {
			case "Nanosecond", "Microsecond", "Millisecond", "Second", "Minute", "Hour":
				return true
			}
			return false
		}
	}
	var names []*ast.Ident
	ast.Inspect(f.ast, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.StructType:
			for _, field := range n.Fields.List {
				if selector(field.Type) == "Duration" {
					names = append(names, field.Names...)
				}
			}
		case *ast.GenDecl:
			if n.Tok == token.CONST {
				var previous *ast.ValueSpec
				for _, value := range n.Specs {
					spec := value.(*ast.ValueSpec)
					if spec.Type != nil || len(spec.Values) > 0 {
						previous = spec
					}
					if previous == nil {
						continue
					}
					for i, name := range spec.Names {
						if selector(previous.Type) == "Duration" ||
							previous.Type == nil && i < len(previous.Values) && usesUnit(previous.Values[i]) {
							names = append(names, name)
						}
					}
				}
			}
		}
		return true
	})
	return names
}
