package conventions_test

import (
	"go/ast"
	"slices"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// viewPackages are those that compute and print a status, which starts no
// process (STA-12). A package that they call to start one for another operation
// is not here.
var viewPackages = []string{
	"api", "plan", "status", "scope", "engine", "internal/cli", "internal/markdown", "internal/nfc", "internal/term",
}

func TestThePackagesOfAViewStartNoProcess(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-12/1")

	read := 0
	for _, f := range goFiles(t, root) {
		if f.test || !slices.Contains(viewPackages, f.dir) {
			continue
		}
		read++
		for spec, imported := range f.imports() {
			if imported == "os/exec" {
				t.Errorf("%s: imports os/exec", f.at(spec))
			}
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && slices.Contains([]string{"StartProcess", "ForkExec", "Exec"}, sel.Sel.Name) {
				if x, ok := sel.X.(*ast.Ident); ok && (x.Name == "os" || x.Name == "syscall") {
					t.Errorf("%s: %s.%s", f.at(n), x.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}
	// The floor fails a walk that found nothing (ENG-10).
	if read < 20 {
		t.Errorf("read %d files", read)
	}
}
