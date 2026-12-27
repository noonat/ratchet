package conventions_test

import (
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// readsProcess holds the packages that may read the process (ENG-2): main, and
// the tooling of tests and make check. Every other package takes what it needs
// from its caller.
var readsProcess = []string{".", testutilDir, conventionsDir, reportDir, acceptDir}

// commandLine holds the packages of the command line (ENG-2, ENG-18), which may
// import what writes to the terminal. main passes them the rest.
var commandLine = []string{"internal/cli", "internal/doc", "internal/install"}

// terminalImports are the packages of the command line that write to the
// terminal.
var terminalImports = []string{modulePath + "/internal/cli", modulePath + "/internal/term"}

// The check reads syntax and looks for the functions listed below, so an engine
// package can still read the working directory or the environment through:
//   - a relative path that is not a literal
//   - a path function used as a value, as in read := os.ReadFile
//   - a function of another package that takes a path, such as zip.OpenReader
//   - a command with a nil Env, which gets the process's environment, or
//     exec.Command with a bare name, which searches the process's PATH. A
//     command's environment is set in the one process package (ENG-17).

// processState names what exits the process, reads or changes its environment,
// arguments or working directory, or uses its standard streams.
var processState = map[string][]string{
	"os": {
		"Exit", "Args", "Stdin", "Stdout", "Stderr", "NewFile",
		"Getenv", "LookupEnv", "Environ", "ExpandEnv", "Setenv", "Unsetenv", "Clearenv",
		"UserHomeDir", "UserConfigDir", "UserCacheDir", "TempDir",
		"Getwd", "Chdir",
	},
	"syscall": {
		"Exit", "Stdin", "Stdout", "Stderr",
		"Getenv", "Environ", "Setenv", "Unsetenv", "Clearenv",
		"Getwd", "Chdir",
	},
	"fmt": {"Print", "Printf", "Println", "Scan", "Scanf", "Scanln"},
	"log": {
		"Print", "Printf", "Println", "Fatal", "Fatalf", "Fatalln", "Panic", "Panicf", "Panicln",
		"Default", "Output", "Writer", "Flags", "Prefix", "SetOutput", "SetFlags", "SetPrefix",
	},
	"log/slog": {
		"Default", "SetDefault", "With", "Debug", "Info", "Warn", "Error", "Log", "LogAttrs",
		"DebugContext", "InfoContext", "WarnContext", "ErrorContext",
	},
	// Abs reads the working directory.
	"path/filepath": {"Abs"},
	"os/exec":       {"LookPath"},
	// Current reads the environment.
	"os/user": {"Current"},
}

// pathArguments names the functions that read a relative path from the working
// directory, with the positions of their path arguments. CreateTemp and
// MkdirTemp also read TMPDIR when the folder is "".
var pathArguments = map[string]map[string][]int{
	"os": {
		"Chmod": {0}, "Chown": {0}, "Chtimes": {0}, "CopyFS": {0}, "Create": {0}, "CreateTemp": {0},
		"DirFS": {0}, "Lchown": {0}, "Link": {0, 1}, "Lstat": {0}, "Mkdir": {0}, "MkdirAll": {0},
		"MkdirTemp": {0}, "Open": {0}, "OpenFile": {0}, "OpenInRoot": {0}, "OpenRoot": {0},
		"ReadDir": {0}, "ReadFile": {0}, "Readlink": {0}, "Remove": {0}, "RemoveAll": {0},
		"Rename": {0, 1}, "Stat": {0},
		// A link's target is read from the link's own folder.
		"Symlink": {1}, "Truncate": {0}, "WriteFile": {0},
	},
	"path/filepath": {"EvalSymlinks": {0}, "Glob": {0}, "Walk": {0}, "WalkDir": {0}},
}

// relativeLiteral returns the argument as written when it is a string literal
// that is not an absolute path.
func relativeLiteral(arg ast.Expr) (string, bool) {
	literal, ok := arg.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", false
	}
	// The parser accepts only a valid string literal here.
	value, _ := strconv.Unquote(literal.Value)
	return literal.Value, !path.IsAbs(value)
}

// processUses returns each use of the process in the files that may not use it,
// tests aside, and the number of files read.
func processUses(t *testing.T, tree string) (uses []string, files int) {
	t.Helper()
	for _, f := range goFiles(t, tree) {
		if f.test || slices.Contains(readsProcess, f.dir) {
			continue
		}
		files++
		// names maps the name a file gives a package to the package's path.
		names := map[string]string{}
		for spec, imported := range f.imports() {
			// flag reads the process's arguments, which main passes in.
			terminal := slices.Contains(terminalImports, imported) && !slices.Contains(commandLine, f.dir)
			if terminal || imported == "flag" {
				uses = append(uses, f.at(spec)+": imports "+imported)
			}
			if processState[imported] == nil {
				continue
			}
			name := path.Base(imported)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			if name == "." {
				uses = append(uses, f.at(spec)+": imports "+imported+" with a dot, which hides its uses")
				continue
			}
			names[name] = imported
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && slices.Contains(processState[names[x.Name]], n.Sel.Name) {
					uses = append(uses, f.at(n)+": "+names[x.Name]+"."+n.Sel.Name)
				}
			case *ast.CallExpr:
				if fn, ok := n.Fun.(*ast.Ident); ok && (fn.Name == "print" || fn.Name == "println") {
					uses = append(uses, f.at(n)+": the builtin "+fn.Name)
				}
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				x, ok := sel.X.(*ast.Ident)
				if !ok {
					break
				}
				for _, i := range pathArguments[names[x.Name]][sel.Sel.Name] {
					if i >= len(n.Args) {
						continue
					}
					if literal, relative := relativeLiteral(n.Args[i]); relative {
						uses = append(uses, f.at(n)+": "+names[x.Name]+"."+sel.Sel.Name+" with the relative path "+literal)
					}
				}
			}
			return true
		})
	}
	slices.SortFunc(uses, strings.Compare)
	return uses, files
}

func TestTheEngineLeavesTheProcessAlone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-2/1")

	uses, files := processUses(t, root)
	for _, use := range uses {
		t.Errorf("%s: this is taken from the caller (ENG-2)", use)
	}
	// The floor fails a walk that found nothing (ENG-10).
	if files < 2 {
		t.Errorf("read %d files", files)
	}
}

func TestUsesOfTheProcessAreFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-2/1")

	const source = `package p

import (
	"flag"
	"fmt"
	o "os"
	"log"
	"log/slog"
	"path/filepath"
	"syscall"

	"` + modulePath + `/internal/cli"
	"` + modulePath + `/internal/term"
)

func f(run logger) {
	o.Exit(1)
	_ = o.Getenv("A")
	get := o.Getwd
	fmt.Println(o.Stdout, o.Args)
	log.Fatal("x")
	slog.Info("x")
	_, _ = filepath.Abs("x")
	_ = syscall.Environ()
	print("x")
	println("x")

	// What takes its writer, file or folder from the caller is fine.
	fmt.Fprintln(nil, fmt.Sprint(o.ReadFile, filepath.Join, syscall.ENOENT))
	log.New(nil, "", 0).Print("x")
	run.Print("x")
}
`
	paths := `package p

import (
	o "os"
	"os/exec"
	"os/user"
	"path/filepath"
)

func f(dir string) {
	exec.LookPath("git")
	user.Current()
	o.NewFile(1, "")
	o.CreateTemp("", "x")
	o.MkdirTemp("", "x")
	o.Chmod("a", 0)
	o.Chown("b", 0, 0)
	o.Chtimes("c", t, t)
	o.CopyFS("d", nil)
	o.Create("e")
	o.DirFS(".")
	o.Lchown("f", 0, 0)
	o.Link("g", "/h")
	o.Link("/i", "j")
	o.Lstat("k")
	o.Mkdir("l", 0)
	o.MkdirAll("m", 0)
	o.Open("n")
	o.OpenFile("o", 0, 0)
	o.OpenInRoot("p", "/q")
	o.OpenRoot("r")
	o.ReadDir("s")
	o.ReadFile(` + "\x60" + `t/u` + "\x60" + `)
	o.Readlink("v")
	o.Remove("w")
	o.RemoveAll("x")
	o.Rename("y", "/z")
	o.Rename("/y", "z")
	o.Stat("..")
	o.Symlink("/target", "aa")
	o.Truncate("bb", 0)
	o.WriteFile("cc", nil, 0)
	filepath.EvalSymlinks("dd")
	filepath.Glob("*.ee")
	filepath.Walk("ff", nil)
	filepath.WalkDir("gg", nil)

	// What the syntax does not show to be relative passes.
	o.ReadFile(dir)
	o.ReadFile(dir + "/a")
	o.ReadFile("/absolute")
	o.CreateTemp(dir, "x")
	o.MkdirTemp("/absolute", "")
	o.WriteFile(dir, []byte("text"), 0)
	o.OpenInRoot(dir, "name")
	o.Symlink("relative/target", dir)
	exec.Command("git")
	o.ReadFile()
}
`
	tree := t.TempDir()
	for name, content := range map[string]string{
		"paths/a.go":            paths,
		"api/a.go":              source,
		"engine/dot.go":         "//go:build live\n\npackage p\n\nimport . \"os\"\n",
		"status/a_darwin.go":    "package p\n\nimport \"os\"\n\nvar home, _ = os.UserHomeDir()\n",
		"internal/git/a.go":     "package p\n\nimport \"os\"\n\nvar env = os.Environ()\n",
		"api/a_test.go":         source,
		"main.go":               source,
		"internal/cli/a.go":     "package p\n\nimport (\n\t\"flag\"\n\t\"os\"\n\n\t\"" + modulePath + "/internal/term\"\n)\n\nvar v = os.Getenv(\"A\")\n",
		"internal/doc/a.go":     "package p\n\nimport \"" + modulePath + "/internal/cli\"\n\nfunc f() { print(1) }\n",
		"internal/install/a.go": "package p\n\nimport \"os\"\n\nvar x, _ = os.Getwd()\n",
		"testdata/a.go":         source,
		"internal/clinot/a.go":  "package p\n\nimport \"os\"\n\nvar x = os.Exit\n",
	} {
		write(t, tree, name, content)
	}

	uses, files := processUses(t, tree)
	want := []string{
		"api/a.go:12: imports " + modulePath + "/internal/cli",
		"api/a.go:13: imports " + modulePath + "/internal/term",
		"api/a.go:17: os.Exit",
		"api/a.go:18: os.Getenv",
		"api/a.go:19: os.Getwd",
		"api/a.go:20: os.Args",
		"api/a.go:20: os.Stdout",
		"api/a.go:21: log.Fatal",
		"api/a.go:22: log/slog.Info",
		"api/a.go:23: path/filepath.Abs",
		"api/a.go:24: syscall.Environ",
		"api/a.go:25: the builtin print",
		"api/a.go:26: the builtin println",
		"api/a.go:20: fmt.Println",
		"api/a.go:4: imports flag",
		"engine/dot.go:5: imports os with a dot, which hides its uses",
		"internal/clinot/a.go:5: os.Exit",
		"internal/cli/a.go:4: imports flag",
		"internal/cli/a.go:10: os.Getenv",
		"internal/doc/a.go:5: the builtin print",
		"internal/install/a.go:5: os.Getwd",
		"internal/git/a.go:5: os.Environ",
		"status/a_darwin.go:5: os.UserHomeDir",
		`paths/a.go:11: os/exec.LookPath`,
		`paths/a.go:12: os/user.Current`,
		`paths/a.go:13: os.NewFile`,
		`paths/a.go:14: os.CreateTemp with the relative path ""`,
		`paths/a.go:15: os.MkdirTemp with the relative path ""`,
		`paths/a.go:16: os.Chmod with the relative path "a"`,
		`paths/a.go:17: os.Chown with the relative path "b"`,
		`paths/a.go:18: os.Chtimes with the relative path "c"`,
		`paths/a.go:19: os.CopyFS with the relative path "d"`,
		`paths/a.go:20: os.Create with the relative path "e"`,
		`paths/a.go:21: os.DirFS with the relative path "."`,
		`paths/a.go:22: os.Lchown with the relative path "f"`,
		`paths/a.go:23: os.Link with the relative path "g"`,
		`paths/a.go:24: os.Link with the relative path "j"`,
		`paths/a.go:25: os.Lstat with the relative path "k"`,
		`paths/a.go:26: os.Mkdir with the relative path "l"`,
		`paths/a.go:27: os.MkdirAll with the relative path "m"`,
		`paths/a.go:28: os.Open with the relative path "n"`,
		`paths/a.go:29: os.OpenFile with the relative path "o"`,
		`paths/a.go:30: os.OpenInRoot with the relative path "p"`,
		`paths/a.go:31: os.OpenRoot with the relative path "r"`,
		`paths/a.go:32: os.ReadDir with the relative path "s"`,
		"paths/a.go:33: os.ReadFile with the relative path `t/u`",
		`paths/a.go:34: os.Readlink with the relative path "v"`,
		`paths/a.go:35: os.Remove with the relative path "w"`,
		`paths/a.go:36: os.RemoveAll with the relative path "x"`,
		`paths/a.go:37: os.Rename with the relative path "y"`,
		`paths/a.go:38: os.Rename with the relative path "z"`,
		`paths/a.go:39: os.Stat with the relative path ".."`,
		`paths/a.go:40: os.Symlink with the relative path "aa"`,
		`paths/a.go:41: os.Truncate with the relative path "bb"`,
		`paths/a.go:42: os.WriteFile with the relative path "cc"`,
		`paths/a.go:43: path/filepath.EvalSymlinks with the relative path "dd"`,
		`paths/a.go:44: path/filepath.Glob with the relative path "*.ee"`,
		`paths/a.go:45: path/filepath.Walk with the relative path "ff"`,
		`paths/a.go:46: path/filepath.WalkDir with the relative path "gg"`,
	}
	slices.Sort(want)
	if !slices.Equal(uses, want) || files != 9 {
		t.Errorf("read %d files, uses:\n%s\nwant:\n%s", files, strings.Join(uses, "\n"), strings.Join(want, "\n"))
	}
}
