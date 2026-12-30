package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/testutil"
)

// decode reads a document into its published type, and fails on an unknown
// field, on a null, and on a missing field that the type does not mark optional.
func decode(t *testing.T, document string, into any) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(document))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatalf("%v:\n%s", err, document)
	}
	// What is written again from the type has the same fields only when none of
	// the required ones was missing.
	var sent, again any
	encoded, err := json.Marshal(into)
	if err != nil {
		t.Fatal(err)
	}
	for content, v := range map[string]*any{document: &sent, string(encoded): &again} {
		if err := json.Unmarshal([]byte(content), v); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(sent, again) {
		t.Errorf("the document lacks a field:\n%s\nhas the fields of\n%s", document, encoded)
	}
}

// broken is a scope with a plan whose record has a bad row.
func broken(t *testing.T) string {
	t.Helper()
	root, _, _ := overview(t)
	put(t, root+"/plans/017-bad.md", front("9", "priority: P0")+"# Bad\n\n"+steps(" ")+
		"## Record\n\n```ratchet-record\nnot a row\n```\n")
	return root
}

func TestTheJSONHoldsTheTextsPlansInTheTextsOrder(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-13/1")

	gate := tree(t, map[string]string{"a.md": gated(t), "b.md": front("2") + "# B\n\n" + steps("/")})
	for root, args := range map[string][]string{broken(t): {"list"}, gate: {"list", "--dir", "."}} {
		for _, extra := range [][]string{nil, {"--all"}} {
			args := append(slices.Clone(args), extra...)
			var overview api.Overview
			decode(t, holds(t, root, nil, append(args, "--json")...), &overview)
			text := holds(t, root, nil, args...)
			_, plans, found := strings.Cut(text[strings.Index(text, "in progress"):], "\n\n")
			if !found {
				t.Fatalf("no plans in:\n%s", text)
			}
			var inText, inJSON []string
			for line := range strings.Lines(plans) {
				if fields := strings.Fields(line); len(fields) > 1 && strings.HasSuffix(fields[1], ".md") {
					inText = append(inText, fields[1])
				} else if len(fields) > 1 && strings.HasSuffix(fields[0], ".md") {
					inText = append(inText, fields[0])
				}
			}
			for _, p := range overview.Plans {
				inJSON = append(inJSON, p.Path)
				if (p.Error == nil) == (p.PlanFacts == nil) {
					t.Errorf("%s holds an error and facts, or neither", p.Path)
				}
			}
			if !slices.Equal(inText, inJSON) || len(inJSON) == 0 {
				t.Errorf("the text has %q and the JSON %q", inText, inJSON)
			}
		}
	}
}

func TestAnUnreadablePlanIsReportedInItsPlace(t *testing.T) {
	t.Parallel()

	root := broken(t)
	holds(t, root, []string{"7 open", "(no group)\n  017-bad.md  cannot be read: line 16: "}, "list")
	holds(t, root, []string{`{"path":"017-bad.md","error":{"code":"unreadable-plan",`, `"path":"plans/017-bad.md","line":16}}`}, "list", "--json")
}

func TestEveryViewsJSONIsItsPublishedType(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-6/8")

	content := gated(t)
	root := tree(t, map[string]string{
		"w/ratchet.json": `{"version": 1, "workspace": {"plans": ["plans"], "repos": {"app": "../app"}}}`,
		"w/plans/a.md":   content,
		"w/plans/b.md":   front("2", "depends_on: [p-11111111, p-00000000]") + "# B\n\n" + steps("/"),
		"app/":           "",
	})
	var overview api.Overview
	decode(t, holds(t, root+"/w", nil, "list", "--json"), &overview)
	var log api.Log
	decode(t, holds(t, root+"/w", nil, "log", "a", "--json"), &log)
	for _, name := range []string{"a", "b"} {
		var detail api.Detail
		decode(t, holds(t, root+"/w", nil, "list", name, "--json"), &detail)
		if detail.Workspace != root+"/w/ratchet.json" {
			t.Errorf("got the workspace %q", detail.Workspace)
		}
		if name == "a" && (len(detail.Steps) != 4 || detail.Steps[0].Gates[0].NotReusable == "" || detail.Steps[3].Acks == nil) {
			t.Errorf("got %+v", detail.Steps)
		}
	}
}

// The documents are compared byte for byte, so that renaming a field that
// Ratchet computes with changes no output (STA-13). api is below every package
// that computes, so it cannot name one of their types.
func TestTheJSONOfAViewIsFixed(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "STA-13/2")

	root := tree(t, map[string]string{"plans/a.md": gated(t), "plans/b.md": front("2", "depends_on: [p-11111111]") + "# B\n\n" + steps("/")})
	for file, args := range map[string][]string{
		"overview.json": {"list"}, "detail.json": {"list", "a"}, "log.json": {"log", "a"},
	} {
		want, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		got := holds(t, root, nil, append(args, "--dir", "plans", "--json")...)
		// Indenting changes no byte that is not white space, so the order of
		// the keys is compared too.
		var indented bytes.Buffer
		if err := json.Indent(&indented, []byte(got), "", "  "); err != nil {
			t.Fatal(err)
		}
		if indented.String() != string(want) {
			t.Errorf("%s is:\n%s", file, indented.String())
		}
	}
}
