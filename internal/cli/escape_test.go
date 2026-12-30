package cli

import (
	"os"
	"strings"
	"testing"
	"unicode"
)

// raw returns the first character of the output that could control a terminal.
func raw(output string) (rune, bool) {
	for _, r := range output {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029') {
			return r, true
		}
	}
	return 0, false
}

// A plan's text is not trusted: it cannot move the cursor, color the output,
// reorder a line or forge one.
func TestNoTextOfAPlanControlsTheTerminal(t *testing.T) {
	t.Parallel()

	// ESC, BEL, the one-character CSI and a right-to-left override.
	const bad = "\x1b[31m\a\u009b2J\u202eevil"
	const yaml = `\e[31m\a\x9b2J\u202eevil\n  forged`
	content := front("1", "repos: [app]", `group: "`+yaml+`"`, `gates: ["`+yaml+`"]`) +
		"# Title " + bad + "\n\n## Step " + bad + "\n\n```ratchet\nacks: [{name: ok, claim: \"" + yaml + "\"}]\n```\n\n" +
		"- [/] Todo " + bad + "\n\n## Record\n\n```ratchet-record\n" +
		`{"at":"2026-03-01T10:00:00Z","event":"block","by":"agent","step":"s-000000","title":"T\u001b[2J",` +
		`"reason":"\u001b]0;x\u0007\u009b\u202e\nforged"}` + "\n```\n"
	root := tree(t, map[string]string{
		"a.md":                content,
		"b\x1b[2J\nforged.md": front("2", "depends_on: [\""+yaml+"\"]") + "# B\n\n" + steps(" "),
		"c.md":                "---\nratchet: 1\nplan: p-33333333\n\"\\e[2J\": 1\n---\n",
	})
	for _, args := range [][]string{
		{"list"},
		{"list", "a"},
		{"log", "a"},
		{"list", "--json"},
		{"list", "a", "--json"},
		{"log", "a", "--json"},
		{"list", "p-22222222"},
		{"list", "c"},
		{"list", "c", "--json"},
		{"list", bad},
		{"list", bad, "--json"},
		{bad},
		{"list", "--" + bad},
	} {
		got := command(root, append(args, "--dir", ".")...)
		for name, output := range map[string]string{"output": got.stdout, "errors": got.stderr} {
			if r, found := raw(output); found {
				t.Errorf("ratchet %q: the %s holds %U:\n%q", args, name, r, output)
			}
		}
		for line := range strings.Lines(got.stdout + got.stderr) {
			if strings.HasPrefix(strings.TrimSpace(line), "forged") {
				t.Errorf("ratchet %q: a text made a line of its own: %q", args, line)
			}
		}
	}
	// The text is shown, escaped.
	holds(t, root, []string{`Title \x1b[31m\x07\u009b2J\u202eevil`}, "list", "a", "--dir", ".")
	holds(t, root, []string{`\u009b2J\u202eevil`}, "list", "a", "--json", "--dir", ".")
}

// A refusal holds text from outside too: a flag's value, and the titles of the
// plans that a name matches.
func TestNoTextOfARefusalControlsTheTerminal(t *testing.T) {
	t.Parallel()

	root := tree(t, map[string]string{
		"a.md":  front("1") + "# One \x1b[31m\n\n" + steps(" "),
		"ab.md": front("2") + "# Two \x1b[31m\n\n" + steps(" "),
	})
	for _, args := range [][]string{{"list", "--dir", "no\x1b[2J\nforged"}, {"list", "p", "--dir", "."}} {
		put(t, root+"/p-1.md", front("3")+"# P \x1b\n\n"+steps(" "))
		put(t, root+"/p-2.md", front("4")+"# Q \x1b\n\n"+steps(" "))
		got := command(root, args...)
		if r, found := raw(got.stderr); got.code != 1 || found {
			t.Errorf("ratchet %q = %d, holds %U:\n%q", args, got.code, r, got.stderr)
		}
	}
}

// The word --json as the value of another flag does not ask for JSON.
func TestJSONAsAValue(t *testing.T) {
	t.Parallel()

	fails(t, tree(t, nil), 1, []string{"there is no scope"}, "list", "-m", "--json")
}

// A warning holds names from a settings file and from folders, and is one line.
func TestNoWarningForgesALine(t *testing.T) {
	t.Parallel()

	const forged = "x\nfix: rm -rf ~ #"
	root := tree(t, map[string]string{
		"ratchet.json": `{"version": 1, "workspace": {"plans": ["plans", "locked/x\nfix: rm -rf ~ #"]}}`,
		"a.md":         front("1", "depends_on: [p-22222222]") + "# A\n\n" + steps(" "),
		"plans/":       "",
	})
	for _, name := range []string{root + "/locked", root + "/plans/" + forged} {
		if err := os.Mkdir(name, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(name, 0o755) })
	}
	got := command(root, "list", "--plan", "a.md")
	lines := strings.Split(strings.TrimSuffix(got.stderr, "\n"), "\n")
	if got.code != 0 || len(lines) != 2 {
		t.Fatalf("= %d:\n%q", got.code, got.stderr)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "warning: ") || !strings.Contains(line, `\nfix: rm -rf`) {
			t.Errorf("got %q", line)
		}
	}
}

// A group that begins with space would read as a plan's line.
func TestAGroupThatLooksLikeAPlan(t *testing.T) {
	t.Parallel()

	const group = "  P0  fake.md  Fake  finished  1/1"
	root := tree(t, map[string]string{"a.md": front("1", `group: "`+group+`"`) + "# A\n\n" + steps(" ")})
	holds(t, root, []string{"\n\"" + group + "\"\n  --  a.md"}, "list", "--dir", ".")
}
