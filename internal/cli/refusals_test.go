package cli

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/plan"
)

// The table uses the codes from commands that can be exercised in a session.
// Run and settings lock races use their own fixtures so that they can control
// the other process between the two reads of the file.
func TestSessionRefusalsAndTheirFixes(t *testing.T) {
	t.Parallel()
	plain := front("1") + "# Plan\n\n" + steps(" ", " ")
	todo := todoID(t, plain, "Todo 1")
	later := todoID(t, plain, "Todo 2")
	step := stepID(t, plain, "Step 1")
	done := strings.Replace(plain, "[ ]", "[x]", 1)
	block := strings.Replace(plain, "- [ ] Todo 1", "```ratchet\nunknown: 1\n```\n\n- [x] Todo 1", 1)
	ack := strings.Replace(plain, "- [ ] Todo 1", "```ratchet\nacks: [checked]\n```\n\n- [x] Todo 1", 1)

	type refusalCase struct {
		code    api.Code
		content string
		files   map[string]string
		args    string
		fixes   []string
		// finds is the exit code of the fix that reports findings.
		finds bool
	}
	cases := []refusalCase{
		{
			code:  api.CodeUnknownID,
			args:  "start t-123456",
			fixes: []string{"ratchet list a.md --dir ."},
		},
		{
			code:  api.CodeWrongKind,
			args:  "skip " + step + " -m why",
			fixes: []string{"ratchet list a.md --dir ."},
		},
		{
			code:  api.CodeAmbiguous,
			files: map[string]string{"a/shared.md": plain, "b/shared.md": strings.Replace(plain, "p-11111111", "p-22222222", 1)},
			args:  "list shared",
			fixes: []string{"ratchet list --dir ."},
		},
		{
			code:  api.CodeNoMatch,
			args:  "list nowhere",
			fixes: []string{"ratchet list --dir ."},
		},
		{
			code:  api.CodeNotAPlan,
			files: map[string]string{"notes.md": "# Notes\n"},
			args:  "list notes.md",
			fixes: []string{"ratchet plan init notes.md --dir ."},
		},
		{
			code:  api.CodeOutOfOrder,
			args:  "start " + later,
			fixes: []string{"ratchet list a.md --dir ."},
		},
		{
			code:    api.CodeWaiting,
			content: strings.Replace(plain, "plan: p-11111111", "plan: p-11111111\ndepends_on: [p-22222222]", 1),
			files:   map[string]string{"b.md": plain1("2")},
			args:    "start " + todo,
			fixes:   []string{"ratchet list a.md --dir ."},
		},
		{
			code:    api.CodeTodoFinished,
			content: done,
			args:    "start " + todo,
			fixes:   []string{"ratchet reset " + todo + " --dir ."},
		},
		{
			code:  api.CodeTodoNotStarted,
			args:  "done " + todo,
			fixes: []string{"ratchet start " + todo + " --dir ."},
		},
		{
			code:    api.CodeStepAlone,
			content: strings.Replace(plain, "[ ]", "[/]", 1),
			args:    "done " + step + " " + todo,
			fixes:   []string{"ratchet done " + todo + " --dir .", "ratchet done " + step + " --dir ."},
		},
		{
			code: api.CodeNotReopenable,
			args: "plan append reopen " + step + " -m why",
		},
		{
			code:  api.CodeDuplicatePlanID,
			files: map[string]string{"b.md": plain},
			args:  "list a.md",
			fixes: []string{"ratchet check a.md --dir ."},
			finds: true,
		},
		{
			code:    api.CodeSkipDone,
			content: done,
			args:    "skip " + todo + " -m why",
			fixes:   []string{"ratchet reset " + todo + " --dir .", "ratchet skip " + todo + " -m <reason> --dir ."},
		},
		{
			code:  api.CodeOpenTodos,
			args:  "done " + step,
			fixes: []string{"ratchet start " + step + " --dir ."},
		},
		{
			code:    api.CodeUnknownMark,
			content: strings.Replace(done, "- [x] Todo 1", "- [x] Todo 1\n- [?] Mistyped", 1),
			args:    "done " + step,
			fixes:   []string{"ratchet check a.md --dir ."},
			finds:   true,
		},
		{
			code:    api.CodeUnreadableBlock,
			content: block,
			args:    "done " + step,
			fixes:   []string{"ratchet check a.md --dir ."},
			finds:   true,
		},
		{
			code:  api.CodeGateOnTodo,
			args:  "gate " + todo,
			fixes: []string{"ratchet gate " + step + " --dir ."},
		},
		{
			code:    api.CodePlanHasFindings,
			content: strings.Replace(plain, "[ ]", "[-]", 1),
			args:    "plan append ready a.md",
			fixes:   []string{"ratchet check a.md --dir ."},
			finds:   true,
		},
		{
			code:    api.CodeAckTooEarly,
			content: ack,
			args:    "plan append ack " + step + " checked",
			fixes:   []string{"ratchet done " + step + " --dir ."},
		},
		{
			code:    api.CodeUndeclaredAck,
			content: ack,
			args:    "plan append ack " + step + " wrong",
		},
		{
			code: api.CodeNoSuchPath,
			args: "plan init missing/a.md",
		},
		{
			code: api.CodeHasID,
			args: "plan init a.md",
		},
		{
			code:    api.CodeParked,
			content: recorded(t, plain, plan.Row{Event: plan.EventPark, By: plan.RoleUser, Reason: "later"}),
			args:    "start " + todo,
			fixes:   []string{"ratchet plan append unpark a.md --dir ."},
		},
		{
			code:    api.CodeStepClosed,
			content: recorded(t, done, closed("Step 1")),
			args:    "reset " + todo,
			fixes:   []string{"ratchet plan append reopen " + step + " -m <reason> --dir ."},
		},
		{
			code:    api.CodeUnreadablePlan,
			content: strings.Replace(plain, "ratchet: 1", "ratchet: 2", 1),
			args:    "list a.md",
			fixes:   []string{"ratchet check a.md --dir ."},
			finds:   true,
		},
		{
			code:  api.CodeBadSettings,
			files: map[string]string{"ratchet.json": `{"version":1,"workspace":{"plains":["."]}}`},
			args:  "list",
		},
		{
			code:  api.CodeNoScope,
			args:  "list",
			fixes: []string{"ratchet workspace init"},
		},

		{
			code:  api.CodeUsage,
			args:  "invent",
			fixes: []string{"ratchet --help"},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			t.Parallel()
			content := tc.content
			if content == "" {
				content = plain
			}
			root := tree(t, tc.files)
			put(t, root+"/a.md", content)
			args := append(strings.Fields(tc.args), "--dir", ".")
			if tc.code == api.CodeUsage || tc.code == api.CodeNoScope || tc.code == api.CodeBadSettings {
				args = strings.Fields(tc.args)
			}
			refusal := refusalOf(t, command(root, append(slices.Clone(args), "--json")...), tc.code)
			if tc.code == api.CodeBadSettings {
				tc.fixes = []string{"ratchet check " + root + "/ratchet.json"}
				tc.finds = true
			}
			if !slices.Equal(refusal.Fix, tc.fixes) {
				t.Fatalf("fixes %q, want %q", refusal.Fix, tc.fixes)
			}
			text := command(root, args...)
			for _, fix := range refusal.Fix {
				if !strings.Contains(text.stderr, "fix: "+fix+"\n") {
					t.Fatalf("%q does not appear in the refusal: %+v", fix, text)
				}
				got := command(root, printedArgs(t, strings.ReplaceAll(fix, "<reason>", "why"))...)
				if tc.finds {
					if got.code != 1 || got.stdout == "" {
						t.Fatalf("the check should give findings: %+v", got)
					}
				} else {
					succeeded(t, got)
				}
			}
		})
	}
}

func TestRefusalCodesAreDocumented(t *testing.T) {
	t.Parallel()
	docs := readFile(t, "../../docs/agent-contract.md")
	_, table, found := strings.Cut(docs, "### AGC-10.")
	if !found {
		t.Fatal("missing refusal table")
	}
	table, _, _ = strings.Cut(table, "### AGC-11.")
	rows := regexp.MustCompile("(?m)^\\|[^|]+\\| `([a-z-]+)` \\|").FindAllStringSubmatch(table, -1)
	if len(rows) == 0 {
		t.Fatal("refusal table is empty")
	}
	var names []string
	for _, row := range rows {
		names = append(names, row[1])
	}
	codes := regexp.MustCompile(`(?m)^\s*Code\w+ Code = "([a-z-]+)"$`).FindAllStringSubmatch(readFile(t, "../../api/refusal.go"), -1)
	if len(codes) == 0 {
		t.Fatal("no refusal codes found")
	}
	for _, code := range codes {
		if !slices.Contains(names, code[1]) {
			t.Errorf("refusal %q is not in AGC-10", code[1])
		}
	}
}

func TestGateRefusalsGiveWorkingCommands(t *testing.T) {
	t.Parallel()
	body := front("1", "repos: [app]", "gates: [true]") + "# Plan\n\n" + steps("x")
	root := tree(t, map[string]string{"a.md": body})
	step := stepID(t, body, "Step 1")
	refusal := refusalOf(t, command(root, "done", step, "--plan", "a.md", "--json"), api.CodeUnmappedRepo)
	want := []string{"ratchet workspace init", "ratchet workspace map app <dir>"}
	if !slices.Equal(refusal.Fix, want) {
		t.Fatalf("%+v", refusal)
	}
	for _, fix := range refusal.Fix {
		succeeded(t, command(root, printedArgs(t, strings.ReplaceAll(fix, "<dir>", "."))...))
	}
	succeeded(t, gateCommand(root, "done", step, "--plan", "a.md"))

	g := newHooked(t, "false")
	got := gateCommand(g.root, "gate", g.step, "--json")
	refusal = refusalOf(t, got, api.CodeGateFailed)
	if len(refusal.Fix) != 1 || refusal.Fix[0] != "ratchet gate "+g.step {
		t.Fatalf("%+v", refusal)
	}
	put(t, g.root+"/hook", "true\n")
	succeeded(t, gateCommand(g.root, printedArgs(t, refusal.Fix[0])...))
}

func TestFixesAfterAnEditDuringTheGate(t *testing.T) {
	t.Parallel()
	g := newHooked(t, "cp ../next.md ../plans/a.md")
	put(t, g.root+"/next.md", strings.Replace(g.content, "## Stream", "## Retitled", 1))
	refusal := refusalOf(t, gateCommand(g.root, "gate", g.step, "--json"), api.CodeIDChanged)
	if !slices.Equal(refusal.Fix, []string{"ratchet list a.md"}) {
		t.Fatalf("%+v", refusal)
	}
	succeeded(t, command(g.root, printedArgs(t, refusal.Fix[0])...))

	g = started(t, "cp ../next.md ../plans/a.md")
	put(t, g.root+"/next.md", strings.Replace(readFile(t, g.plan), "- [/] Stream the rows", "- [/] Stream the rows\n- [ ] Inspect the output", 1))
	refusal = refusalOf(t, gateCommand(g.root, "done", g.step, "--json"), api.CodeGateEdited)
	if !slices.Equal(refusal.Fix, []string{"ratchet done " + g.step}) {
		t.Fatalf("%+v", refusal)
	}
	put(t, g.root+"/hook", "true\n")
	fix := append(printedArgs(t, refusal.Fix[0]), "--json")
	_ = refusalOf(t, gateCommand(g.root, fix...), api.CodeOpenTodos)
}

func TestARefusalWithoutACommandGivesThePath(t *testing.T) {
	t.Parallel()
	root := tree(t, nil) + "/gone"
	refusal := refusalOf(t, command(root, "list", "--json"), api.CodeIO)
	if !strings.Contains(refusal.Message, root) || len(refusal.Fix) != 0 {
		t.Fatalf("%+v", refusal)
	}
}
