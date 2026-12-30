package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/plan"
	"github.com/noonat/ratchet/status"
)

// tree writes each file under a new folder, by its path with slashes, and
// returns the folder.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	// On macOS the temporary folder is reached through a link.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		put(t, root+"/"+name, content)
	}
	return root
}

// put writes a file, and a folder for a path that ends with a slash.
func put(t *testing.T, path, content string) {
	t.Helper()
	folder := filepath.Dir(path)
	if strings.HasSuffix(path, "/") {
		folder = path
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(path, "/") {
		return
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ran is what a command printed and returned.
type ran struct {
	code   int
	stdout string
	stderr string
}

// command runs one command from dir.
func command(dir string, args ...string) ran {
	var stdout, stderr strings.Builder
	code := Run(Process{Args: args, Stdout: &stdout, Stderr: &stderr, Dir: dir})
	return ran{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// prints fails unless the command succeeds and prints exactly want, with
// nothing on standard error.
func prints(t *testing.T, dir, want string, args ...string) {
	t.Helper()
	got := command(dir, args...)

	if got.code != 0 || got.stderr != "" || withoutHint(got.stdout) != want {
		t.Errorf("ratchet %s = %d\nstderr %q\nstdout:\n%s\nwant:\n%s",
			strings.Join(args, " "), got.code, got.stderr, got.stdout, want)
	}
}

// fails fails unless the command exits with the code, prints nothing on
// standard output and holds each string on standard error.
func fails(t *testing.T, dir string, code int, holds []string, args ...string) {
	t.Helper()
	got := command(dir, args...)
	if got.code != code || got.stdout != "" {
		t.Errorf("ratchet %s = %d, want %d\nstdout %q\nstderr %q",
			strings.Join(args, " "), got.code, code, got.stdout, got.stderr)
	}
	for _, s := range holds {
		if !strings.Contains(got.stderr, s) {
			t.Errorf("ratchet %s: standard error does not hold %q:\n%s", strings.Join(args, " "), s, got.stderr)
		}
	}
}

// holds fails unless the command succeeds and its output holds each string.
func holds(t *testing.T, dir string, parts []string, args ...string) string {
	t.Helper()
	got := command(dir, args...)
	if got.code != 0 {
		t.Errorf("ratchet %s = %d\n%s", strings.Join(args, " "), got.code, got.stderr)
	}
	for _, s := range parts {
		if !strings.Contains(got.stdout, s) {
			t.Errorf("ratchet %s: the output does not hold %q:\n%s", strings.Join(args, " "), s, got.stdout)
		}
	}
	return got.stdout
}

// link makes a link to the target at the path.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// planID returns a plan ID made of the digit.
func planID(digit string) string { return "p-" + strings.Repeat(digit, 8) }

// front is the front matter of a plan whose ID repeats the digit.
func front(digit string, lines ...string) string {
	return "---\nratchet: 1\nplan: " + planID(digit) + "\n" + strings.Join(append(lines, ""), "\n") + "---\n\n"
}

// steps is a body with a step for each mark, holding one todo with that mark.
func steps(marks ...string) string {
	var b strings.Builder
	for i, mark := range marks {
		n := strconv.Itoa(i + 1)
		b.WriteString("## Step " + n + "\n\n- [" + mark + "] Todo " + n + "\n\n")
	}
	return b.String()
}

// stepID returns the ID of the step with the title.
func stepID(t *testing.T, content, title string) string {
	t.Helper()
	for _, s := range plan.Parse([]byte(content)).Steps() {
		if s.Title == title {
			return s.ID
		}
	}
	t.Fatalf("no step %q", title)
	return ""
}

// todoID returns the ID of the todo with the text.
func todoID(t *testing.T, content, text string) string {
	t.Helper()
	for _, s := range plan.Parse([]byte(content)).Steps() {
		for _, todo := range s.Todos {
			if todo.Text == text {
				return todo.ID
			}
		}
	}
	t.Fatalf("no todo %q", text)
	return ""
}

// at is the time of the nth row of a fixture's record.
func at(n int) time.Time { return time.Date(2026, 3, 1, 10, n, 0, 0, time.UTC) }

// recorded returns the content with a record of the rows. A row's Step is the
// title of its step, and is written as that step's ID, unless it starts with
// "s-", as that of a step that the plan no longer has. A row with no time gets
// the one of its place, and one with no role is Ratchet's.
func recorded(t *testing.T, content string, rows ...plan.Row) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(content + "## Record\n\n```ratchet-record\n")
	for i, row := range rows {
		if row.At.IsZero() {
			row.At = at(i)
		}
		if row.By == "" {
			row.By = plan.RoleRatchet
		}
		if row.Step != "" && !strings.HasPrefix(row.Step, "s-") {
			row.Title, row.Step = row.Step, stepID(t, content, row.Step)
		}
		line, err := row.Encode()
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("```\n")
	return b.String()
}

// closed is the row that closes a step with no gate.
func closed(step string) plan.Row {
	return plan.Row{Event: plan.EventClose, Step: step, Relied: []plan.Relied{}, Trees: map[string]*string{}, Acks: []string{}}
}

// ready is the row that marks a plan ready as it is now.
func ready(t *testing.T, content string) plan.Row {
	t.Helper()
	hashes, err := status.Hash(plan.Parse([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	return plan.Row{Event: plan.EventReady, By: plan.RoleUser, Contract: hashes.Contract, Text: hashes.Text}
}

// withoutHint returns the command body for fixtures that test its layout.
// The workflow tests check and execute the final hints separately.
func withoutHint(output string) string {
	if before, after, found := strings.Cut(output, "\nnext: "); found && strings.Count(after, "\n") == 1 {
		return before + "\n"
	}
	return output
}
