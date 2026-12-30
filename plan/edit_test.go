package plan_test

import (
	"bytes"
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

func worked(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "edit", "worked.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// forms are the ways other programs write one file.
func forms(content string) map[string]string {
	mixed := strings.SplitAfter(content, "\n")
	for i := range mixed {
		if i%3 == 1 {
			mixed[i] = strings.Replace(mixed[i], "\n", "\r\n", 1)
		}
	}
	return map[string]string{
		"lf":               content,
		"crlf":             strings.ReplaceAll(content, "\n", "\r\n"),
		"cr":               strings.ReplaceAll(content, "\n", "\r"),
		"mixed":            strings.Join(mixed, ""),
		"bom":              "\ufeff" + content,
		"no final newline": strings.TrimSuffix(content, "\n"),
		"blank lines last": content + "\n\n",
	}
}

func todos(t *testing.T, content string) []plan.Todo {
	t.Helper()
	p := plan.Parse([]byte(content))
	if len(p.Errors) > 0 {
		t.Fatal(p.Errors)
	}
	var found []plan.Todo
	for _, step := range p.Steps() {
		found = append(found, step.Todos...)
	}
	return found
}

// todo returns the todo whose text starts with start.
func todo(t *testing.T, content, start string) plan.Todo {
	t.Helper()
	all := todos(t, content)
	i := slices.IndexFunc(all, func(todo plan.Todo) bool { return strings.HasPrefix(todo.Text, start) })
	if i < 0 {
		t.Fatalf("no todo starts %q", start)
	}
	return all[i]
}

// apply runs an edit twice on one input, which has to give one result and leave
// the input alone, because a write can make its change again.
func apply(t *testing.T, edit plan.Edit, content string) (string, error) {
	t.Helper()
	input := []byte(content)
	first, err := edit.Apply(input)
	second, again := edit.Apply(input)
	if string(input) != content {
		t.Error("the edit changed its input")
	}
	if !bytes.Equal(first, second) || (err == nil) != (again == nil) {
		t.Errorf("two runs differ: %q, %v and %q, %v", first, err, second, again)
	}
	return string(first), err
}

func applied(t *testing.T, edit plan.Edit, content string) string {
	t.Helper()
	got, err := apply(t, edit, content)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantRefusal(t *testing.T, err error, code api.Code, says ...string) {
	t.Helper()
	var refusal *api.Refusal
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Errorf("error %v, want the code %s", err, code)
		return
	}
	for _, s := range says {
		if !strings.Contains(refusal.Message, s) {
			t.Errorf("message %q does not say %q", refusal.Message, s)
		}
	}
}

// added returns the lines that got holds and content does not, which have to
// be next to each other, with no line of content changed or removed.
func added(t *testing.T, content, got string) []string {
	t.Helper()
	before, after := lines(content), lines(got)
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	n := len(after) - len(before)
	if n < 0 || !slices.Equal(before[start:], after[start+n:]) {
		t.Fatalf("a line was changed or removed:\n%q\nbecame\n%q", content, got)
	}
	return after[start : start+n]
}

// lines splits content after each line ending, of any of the three kinds.
func lines(content string) []string {
	var found []string
	for content != "" {
		end := strings.IndexAny(content, "\r\n")
		if end < 0 {
			return append(found, content)
		}
		if strings.HasPrefix(content[end:], "\r\n") {
			end++
		}
		found, content = append(found, content[:end+1]), content[end+1:]
	}
	return found
}

// marked returns content with one byte changed, which is all that a change of
// a mark may do.
func marked(content string, at int, mark string) string {
	return content[:at] + mark + content[at+1:]
}

var signed = struct {
	at  time.Time
	by  plan.Role
	via string
}{at: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), by: plan.RoleAgent, via: ""}

func skip(id, reason string) plan.Edit {
	return plan.SkipTodo(id, reason, signed.at, signed.by, signed.via)
}

var markEdits = map[string]func(id string) plan.Edit{"start": plan.StartTodo, "done": plan.FinishTodo, "reset": plan.ResetTodo}

func TestEveryTransitionOfATodo(t *testing.T) {
	t.Parallel()

	const refuse = "refuse"
	// The table of FMT-8, by the mark before. An empty cell changes nothing.
	table := map[string]map[string]string{
		"start": {" ": "/", "/": "", "x": refuse, "X": refuse, "-": refuse},
		"done":  {" ": refuse, "/": "x", "x": "", "X": "", "-": refuse},
		"reset": {" ": "", "/": " ", "x": " ", "X": " ", "-": " "},
		"skip":  {" ": "-", "/": "-", "x": refuse, "X": refuse, "-": "-"},
	}
	for command, row := range table {
		for mark, want := range row {
			content := frontPrefix + "## S\n\n- [" + mark + "] a\n"
			item := todo(t, content, "a")
			var edit plan.Edit
			if command == "skip" {
				edit = skip(item.ID, "not needed")
			} else {
				edit = markEdits[command](item.ID)
			}
			got, err := apply(t, edit, content)
			switch want {
			case refuse:
				wantRefusal(t, err, api.CodeIDChanged, item.ID)
			case "":
				if err != nil || got != content {
					t.Errorf("%s of [%s]: %q, %v", command, mark, got, err)
				}
			default:
				if err != nil || !strings.HasPrefix(got, marked(content, item.Mark, want)) || command != "skip" && len(got) != len(content) {
					t.Errorf("%s of [%s]: %q, %v", command, mark, got, err)
				}
			}
		}
	}
}

func TestACapitalXIsDoneAndAFinishWritesASmallOne(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-6/2")

	content := frontPrefix + "## S\n\n- [X] a\n- [/] b\n"
	if state := todo(t, content, "a").State; state != plan.StateDone {
		t.Errorf("[X] is %d", state)
	}
	b := todo(t, content, "b")
	if got := applied(t, plan.FinishTodo(b.ID), content); got != marked(content, b.Mark, "x") {
		t.Errorf("got %q", got)
	}
}

// Every mark edit of every todo, in every form of the file, changes the one
// byte of the mark.
func TestAMarkEditChangesOneByte(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for form, content := range forms(worked(t)) {
		all := todos(t, content)
		changed := 0
		if len(all) != 8 {
			t.Fatalf("%s: %d todos", form, len(all))
		}
		for _, item := range all {
			for command, edit := range markEdits {
				got, err := apply(t, edit(item.ID), content)
				if err != nil {
					continue
				}
				if got != content {
					changed++
				}
				after := todos(t, got)[slices.IndexFunc(all, func(o plan.Todo) bool { return o.ID == item.ID })]
				want := marked(content, item.Mark, got[item.Mark:item.Mark+1])
				if got != want || after.ID != item.ID || after.Mark != item.Mark {
					t.Errorf("%s: %s of %q gave %q", form, command, item.Text, got)
				}
			}
		}
		// The table allows 9 changes of these eight marks: three starts, one
		// finish and five resets.
		if changed != 9 {
			t.Errorf("%s: %d edits changed the file", form, changed)
		}
	}
}

func TestAWrappedTodoKeepsItsLines(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-12/2")

	content := worked(t)
	item := todo(t, content, "Write the query")
	got := applied(t, plan.Compose(plan.StartTodo(item.ID), plan.FinishTodo(item.ID)), content)

	const want = "- [x] Write the query with a filter on the date of the invoice, and page it so\n" +
		"      that a large account does not time out while the rows are read from the\n" +
		"      replica.\n"
	if !strings.Contains(got, want) || got != marked(content, item.Mark, "x") {
		t.Errorf("got %q", got)
	}
}

func TestASkipMarksTheTodoAndAddsItsRow(t *testing.T) {
	t.Parallel()

	for form, content := range forms(worked(t)) {
		item := todo(t, content, "Add the index")
		got := applied(t, skip(item.ID, "not needed"), content)

		rows := added(t, marked(content, item.Mark, "-"), got)
		p := plan.Parse([]byte(got))
		step := p.Steps()[0]
		row := p.Rows[len(p.Rows)-1]
		want := plan.Row{
			Line: row.Line, At: signed.at, Event: plan.EventSkip, By: signed.by, Step: step.ID, Title: step.Title,
			Todo: item.ID, Text: "Add the index", Reason: "not needed",
		}
		line, err := want.Encode()
		if err != nil {
			t.Fatal(err)
		}
		ending := firstEnding(content)
		if !slices.Equal(rows, []string{line + ending}) {
			t.Errorf("%s: added %q, want %q", form, rows, line+ending)
		}
	}
}

func firstEnding(content string) string {
	first := lines(content)[0]
	return first[strings.IndexAny(first, "\r\n"):]
}

// The line a todo was on holds other text by the time of the write.
func TestAWriteFindsATodoThatMoved(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-3/1")
	testutil.Covers(t, "CON-3/4")

	read := frontPrefix + "## S\n\n- [ ] a\n"
	item := todo(t, read, "a")
	now := frontPrefix + "## S\n\n- see [the guide](url) first\n- [ ] a\n"
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte(now), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := (files.Writer{}).Write(context.Background(), path, plan.StartTodo(item.ID).Apply); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const want = frontPrefix + "## S\n\n- see [the guide](url) first\n- [/] a\n"
	if string(got) != want {
		t.Errorf("got %q", got)
	}
}

func TestATargetThatIsGoneIsRefused(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-3/3")

	content := frontPrefix + "## S\n\n- [ ] a\n- [ ] b\n"
	item := todo(t, content, "a")
	gone := strings.Replace(content, "- [ ] a\n", "", 1)
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte(gone), 0o600); err != nil {
		t.Fatal(err)
	}

	err := (files.Writer{}).Write(context.Background(), path, plan.StartTodo(item.ID).Apply)

	wantRefusal(t, err, api.CodeIDChanged, item.ID)
	var refusal *api.Refusal
	if errors.As(err, &refusal) && (len(refusal.Items) != 1 || refusal.Items[0].ID != item.ID) {
		t.Errorf("items %+v", refusal.Items)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != gone {
		t.Errorf("the file holds %q, %v", got, err)
	}

	// Two todos with the ID.
	twice := frontPrefix + "## S\n\n- [ ] a\n- [ ] a\n"
	_, err = apply(t, plan.StartTodo(item.ID), twice)
	wantRefusal(t, err, api.CodeIDChanged, item.ID, "more than one")

	// A row for a step that is gone.
	step := plan.Parse([]byte(content)).Steps()[0]
	row := plan.Row{At: signed.at, Event: plan.EventStart, By: plan.RoleRatchet, Step: step.ID, Title: step.Title}
	_, err = apply(t, plan.AppendRows(row), frontPrefix+"## Other\n\n- [ ] a\n")
	wantRefusal(t, err, api.CodeIDChanged, step.ID)
}

func TestAPlanThatCannotBeReadIsNotEdited(t *testing.T) {
	t.Parallel()

	item := todo(t, frontPrefix+"## S\n\n- [ ] a\n", "a")
	park := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	for name, content := range map[string]string{
		"a bad row":              record(`{"at":"x"}`),
		"an unclosed record":     frontPrefix + "## S\n\n- [ ] a\n\n## Record\n\n```ratchet-record\n",
		"text after the record":  record(park2) + "more\n",
		"a second section after": record(park2) + "## Next\n\n- [ ] b\n",
		"a conflict":             frontPrefix + "## S\n\n<<<<<<< HEAD\n- [ ] a\n",
		"front matter":           "---\nratchet: 1\nplan: p-1234abcd\ncolour: red\n---\n## S\n\n- [ ] a\n",
		"a newer version":        "---\nratchet: 2\nplan: p-1234abcd\n---\n## S\n\n- [ ] a\n",
		"an open comment":        frontPrefix + "## S\n\n- [ ] a\n\n<!--\n",
	} {
		for edit, make := range map[string]plan.Edit{"start": plan.StartTodo(item.ID), "append": plan.AppendRows(park), "skip": skip(item.ID, "r")} {
			got, err := apply(t, make, content)
			if got != "" {
				t.Errorf("%s: %s returned content", name, edit)
			}
			wantRefusal(t, err, api.CodeUnreadablePlan, "line ")
		}
	}
	_, err := apply(t, plan.StartTodo(item.ID), "## S\n\n- [ ] a\n")
	wantRefusal(t, err, api.CodeNotAPlan)
}

const park2 = `{"at":"2026-12-21T09:14:41Z","event":"unpark","by":"user"}`

func TestAppendingARowAddsOneLine(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "FMT-11/2")

	row := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	line, err := row.Encode()
	if err != nil {
		t.Fatal(err)
	}
	indented := frontPrefix + "## S\n\n- [ ] a\n\n## Record\n\n   ~~~~~ratchet-record\n   " + park2 + "\n   ~~~~~\n"
	all := forms(worked(t))
	all["indented tildes"] = indented
	all["longer fence"] = frontPrefix + "## Record\n\n`````ratchet-record\n" + park2 + "\n`````\n"
	all["no step"] = frontPrefix + "## Record\n\n```ratchet-record\n" + park2 + "\n```"
	for form, content := range all {
		got := applied(t, plan.AppendRows(row), content)
		if rows := added(t, content, got); !slices.Equal(rows, []string{line + firstEnding(content)}) {
			t.Errorf("%s: added %q", form, rows)
		}
		before, after := plan.Parse([]byte(content)), plan.Parse([]byte(got))
		if len(after.Errors) > 0 || len(after.Rows) != len(before.Rows)+1 || after.Rows[len(after.Rows)-1].Reason != "r" {
			t.Errorf("%s: rows %+v, errors %v", form, after.Rows, after.Errors)
		}
	}
	// Two rows, in their order.
	other := plan.Row{At: signed.at, Event: plan.EventUnpark, By: plan.RoleUser}
	got := applied(t, plan.AppendRows(row, other), indented)
	if rows := added(t, indented, got); len(rows) != 2 || !strings.Contains(rows[1], "unpark") {
		t.Errorf("added %q", rows)
	}
	if got := applied(t, plan.AppendRows(), indented); got != indented {
		t.Errorf("no row gave %q", got)
	}
}

// The first row takes the place of the blank lines of an empty record, and a
// plan with no record gets one.
func TestTheFirstRow(t *testing.T) {
	t.Parallel()

	row := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	line, err := row.Encode()
	if err != nil {
		t.Fatal(err)
	}
	const step = frontPrefix + "## S\n\n- [ ] a\n"
	const fence = "```ratchet-record\n"
	block := "## Record\n\n" + fence + line + "\n```\n"
	for name, c := range map[string]struct {
		content string
		want    string
	}{
		"no record": {
			content: step,
			want:    step + "\n" + block,
		},
		"a blank line last": {
			content: step + "\n",
			want:    step + "\n" + block,
		},
		"blank lines last": {
			content: step + "\n\n",
			want:    step + "\n\n" + block,
		},
		"no final newline": {
			content: strings.TrimSuffix(step, "\n"),
			want:    step + "\n" + block,
		},
		"crlf": {
			content: crlf(step),
			want:    crlf(step + "\n" + block),
		},
		"cr": {
			content: strings.ReplaceAll(step, "\n", "\r"),
			want:    strings.ReplaceAll(step+"\n"+block, "\n", "\r"),
		},
		"front matter only": {
			content: frontPrefix,
			want:    frontPrefix + "\n" + block,
		},
		"a heading only": {
			content: step + "\n## Record\n",
			want:    step + "\n" + block,
		},
		"a heading and blank": {
			content: step + "\n## Record\n\n",
			want:    step + "\n" + block,
		},
		"an empty fence": {
			content: step + "\n## Record\n\n" + fence + "```\n",
			want:    step + "\n" + block,
		},
		"blank lines in it": {
			content: step + "\n## Record\n\n" + fence + "\n  \n```\n",
			want:    step + "\n" + block,
		},
		"prose under Record": {
			content: step + "\n## Record\n\nNotes.\n",
			want:    step + "\n## Record\n\nNotes.\n\n" + block,
		},
		"a step named so": {
			content: frontPrefix + "## Record\n\n- [ ] a\n",
			want:    frontPrefix + "## Record\n\n- [ ] a\n\n" + block,
		},
		"a list at the end": {
			content: step + "- item\n\n      code\n",
			want:    step + "- item\n\n      code\n\n" + block,
		},
		"a quote at the end": {
			content: step + "\n> said\n",
			want:    step + "\n> said\n\n" + block,
		},
	} {
		if got := applied(t, plan.AppendRows(row), c.content); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, c.want)
		}
	}
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func TestTimesAreCutToSeconds(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 22, 12, 0, 7, 999_000_000, time.FixedZone("", 3600))
	content := frontPrefix + "## S\n\n- [ ] a\n"
	step := plan.Parse([]byte(content)).Steps()[0]
	relied := []plan.Relied{{
		Run:  "make",
		Repo: "r",
		Dir:  ".",
		Step: step.ID,
		At:   at,
	}}
	row := plan.Row{At: at, Event: plan.EventClose, By: plan.RoleRatchet, Step: step.ID, Title: step.Title, Relied: relied}

	got := applied(t, plan.AppendRows(row), content)

	const want = `"at":"2026-12-22T11:00:07Z"`
	if strings.Count(got, want) != 2 {
		t.Errorf("got %q", got)
	}
	if !relied[0].At.Equal(at) {
		t.Error("the edit changed the caller's passes")
	}
}

// Text that a person or a plan supplies cannot end the row's line, the record's
// fence or a line of front matter.
func TestTextStaysInItsRow(t *testing.T) {
	t.Parallel()

	const hostile = "a\n```\n## Next\n\r\n~~~\u2028<!--\x00\t\"}\\ <<<<<<< x\n- [ ] b\n```ratchet-record"
	content := worked(t)
	item := todo(t, content, "Add the index")
	got := applied(t, skip(item.ID, hostile), content)

	if n := len(added(t, marked(content, item.Mark, "-"), got)); n != 1 {
		t.Errorf("%d lines added", n)
	}
	p := plan.Parse([]byte(got))
	if len(p.Errors) > 0 || p.Rows[len(p.Rows)-1].Reason != hostile || len(todos(t, got)) != len(todos(t, content)) {
		t.Errorf("errors %v, rows %+v", p.Errors, p.Rows)
	}

	// A row that would not be read back is refused.
	for name, reason := range map[string]string{"not UTF-8": "a\xff", "empty": ""} {
		if got, err := apply(t, skip(item.ID, reason), content); err == nil || got != "" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

// random returns text of the pieces that could break a line, a fence or a JSON
// string.
func random(r *rand.Rand) string {
	pieces := []string{"a", " ", "é", "😀", "\"", "\\", "\n", "\r", "\t", "`", "```", "~~~", "|", "{", "}", "<", "&", "\u2028", "\x00", "#", "[x]", "-->"}
	var out strings.Builder
	for range 1 + r.IntN(8) {
		out.WriteString(pieces[r.IntN(len(pieces))])
	}
	return out.String()
}

// Each event's row, with random text, and each write of a mark are read back as
// they were written (FMT-13).
func TestWhatIsWrittenIsReadBack(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "FMT-13/1")

	r := rand.New(rand.NewPCG(1, 2))
	content := worked(t)
	step := plan.Parse([]byte(content)).Steps()[0]
	all := todos(t, content)
	for range 60 {
		at := signed.at.Add(time.Duration(r.IntN(1e6)) * time.Second)
		tree, exit, text := random(r), r.IntN(3), random(r)
		trees := map[string]*string{text: &tree, "b": nil}
		relied := []plan.Relied{{
			Run:    random(r),
			Repo:   random(r),
			Dir:    random(r),
			Step:   random(r),
			At:     at,
			Reused: r.IntN(2) == 0,
		}}
		base := func(event plan.Event, by plan.Role) plan.Row {
			return plan.Row{At: at, Event: event, By: by, Via: random(r)}
		}
		of := func(event plan.Event, by plan.Role) plan.Row {
			row := base(event, by)
			row.Step, row.Title = step.ID, random(r)
			return row
		}
		ready, unready := base(plan.EventReady, plan.RoleUser), base(plan.EventUnready, plan.RoleAgent)
		ready.Contract, ready.Text, unready.Reason = random(r), random(r), random(r)
		start := of(plan.EventStart, plan.RoleRatchet)
		start.Trees = trees
		gate := of(plan.EventGate, plan.RoleRatchet)
		gate.Run, gate.Repo, gate.Dir, gate.Exit, gate.Millis, gate.Before, gate.After = random(r), random(r), random(r), &exit, int64(r.IntN(9)), trees, trees
		closed, checked := of(plan.EventClose, plan.RoleRatchet), of(plan.EventChecked, plan.RoleRatchet)
		closed.Relied, closed.Trees, closed.Acks = relied, trees, []string{random(r), random(r)}
		checked.Relied, checked.Trees = relied, trees
		reopen := of(plan.EventReopen, plan.RoleRatchet)
		reopen.Reason, reopen.Run = random(r), random(r)
		ack := of(plan.EventAck, plan.RoleUser)
		ack.Ack, ack.Channel = random(r), plan.ChannelCLI
		block := of(plan.EventBlock, plan.RoleUser)
		block.Reason, block.Kind = random(r), plan.BlockKindImpossible
		unblock := of(plan.EventUnblock, plan.RoleAgent)
		unblock.Note = random(r)
		skipped := of(plan.EventSkip, plan.RoleAgent)
		skipped.Todo, skipped.Text, skipped.Reason = random(r), random(r), random(r)
		ahead := of(plan.EventOutOfOrder, plan.RoleAgent)
		ahead.Todo, ahead.Steps, ahead.Plans = random(r), []string{random(r)}, []string{random(r)}
		park, unpark := base(plan.EventPark, plan.RoleUser), base(plan.EventUnpark, plan.RoleAgent)
		park.Reason, unpark.Note = random(r), random(r)

		rows := []plan.Row{ready, unready, start, gate, closed, checked, reopen, ack, block, unblock, skipped, ahead, park, unpark}
		got := applied(t, plan.AppendRows(rows...), content)
		p := plan.Parse([]byte(got))
		if len(p.Errors) > 0 || len(p.Rows) != len(rows)+2 {
			t.Fatal(p.Errors, len(p.Rows))
		}
		for i, row := range rows {
			read := p.Rows[i+2]
			want, err := row.Encode()
			if err != nil {
				t.Fatal(err)
			}
			have, err := read.Encode()
			if err != nil || have != want || read.Event != row.Event || read.Reason != row.Reason || read.Via != row.Via {
				t.Fatalf("wrote %q, read %q, %v", want, have, err)
			}
		}

		item := all[r.IntN(len(all))]
		for command, state := range map[string]plan.State{
			"start": plan.StateInProgress, "done": plan.StateDone, "reset": plan.StateOpen, "skip": plan.StateSkipped,
		} {
			edit := skip(item.ID, random(r))
			if command != "skip" {
				edit = markEdits[command](item.ID)
			}
			written, err := apply(t, edit, content)
			if err != nil {
				continue
			}
			i := slices.IndexFunc(all, func(o plan.Todo) bool { return o.ID == item.ID })
			// A done todo that is finished again keeps its [X].
			if read := todos(t, written)[i]; read.State != state {
				t.Fatalf("%s of %q reads as %d", command, item.Text, read.State)
			}
		}
	}
}

func TestEditsCompose(t *testing.T) {
	t.Parallel()

	content := worked(t)
	first, second := todo(t, content, "Write the query"), todo(t, content, "after a tab")
	row := plan.Row{At: signed.at, Event: plan.EventPark, By: plan.RoleUser, Reason: "r"}
	edits := plan.Compose(
		plan.StartTodo(first.ID),
		skip(second.ID, "r"),
		plan.AppendRows(row),
		plan.SetPriority(plan.PriorityP0),
	)
	got := applied(t, edits, content)

	p := plan.Parse([]byte(got))
	states := []plan.State{todo(t, got, "Write the query").State, todo(t, got, "after a tab").State}
	if len(p.Errors) > 0 || len(p.Rows) != 4 || p.Priority != plan.PriorityP0 ||
		!slices.Equal(states, []plan.State{plan.StateInProgress, plan.StateSkipped}) {
		t.Errorf("errors %v, %d rows, %s, %v", p.Errors, len(p.Rows), p.Priority, states)
	}

	// One that refuses leaves no result.
	got, err := apply(t, plan.Compose(plan.StartTodo(first.ID), plan.StartTodo("t-000000")), content)
	wantRefusal(t, err, api.CodeIDChanged, "t-000000")
	if got != "" {
		t.Errorf("got %q", got)
	}
}

// A write can run its change long after the edit was made.
func TestAnEditKeepsTheRowsItWasGiven(t *testing.T) {
	t.Parallel()

	rows := []plan.Row{{
		At:     signed.at,
		Event:  plan.EventPark,
		By:     plan.RoleUser,
		Reason: "kept",
	}}
	edit := plan.AppendRows(rows...)
	rows[0].Reason = "changed"

	if got := applied(t, edit, frontPrefix); !strings.Contains(got, `"reason":"kept"`) {
		t.Errorf("got %q", got)
	}
}
