package conventions_test

import (
	"go/ast"
	"path"
	"slices"
	"strings"
	"testing"
)

// procDir is the one package that starts processes (ENG-17).
const procDir = "internal/proc"

// processCalls names what starts a process without os/exec. A raw system call
// is among them, because it can fork and exec.
var processCalls = map[string][]string{
	"os": {"StartProcess"},
	"syscall": {
		"StartProcess", "ForkExec", "Exec", "CreateProcess", "CreateProcessAsUser",
		"Syscall", "Syscall6", "Syscall9", "RawSyscall", "RawSyscall6",
		"AllThreadsSyscall", "AllThreadsSyscall6",
	},
}

// processStarts returns each place outside the tests where a package other than
// internal/proc can start a process, and the number of such places in
// internal/proc. internal/testutil is test code (ENG-18).
func processStarts(t *testing.T, tree string) (faults []string, inProc int) {
	t.Helper()
	for _, f := range goFiles(t, tree) {
		if f.test || f.dir == testutilDir {
			continue
		}
		var found []string
		// names maps the name a file gives a package to the package's path.
		names := map[string]string{}
		for spec, imported := range f.imports() {
			// net/http/cgi starts the program it serves.
			if imported == "os/exec" || imported == "net/http/cgi" {
				found = append(found, f.at(spec)+": imports "+imported)
			}
			if processCalls[imported] == nil {
				continue
			}
			name := path.Base(imported)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			if name == "." {
				found = append(found, f.at(spec)+": imports "+imported+" with a dot, which hides its uses")
				continue
			}
			names[name] = imported
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && slices.Contains(processCalls[names[x.Name]], sel.Sel.Name) {
					found = append(found, f.at(sel)+": "+names[x.Name]+"."+sel.Sel.Name)
				}
			}
			return true
		})
		if f.dir == procDir {
			inProc += len(found)
		} else {
			faults = append(faults, found...)
		}
	}
	slices.SortFunc(faults, strings.Compare)
	return faults, inProc
}

func TestOnlyTheProcessPackageStartsProcesses(t *testing.T) {
	t.Parallel()

	faults, inProc := processStarts(t, root)
	for _, fault := range faults {
		t.Errorf("%s: only %s starts processes (ENG-17)", fault, procDir)
	}
	// The floor fails a walk or a match that found nothing (ENG-10).
	if inProc < 1 {
		t.Errorf("found nothing that starts a process in %s", procDir)
	}
}

func TestProcessStartsAreFound(t *testing.T) {
	t.Parallel()

	const source = `package p

import (
	"net/http/cgi"
	o "os"
	"os/exec"
	sc "syscall"
)

func f(run runner) {
	o.StartProcess("/bin/sh", nil, nil)
	start := sc.ForkExec
	sc.Exec("/bin/sh", nil, nil)
	sc.StartProcess("/bin/sh", nil, nil)
	sc.Syscall(0, 0, 0, 0)
	sc.Syscall6(0, 0, 0, 0, 0, 0, 0)
	sc.RawSyscall(0, 0, 0, 0)
	sc.RawSyscall6(0, 0, 0, 0, 0, 0, 0)
	sc.AllThreadsSyscall(0, 0, 0, 0)
	sc.AllThreadsSyscall6(0, 0, 0, 0, 0, 0, 0)

	// None of these starts one.
	sc.Kill(1, 0)
	o.FindProcess(1)
	run.Exec()
}
`
	tree := t.TempDir()
	for name, content := range map[string]string{
		"git/a.go":               source,
		"git/a_test.go":          source,
		"gate/a_plan9.go":        "//go:build live\n\npackage p\n\nimport . \"os\"\n",
		"main.go":                "package main\n\nimport _ \"os/exec\"\n",
		"internal/proc/a.go":     "package p\n\nimport \"os/exec\"\n",
		"internal/proc/sub/a.go": "package p\n\nimport \"os/exec\"\n",
		"internal/testutil/a.go": source,
		"testdata/a.go":          source,
	} {
		write(t, tree, name, content)
	}

	faults, inProc := processStarts(t, tree)
	want := []string{
		"gate/a_plan9.go:5: imports os with a dot, which hides its uses",
		"git/a.go:11: os.StartProcess",
		"git/a.go:12: syscall.ForkExec",
		"git/a.go:13: syscall.Exec",
		"git/a.go:14: syscall.StartProcess",
		"git/a.go:15: syscall.Syscall",
		"git/a.go:16: syscall.Syscall6",
		"git/a.go:17: syscall.RawSyscall",
		"git/a.go:18: syscall.RawSyscall6",
		"git/a.go:19: syscall.AllThreadsSyscall",
		"git/a.go:20: syscall.AllThreadsSyscall6",
		"git/a.go:4: imports net/http/cgi",
		"git/a.go:6: imports os/exec",
		"internal/proc/sub/a.go:3: imports os/exec",
		"main.go:3: imports os/exec",
	}
	slices.Sort(want)
	if !slices.Equal(faults, want) || inProc != 1 {
		t.Errorf("%d in internal/proc, faults:\n%s\nwant:\n%s", inProc, strings.Join(faults, "\n"), strings.Join(want, "\n"))
	}
}
