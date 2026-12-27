package conventions_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

const (
	conventionsDir = "internal/conventions"
	reportDir      = "internal/conventions/cmd/report"
	acceptDir      = "internal/conventions/cmd/accept"
	// lowestLayers names the highest layer that testutil may import.
	lowestLayers = "internal/git"
)

// layers is what ENG-18 says in docs/engineering.md.
type layers struct {
	// table holds the packages in the table.
	table []string
	// rank holds each layered package's layer, 0 for the top one.
	rank map[string]int
	// repeated holds the packages the list names more than once.
	repeated []string
}

// readLayers reads the table and the numbered list of layers.
func readLayers(t *testing.T, tree string) layers {
	t.Helper()
	section := requirement(t, tree, "ENG-18")
	l := layers{table: tableNames(section), rank: map[string]int{}}
	rank := 0
	for line := range strings.Lines(section) {
		names, numbered := strings.CutPrefix(line, fmt.Sprintf("%d. ", rank+1))
		switch {
		case numbered:
			rank++
		// An indented line continues the item above it.
		case rank > 0 && strings.HasPrefix(line, " "):
			names = line
		case rank > 0:
			return l
		default:
			continue
		}
		for _, name := range codeNames(names) {
			if name == "main" {
				name = "."
			}
			if _, ok := l.rank[name]; ok {
				l.repeated = append(l.repeated, name)
				continue
			}
			l.rank[name] = rank - 1
		}
	}
	return l
}

// layerFaults checks the tree's imports against ENG-18, and returns the faults
// and the number of imports of the module's own packages.
func layerFaults(t *testing.T, tree string) (faults []string, imports int) {
	t.Helper()
	l := readLayers(t, tree)
	unlayered := []string{testutilDir}
	for _, name := range l.repeated {
		faults = append(faults, name+" is in the list of layers more than once")
	}
	for _, name := range l.table {
		if _, ok := l.rank[name]; !ok && !slices.Contains(unlayered, name) {
			faults = append(faults, name+" is in the table and in no layer")
		}
	}
	for name := range l.rank {
		if name != "." && !slices.Contains(l.table, name) {
			faults = append(faults, name+" is in a layer and not in the table")
		}
	}

	files := goFiles(t, tree)
	for _, f := range files {
		if f.dir != "." && !slices.Contains(l.table, f.dir) {
			faults = append(faults, f.name+": "+f.dir+" is not in the table")
		}
		if f.dir == conventionsDir && !f.test {
			faults = append(faults, f.name+": "+f.dir+" holds only test files")
		}
		for spec, imported := range f.imports() {
			target, ok := moduleDir(imported)
			if !ok {
				continue
			}
			imports++
			if fault := l.fault(f, target); fault != "" {
				faults = append(faults, f.at(spec)+": "+fault)
			}
		}
	}
	slices.Sort(faults)
	return slices.Compact(faults), imports
}

// fault returns what is wrong with a file importing the target, if anything.
func (l layers) fault(f goFile, target string) string {
	from, fromRanked := l.rank[f.dir]
	to, toRanked := l.rank[target]
	switch {
	// An external test package imports the package it tests.
	case target == f.dir && f.test:
		return ""
	case target == testutilDir:
		if f.test {
			return ""
		}
		return "only a test file may import " + testutilDir
	case f.dir == testutilDir:
		if lowest, ok := l.rank[lowestLayers]; ok && toRanked && to >= lowest {
			return ""
		}
		return testutilDir + " may import only the layers of " + lowestLayers + " and below"
	case !fromRanked:
		return ""
	case !toRanked:
		return target + " is in no layer, so nothing may import it"
	case to <= from:
		return f.dir + " may not import " + target + ", which is not in a lower layer"
	}
	return ""
}

func TestImportsGoDownTheLayers(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-18/1")

	faults, imports := layerFaults(t, root)
	for _, fault := range faults {
		t.Error(fault)
	}
	// The floors fail a walk, a table or a list that gave nothing (ENG-10).
	l := readLayers(t, root)
	if imports < 10 || len(l.table) < 24 || len(l.rank) < 23 || l.rank["."] != 0 || l.rank[errorsPackage] < 14 || l.rank[lowestLayers] < 12 {
		t.Errorf("%d imports, table %v, layers %v", imports, l.table, l.rank)
	}
}

func TestLayerFaultsAreFound(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-18/1")

	const doc = "# Engineering\n\n### ENG-18. Layers\n\n| Package | Holds |\n| --- | --- |\n" +
		"| `top` | `not/a/package` |\n| `left`, `right` | x |\n| `internal/git` | x |\n| `internal/errors` | x |\n" +
		"| `internal/testutil`, `internal/conventions`, `internal/conventions/cmd/report` | x |\n| `unplaced` | x |\n\n" +
		"From the top, the layers are:\n\n1. `main`, `internal/conventions` and\n   `internal/conventions/cmd/report`\n" +
		"2. `top`\n3. `left` and `right`\n4. `internal/git`\n5. `internal/errors`\n6. `ghost` and `left`\n\n" +
		"7. `not/a/layer`, after the list.\n"
	imports := func(dirs ...string) string {
		content := "package p\n\n"
		for _, dir := range dirs {
			content += "import _ \"" + strings.TrimSuffix(modulePath+"/"+dir, "/") + "\"\n"
		}
		return content
	}
	tree := t.TempDir()
	for name, content := range map[string]string{
		"docs/engineering.md":                  doc,
		"main.go":                              imports("top"),
		"main_test.go":                         imports("internal/testutil", "internal/errors"),
		"top/a.go":                             imports("left", "internal/errors") + "import _ \"fmt\"\n",
		"left/a_test.go":                       imports("left", "internal/testutil"),
		"left/up_test.go":                      imports("top"),
		"left/side.go":                         imports("right"),
		"left/self.go":                         imports("left"),
		"right/up_plan9.go":                    imports("top"),
		"right/live.go":                        "//go:build live\n\n" + imports("top"),
		"right/test.go":                        imports("internal/testutil"),
		"internal/errors/e.go":                 imports("left"),
		"internal/errors/e_test.go":            imports("internal/errors", "internal/testutil"),
		"internal/testutil/ok.go":              imports("internal/errors", "internal/git"),
		"internal/testutil/bad.go":             imports("left"),
		"internal/conventions/c_test.go":       imports("top", "internal/testutil"),
		"internal/conventions/c.go":            "package c\n",
		"internal/conventions/cmd/report/r.go": imports("internal/errors", "left"),
		"top/conv.go":                          imports("internal/conventions", "internal/conventions/cmd/report", "unplaced"),
		"nowhere/a.go":                         "package p\n",
		"testdata/a.go":                        imports("top"),
	} {
		write(t, tree, name, content)
	}

	faults, _ := layerFaults(t, tree)
	const higherSuffix = ", which is not in a lower layer"
	want := []string{
		"ghost is in a layer and not in the table",
		"internal/conventions/c.go: internal/conventions holds only test files",
		"internal/errors/e.go:3: internal/errors may not import left" + higherSuffix,
		"internal/testutil/bad.go:3: internal/testutil may import only the layers of internal/git and below",
		"left is in the list of layers more than once",
		"left/self.go:3: left may not import left" + higherSuffix,
		"left/side.go:3: left may not import right" + higherSuffix,
		"left/up_test.go:3: left may not import top" + higherSuffix,
		"nowhere/a.go: nowhere is not in the table",
		"right/live.go:5: right may not import top" + higherSuffix,
		"right/test.go:3: only a test file may import internal/testutil",
		"right/up_plan9.go:3: right may not import top" + higherSuffix,
		"top/conv.go:3: top may not import internal/conventions" + higherSuffix,
		"top/conv.go:4: top may not import internal/conventions/cmd/report" + higherSuffix,
		"top/conv.go:5: unplaced is in no layer, so nothing may import it",
		"unplaced is in the table and in no layer",
	}
	if !slices.Equal(faults, want) {
		t.Errorf("faults:\n%s\nwant:\n%s", strings.Join(faults, "\n"), strings.Join(want, "\n"))
	}
}
