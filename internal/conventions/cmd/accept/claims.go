package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

// evidenceFile lists the criteria that no test proves.
const evidenceFile = "internal/conventions/evidence.txt"

// claim is one testutil.Covers call.
type claim struct {
	criterion string
	// pkg is the import path, and test the test function that holds the call.
	pkg  string
	test string
}

// line is one line of the evidence file.
type line struct {
	open bool
	// text is the reason of an open line, or the date and result.
	text string
}

// project is what the source says about the criteria.
type project struct {
	criteria []string
	claims   []claim
	evidence map[string]line
}

// readProject reads the criteria, the claims and the evidence, and fails on a
// claim or a line that names no criterion of the documents. A criterion that
// nothing claims does not fail here yet, because most are not built.
func readProject(tree string) (project, error) {
	var p project
	var err error
	if p.criteria, err = readCriteria(tree); err != nil {
		return p, err
	}
	var faults []string
	if p.claims, faults, err = readTests(tree); err != nil {
		return p, err
	}
	for _, c := range p.claims {
		if !slices.Contains(p.criteria, c.criterion) {
			faults = append(faults, fmt.Sprintf("%s.%s claims %s, which is not in the documents", c.pkg, c.test, c.criterion))
		}
	}
	var lineFaults []string
	if p.evidence, lineFaults, err = readEvidence(tree, p.criteria); err != nil {
		return p, err
	}
	faults = append(faults, lineFaults...)
	if len(faults) > 0 {
		return p, errors.New(strings.Join(faults, "\n"))
	}
	return p, nil
}

var (
	openLine   = regexp.MustCompile(`^open +(\S.*)$`)
	resultLine = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[ ,].*\S$`)
)

func readEvidence(tree string, criteria []string) (map[string]line, []string, error) {
	content, err := os.ReadFile(filepath.Join(tree, evidenceFile))
	if err != nil {
		return nil, nil, errors.Wrap(err, "reading the evidence")
	}
	lines := map[string]line{}
	var faults []string
	number := 0
	for text := range strings.Lines(string(content)) {
		number++
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		at := fmt.Sprintf("%s:%d: ", evidenceFile, number)
		id, rest, _ := strings.Cut(text, " ")
		_, repeated := lines[id]
		open := openLine.FindStringSubmatch(rest)
		switch {
		case !slices.Contains(criteria, id):
			faults = append(faults, at+id+" is not a criterion of the documents")
		case repeated:
			faults = append(faults, at+id+" has a line already")
		case open != nil:
			lines[id] = line{open: true, text: open[1]}
		case resultLine.MatchString(rest):
			lines[id] = line{text: rest}
		default:
			faults = append(faults, at+id+" needs a date and a result, or open and a reason")
		}
	}
	return lines, faults, nil
}

// programs are what a live test can need (ENG-8).
var programs = []string{"claude", "podman", "ollama", "eyeball"}

// livePrefix begins the name of each live test of a program, such as
// TestLiveClaude, so that LIVE=<program> can select them.
func livePrefix(program string) string {
	return "TestLive" + strings.ToUpper(program[:1]) + program[1:]
}

// livePrograms returns each program to run, with the pattern of its tests, for
// the program named or for all of them when the name is empty.
func livePrograms(name string) (string, error) {
	selected := programs
	if name != "" {
		if !slices.Contains(programs, name) {
			return "", errors.New(fmt.Sprintf("LIVE is one of %s, not %q", strings.Join(programs, ", "), name))
		}
		selected = []string{name}
	}
	var b strings.Builder
	for _, program := range selected {
		b.WriteString(program + ":^" + livePrefix(program) + "\n")
	}
	return b.String(), nil
}

// readTests parses every test file, whatever its build constraints, and returns
// each claim. A fault is a claim that cannot be read from the source, a test
// whose name and build tag disagree about being live, or a test name that one
// folder declares twice.
func readTests(tree string) (claims []claim, faults []string, err error) {
	module, err := modulePath(tree)
	if err != nil {
		return nil, nil, err
	}
	// The results name a test by its import path and function, so the package and
	// its external test package, or two files with different build constraints,
	// must not both declare a name. A skipped test would be read as the one of
	// the same name that passed.
	declared := map[string]string{}
	err = filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return errors.Wrap(err, "walking the module")
		}
		skipped := strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")
		if d.IsDir() {
			if p != tree && (skipped || d.Name() == "testdata" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		// Only tests claim criteria, but the other files of testutil can call
		// Covers by its bare name, so they are read for such a call.
		isTestFile := strings.HasSuffix(p, "_test.go")
		inTestutil := path.Dir(filepath.ToSlash(p)) == path.Join(filepath.ToSlash(tree), "internal/testutil")
		if skipped || !strings.HasSuffix(p, ".go") || !isTestFile && !inTestutil {
			return nil
		}
		name, err := filepath.Rel(tree, p)
		if err != nil {
			return errors.Wrap(err, "walking the module")
		}
		name = filepath.ToSlash(name)
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, p, nil, 0)
		if err != nil {
			return errors.Wrap(err, "parsing a Go file")
		}
		at := func(n ast.Node) string { return name + ":" + strconv.Itoa(set.Position(n.Pos()).Line) + ": " }
		if inTestutil && file.Name.Name == "testutil" {
			faults = append(faults, bareCovers(file, at)...)
		}
		if !isTestFile {
			return nil
		}
		live, err := isLive(p)
		if err != nil {
			return err
		}
		faults = append(faults, liveNameFaults(file, live, at)...)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && isTest(fn) {
				key := path.Dir(name) + " " + fn.Name.Name
				if first, ok := declared[key]; ok {
					faults = append(faults, at(fn)+fn.Name.Name+" is declared in this folder already, at "+first)
					continue
				}
				declared[key] = strings.TrimSuffix(at(fn), ": ")
			}
		}
		found, bad := fileClaims(file, module, at)
		for _, c := range found {
			c.pkg = path.Join(module, path.Dir(name))
			claims = append(claims, c)
		}
		faults = append(faults, bad...)
		return nil
	})
	return claims, faults, err
}

func modulePath(tree string) (string, error) {
	content, err := os.ReadFile(filepath.Join(tree, "go.mod"))
	if err != nil {
		return "", errors.Wrap(err, "reading go.mod")
	}
	for text := range strings.Lines(string(content)) {
		if module, ok := strings.CutPrefix(text, "module "); ok {
			return strings.TrimSpace(module), nil
		}
	}
	return "", errors.New("go.mod has no module line")
}

// isLive reports whether the file is built with the live tag and not without.
func isLive(p string) (bool, error) {
	for _, goos := range []string{"linux", "darwin"} {
		context := build.Default
		context.GOOS, context.BuildTags = goos, nil
		without, err := context.MatchFile(filepath.Dir(p), filepath.Base(p))
		if err != nil {
			return false, errors.Wrap(err, "reading build constraints")
		}
		context.BuildTags = []string{"live"}
		with, err := context.MatchFile(filepath.Dir(p), filepath.Base(p))
		if err != nil {
			return false, errors.Wrap(err, "reading build constraints")
		}
		if with && !without {
			return true, nil
		}
	}
	return false, nil
}

func isTest(fn *ast.FuncDecl) bool {
	return fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain"
}

func liveNameFaults(file *ast.File, live bool, at func(ast.Node) string) []string {
	var faults []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !isTest(fn) {
			continue
		}
		named := slices.ContainsFunc(programs, func(program string) bool {
			return strings.HasPrefix(fn.Name.Name, livePrefix(program))
		})
		switch {
		case live && !named:
			faults = append(faults, at(fn)+fn.Name.Name+" is a live test, so its name starts with TestLive and its program")
		case !live && named:
			faults = append(faults, at(fn)+fn.Name.Name+" is named as a live test, and its file does not need the live tag")
		}
	}
	return faults
}

// fileClaims returns the Covers calls in the file's test functions. A claim is
// read when it is written testutil.Covers, under any name of the import, with a
// string literal. Every other use of Covers is a fault, so that none passes
// unread: a dot import, a value that is not a literal, and Covers taken as a value.
// bareCovers refuses the uses inside package testutil.
func fileClaims(file *ast.File, module string, at func(ast.Node) string) (claims []claim, faults []string) {
	names := map[string]bool{}
	for _, spec := range file.Imports {
		if imported, err := strconv.Unquote(spec.Path.Value); err != nil || imported != module+"/internal/testutil" {
			continue
		}
		switch {
		case spec.Name == nil:
			names["testutil"] = true
		case spec.Name.Name == ".":
			faults = append(faults, at(spec)+"testutil is imported with a dot, which hides its Covers calls")
		default:
			names[spec.Name.Name] = true
		}
	}
	covers := func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Covers" {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && names[x.Name]
	}
	read := map[ast.Node]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !isTest(fn) {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !covers(call.Fun) || len(call.Args) != 2 {
				return true
			}
			literal, ok := call.Args[1].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			// The parser accepts only a valid string literal here.
			id, _ := strconv.Unquote(literal.Value)
			claims = append(claims, claim{criterion: id, test: fn.Name.Name})
			read[call.Fun] = true
			return true
		})
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if n != nil && covers(n) && !read[n] {
			faults = append(faults, at(n)+"Covers is called in a test function, with a string literal")
		}
		return true
	})
	return claims, faults
}

// bareCovers returns a fault for each use of Covers by its bare name in a file
// of package testutil, where no claim is read.
func bareCovers(file *ast.File, at func(ast.Node) string) (faults []string) {
	// The names after a dot are fields and methods of other values, and the name
	// of a declaration is not a use.
	other := map[*ast.Ident]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			other[n.Name] = true
		case *ast.SelectorExpr:
			other[n.Sel] = true
		case *ast.Ident:
			if n.Name == "Covers" && !other[n] {
				faults = append(faults, at(n)+"Covers is claimed from package testutil_test, as testutil.Covers")
			}
		}
		return true
	})
	return faults
}
