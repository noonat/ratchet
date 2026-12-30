package plan

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/markdown"
)

// Edit is a change to the lines of a plan (FMT-12). It is made by the functions
// of this package and applied to content with Apply. The zero Edit changes
// nothing.
type Edit struct {
	changes []changeFunc
}

// Apply returns the content with the edit made. It finds its targets in the
// content it is given, does not modify that content, and returns the same
// result for the same content, so a write can call it under its lock and again
// if the file changed (CON-3). The result is parsed and compared with the
// content, and an edit that would change more than its targets is refused. An
// edit of nothing returns the content.
func (e Edit) Apply(content []byte) ([]byte, error) {
	return run(content, e.changes)
}

// Compose returns an edit that makes all of the edits, so that the changes of
// one command are one write (CON-4). When one is refused, the whole is. With no
// edits, it changes nothing.
//
// All of them read one parse of the content, and their replacements are applied
// together and the result checked once, so that the time the write holds its
// lock does not grow with a parse for every edit. An edit sees the marks of the
// ones before it in the list, as it would if they were made in turn. It does not
// see the rest:
//   - two that ask the priority or the version for different values return an
//     error, as do two that add the keys
//   - an edit after AddPlanKeys that needs the keys, such as SetPriority or a
//     row, is refused, because the content it reads is no plan yet. A command
//     that makes a file a plan and sets more in it applies AddPlanKeys and then
//     the rest to its result, both inside the one function it gives the write.
func Compose(edits ...Edit) Edit {
	var all []changeFunc
	for _, e := range edits {
		all = append(all, e.changes...)
	}
	return Edit{changes: all}
}

// changeFunc reads the plan of the content and returns what to replace in it.
type changeFunc func(p *Plan, content []byte) (result, error)

// edit returns the Edit of one change.
func edit(one changeFunc) Edit {
	return Edit{changes: []changeFunc{one}}
}

// run makes the changes to the content that one parse of it was read from, and
// parses and checks the result once.
func run(content []byte, list []changeFunc) ([]byte, error) {
	before := Parse(content)
	var all result
	for i, one := range list {
		made, err := one(before, content)
		if err == nil {
			err = all.add(made)
		}
		// The changes after this one read its marks.
		for id, state := range made.states {
			if before.marked == nil {
				before.marked = map[string]State{}
			}
			before.marked[id] = state
		}
		if err != nil {
			// A refusal names its target. Any other error is told apart by the
			// edit's place in the list.
			var refusal *api.Refusal
			if len(list) > 1 && !errors.As(err, &refusal) {
				err = errors.WithMessage(err, fmt.Sprintf("edit %d of %d", i+1, len(list)))
			}
			return nil, err
		}
	}
	// The rows of all the edits are one piece of text at the record's end.
	record, written := before.appendRows(content, all.pending)
	all.replaced, all.rows = append(all.replaced, record...), written
	var err error
	if all.content, all.replaced, err = apply(content, all.replaced); err != nil {
		return nil, err
	}
	if bytes.Equal(all.content, content) {
		return content, nil
	}
	if err := before.check(content, all); err != nil {
		return nil, err
	}
	return all.content, nil
}

// add puts the result of one change with those of the changes before it, and
// refuses one that asks for another value than an earlier one did.
func (all *result) add(made result) error {
	for id, state := range made.states {
		if all.states == nil {
			all.states = map[string]State{}
		}
		all.states[id] = state
	}
	switch {
	case made.priority != nil && all.priority != nil && *made.priority != *all.priority:
		return twiceError("the priority")
	case made.version != 0 && all.version != 0 && made.version != all.version:
		return twiceError("the format version")
	case made.document && all.document:
		return errors.New("the keys are added twice by one command")
	}
	if made.priority != nil {
		all.priority = made.priority
	}
	if made.document {
		all.document, all.id = true, made.id
	}
	if made.version != 0 {
		all.version = made.version
	}
	all.keys = append(all.keys, made.keys...)
	for _, r := range made.replaced {
		// A later change of the same bytes, such as of a mark, is the one that
		// stays.
		i := slices.IndexFunc(all.replaced, func(a span) bool { return a.start == r.start && a.end == r.end && r.end > r.start })
		if i < 0 {
			all.replaced = append(all.replaced, r)
		} else {
			all.replaced[i] = r
		}
	}
	all.pending = append(all.pending, made.pending...)
	return nil
}

// twiceError is the error of two edits of one command that ask one thing for two
// values. No command can ask that, so it is a fault of the caller and no
// Refusal.
func twiceError(what string) error {
	return errors.New(what + " is changed twice by one command, in two ways")
}

// apply returns the content with each range replaced, and the ranges in their
// order. Two that are the same, which two edits that add one line make, are one.
func apply(content []byte, replaced []span) ([]byte, []span, error) {
	slices.SortStableFunc(replaced, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.end, b.end))
	})
	replaced = slices.Compact(replaced)
	var out []byte
	from := 0
	for _, r := range replaced {
		if r.start < from {
			return nil, nil, editByHandError("two changes of one command would write the same place")
		}
		out = append(append(out, content[from:r.start]...), r.text...)
		from = r.end
	}
	return append(out, content[from:]...), replaced, nil
}

// StartTodo marks an open todo in progress.
func StartTodo(id string) Edit {
	return markTodo(id, transition{verb: "started", to: StateInProgress, mark: '/', from: []State{StateOpen}})
}

// FinishTodo marks a todo in progress done.
func FinishTodo(id string) Edit {
	return markTodo(id, transition{verb: "finished", to: StateDone, mark: 'x', from: []State{StateInProgress}})
}

// ResetTodo marks a todo open.
func ResetTodo(id string) Edit {
	return markTodo(id, transition{verb: "reset", to: StateOpen, mark: ' ', from: []State{StateInProgress, StateDone, StateSkipped}})
}

// SkipTodo marks a todo skipped and appends the skip row, with the reason
// (FMT-7). A todo already skipped keeps its mark and gets another row.
func SkipTodo(id, reason string, at time.Time, by Role, via string) Edit {
	skip := transition{verb: "skipped", to: StateSkipped, mark: '-', from: []State{StateOpen, StateInProgress}}
	return edit(func(p *Plan, content []byte) (result, error) {
		step, todo, err := p.todo(id)
		if err != nil {
			return result{}, err
		}
		made, err := skip.apply(todo)
		if err != nil {
			return result{}, err
		}
		row := Row{
			At: at, Event: EventSkip, By: by, Via: via, Step: step.ID, Title: step.Title,
			Todo: todo.ID, Text: todo.Text, Reason: reason,
		}
		made.states = map[string]State{id: StateSkipped}
		made.pending, err = encodeRows([]Row{row})
		return made, err
	})
}

// AppendRows adds rows to the end of the record, and creates the record in a
// plan that has none (FMT-11). Times are cut to whole seconds. A row of a step
// that is not in the plan is refused.
func AppendRows(rows ...Row) Edit {
	rows = cloneRows(rows)
	return edit(func(p *Plan, content []byte) (result, error) {
		for _, row := range rows {
			if row.Event.OfStep() {
				if err := p.step(row.Step); err != nil {
					return result{}, err
				}
			}
		}
		if err := p.editable(); err != nil {
			return result{}, err
		}
		pending, err := encodeRows(rows)
		return result{pending: pending}, err
	})
}

// cloneRows copies the rows with all that they refer to, so that what a caller
// changes after making an edit is not written.
func cloneRows(rows []Row) []Row {
	prints := func(from map[string]*string) map[string]*string {
		found := maps.Clone(from)
		for repo, print := range found {
			if print != nil {
				found[repo] = new(*print)
			}
		}
		return found
	}
	found := slices.Clone(rows)
	for i := range found {
		row := &found[i]
		row.Trees, row.Before, row.After = prints(row.Trees), prints(row.Before), prints(row.After)
		if row.Exit != nil {
			row.Exit = new(*row.Exit)
		}
		row.Relied, row.Acks = slices.Clone(row.Relied), slices.Clone(row.Acks)
		row.Steps, row.Plans = slices.Clone(row.Steps), slices.Clone(row.Plans)
	}
	return found
}

// AddPlanKeys adds the "ratchet" and "plan" keys that make a file a plan, or
// the "plan" key alone where "ratchet" is there (ID-1). It refuses a file with
// a "plan" key, and one that would not be a readable plan with the keys.
func AddPlanKeys(id string) Edit {
	return edit(func(p *Plan, content []byte) (result, error) {
		if !IsID(id) {
			return result{}, errors.New(fmt.Sprintf("%q is not a plan ID", id))
		}
		out, err := p.addKeys(content, id)
		out.keys, out.id, out.document = []string{"ratchet", "plan"}, id, true
		return out, err
	})
}

// RaiseVersion raises the "ratchet" key to a newer format version, in the write
// that first uses that version's form (FMT-13). A plan at that version or a
// later one is left as it is, and a version that this Ratchet does not read is
// refused.
func RaiseVersion(to int) Edit {
	return raiseVersion(to, version)
}

func raiseVersion(to, supported int) Edit {
	return edit(func(p *Plan, content []byte) (result, error) {
		if to > supported {
			return result{}, errors.New(fmt.Sprintf("this ratchet does not read format version %d, so it does not write it", to))
		}
		if err := p.editable(); err != nil {
			return result{}, err
		}
		if p.Version >= to {
			return result{}, nil
		}
		key, err := p.frontKey("ratchet")
		if err != nil {
			return result{}, err
		}
		out, err := replaceValue(content, key, strconv.Itoa(p.Version), strconv.Itoa(to))
		out.keys, out.version = []string{"ratchet"}, to
		return out, err
	})
}

// SetPriority sets the plan's priority, or with "" removes it (ORD-17). It
// changes a plan whose body has an error, and refuses one whose front matter
// has one.
func SetPriority(level Priority) Edit {
	return edit(func(p *Plan, content []byte) (result, error) {
		switch {
		case level != "" && !slices.Contains(priorities, level):
			return result{}, errors.New(fmt.Sprintf("%q is not a priority", level))
		case !p.IsPlan:
			return result{}, notAPlanError()
		case p.frontBroken:
			return result{}, unreadablePlanError(p.Errors)
		case p.Priority == level:
			// Another edit of the same command must not ask for another level.
			return result{priority: &level}, nil
		}
		out, err := p.setPriority(content, level)
		out.keys, out.priority = []string{"priority"}, &level
		return out, err
	})
}

// span is a range of the content that an edit replaces, with what it puts
// there.
type span struct {
	start int
	end   int
	text  string
}

// splice returns a result that puts text in place of the bytes from start to
// end.
func splice(start, end int, text string) result {
	return result{replaced: []span{{start: start, end: end, text: text}}}
}

// result is what an edit made, and how its plan is meant to differ from the
// one it was given.
type result struct {
	content []byte
	// replaced names the ranges of the content given that the edit replaced, in
	// order. Every byte outside them is in the result as it was.
	replaced []span
	// states are the new states of todos, by ID.
	states map[string]State
	// rows are the rows added.
	rows []Row
	// pending are the rows that a change asks for, which are written once all
	// changes are known.
	pending []encodedRow
	// keys are the front matter's keys that the edit changes.
	keys []string
	// id, version and priority are the new values of those keys, when set.
	id       string
	version  int
	priority *Priority
	// document is set for the edit that makes a file a plan, whose steps and
	// todos are not read before it.
	document bool
}

func notAPlanError() error {
	return &api.Refusal{Code: api.CodeNotAPlan, Message: "the file is not a plan"}
}

// unreadablePlanError refuses a change to a plan with errors (FMT-10).
func unreadablePlanError(problems []Problem) error {
	return &api.Refusal{
		Code:    api.CodeUnreadablePlan,
		Message: fmt.Sprintf("the plan cannot be read: line %d: %s", problems[0].Line, problems[0].Message),
		Line:    problems[0].Line,
	}
}

// ofNewID is the part of a message that holds an ID of a step or a todo, which
// for keys that are not written is computed from a plan ID that no file has.
var ofNewID = regexp.MustCompile(`both have the ID [st]-[0-9a-f]+`)

// unreadableWithKeysError refuses keys that would not give a readable plan. The
// lines of the problems are those of the file as it is.
func unreadableWithKeysError(problems []Problem) error {
	message := ofNewID.ReplaceAllLiteralString(problems[0].Message, "both would get the same ID")
	return &api.Refusal{
		Code:    api.CodeUnreadablePlan,
		Message: fmt.Sprintf("the file would not be a readable plan with the ratchet and plan keys: line %d: %s", problems[0].Line, message),
		Line:    problems[0].Line,
	}
}

// changedItemError refuses a target that is not as the command that asked for the change
// found it (CON-3).
func changedItemError(id, title, why string) error {
	return &api.Refusal{
		Code:    api.CodeIDChanged,
		Message: id + " " + why,
		Items:   []api.Item{{ID: id, Title: title}},
	}
}

// editable refuses a file that is not a plan that can be read.
func (p *Plan) editable() error {
	switch {
	case !p.IsPlan:
		return notAPlanError()
	case len(p.Errors) > 0:
		return unreadablePlanError(p.Errors)
	}
	return nil
}

const (
	missingItemMessage   = "is not in the plan any more; its text may have been edited, which changes its ID"
	ambiguousItemMessage = "now names more than one item in the plan"
)

// todo finds the todo with the ID, and its step. Two items with one ID make a
// plan unreadable, and that is said of the ID that was asked for.
func (p *Plan) todo(id string) (Section, Todo, error) {
	var step Section
	var found []Todo
	for _, s := range p.Steps() {
		for _, todo := range s.Todos {
			if todo.ID == id && id != "" {
				step, found = s, append(found, todo)
			}
		}
	}
	if len(found) > 1 {
		return step, Todo{}, changedItemError(id, found[0].Text, ambiguousItemMessage)
	}
	if err := p.editable(); err != nil {
		return step, Todo{}, err
	}
	if len(found) == 0 {
		return step, Todo{}, changedItemError(id, "", missingItemMessage)
	}
	todo := found[0]
	if state, ok := p.marked[id]; ok {
		todo.State = state
	}
	return step, todo, nil
}

// step checks that one step has the ID.
func (p *Plan) step(id string) error {
	var titles []string
	for _, s := range p.Steps() {
		if s.ID == id && id != "" {
			titles = append(titles, s.Title)
		}
	}
	if len(titles) > 1 {
		return changedItemError(id, titles[0], ambiguousItemMessage)
	}
	if err := p.editable(); err != nil {
		return err
	}
	if len(titles) == 0 {
		return changedItemError(id, "", missingItemMessage)
	}
	return nil
}

// transition is one command's change of a todo's mark (FMT-8).
type transition struct {
	// verb is what a refusal says cannot be done.
	verb string
	to   State
	mark byte
	// from are the states that the mark is written over. A todo in the state
	// to, and not among them, is left as it is, and any other is refused.
	from []State
}

var stateNames = map[State]string{
	StateOpen: "open", StateInProgress: "in progress", StateDone: "done", StateSkipped: "skipped",
}

// apply returns the change of the todo's mark, which is one byte.
func (t transition) apply(todo Todo) (result, error) {
	switch {
	case slices.Contains(t.from, todo.State):
		return splice(todo.Mark, todo.Mark+1, string(t.mark)), nil
	case todo.State == t.to:
		return result{}, nil
	}
	return result{}, changedItemError(todo.ID, todo.Text, fmt.Sprintf("is %s, so it cannot be %s", stateNames[todo.State], t.verb))
}

func markTodo(id string, t transition) Edit {
	return edit(func(p *Plan, content []byte) (result, error) {
		_, todo, err := p.todo(id)
		if err != nil {
			return result{}, err
		}
		out, err := t.apply(todo)
		out.states = map[string]State{id: t.to}
		return out, err
	})
}

// line is one line of a file, by its offsets: its text is from start to end,
// and next is the start of the line after it.
type line struct {
	start int
	end   int
	next  int
}

// lines splits content where the parser does: at a line feed, at a carriage
// return, and at the two together.
func lines(content []byte) []line {
	var found []line
	for start := 0; start < len(content); {
		end := bytes.IndexAny(content[start:], "\r\n")
		if end < 0 {
			return append(found, line{start: start, end: len(content), next: len(content)})
		}
		end += start
		next := end + 1
		if bytes.HasPrefix(content[end:], []byte("\r\n")) {
			next++
		}
		found = append(found, line{start: start, end: end, next: next})
		start = next
	}
	return found
}

// lineEnding returns the ending of the file's first line, which every line that
// an edit adds has (FMT-12).
func lineEnding(content []byte) string {
	all := lines(content)
	if len(all) == 0 || all[0].end == all[0].next {
		return "\n"
	}
	return string(content[all[0].end:all[0].next])
}

// endingAt returns the ending of a line that an edit puts at the offset, which
// is the file's (FMT-12) unless that would join a byte beside it: a CR and a LF
// that meet are one ending.
func endingAt(content []byte, at int) string {
	ending := lineEnding(content)
	if ending == "\r" && at < len(content) && content[at] == '\n' {
		return "\r\n"
	}
	return ending
}

// encodedRow is a row as it is written, with its line of the record without the
// ending.
type encodedRow struct {
	row  Row
	line string
}

// encodeRows returns the rows as they are written. The change that asks for them
// calls it, so that a row that cannot be written is that edit's error.
func encodeRows(rows []Row) ([]encodedRow, error) {
	var found []encodedRow
	for _, row := range rows {
		// The encoder refuses a time that the line would not give back.
		row.At = row.At.UTC().Truncate(time.Second)
		row.Relied = slices.Clone(row.Relied)
		for i := range row.Relied {
			row.Relied[i].At = row.Relied[i].At.UTC().Truncate(time.Second)
		}
		line, err := row.Encode()
		if err != nil {
			return nil, errors.WithMessage(err, "writing a row")
		}
		found = append(found, encodedRow{row: row, line: line})
	}
	return found, nil
}

// appendRows returns what adds the rows to the record of the content, which is
// the plan's, and the rows as they are written.
func (p *Plan) appendRows(content []byte, rows []encodedRow) ([]span, []Row) {
	if len(rows) == 0 {
		return nil, nil
	}
	ending := lineEnding(content)
	var text strings.Builder
	var written []Row
	for _, r := range rows {
		text.WriteString(r.line + ending)
		written = append(written, r.row)
	}

	if p.record != nil {
		all := lines(content)
		end := all[p.doc.Line(p.record.End)-1].start
		start := end
		// The first row takes the place of the blank lines of a record with no
		// row (FMT-11).
		if !slices.ContainsFunc(p.record.Lines, func(l markdown.TextLine) bool { return strings.TrimSpace(l.Text) != "" }) {
			start = all[p.record.Line-1].next
		}
		return splice(start, end, text.String()).replaced, written
	}
	return p.createRecord(content, ending, text.String()).replaced, written
}

// createRecord adds the record to the end of the content, under its heading if
// that is there with nothing below it.
func (p *Plan) createRecord(content []byte, ending, rows string) result {
	out := bytes.Clone(content)
	all := lines(out)
	if last := all[len(all)-1]; last.end == last.next {
		out = append(out, ending...)
		all = lines(out)
	}
	if last := all[len(all)-1]; len(bytes.TrimSpace(out[last.start:last.end])) > 0 {
		// A LF after a CR would end the same line, and leave no blank one.
		if bytes.HasSuffix(out, []byte("\r")) && ending == "\n" {
			out = append(out, '\r')
		} else {
			out = append(out, ending...)
		}
	}
	blocks := p.doc.Blocks
	if len(blocks) == 0 || !isRecordHeading(blocks[len(blocks)-1]) {
		out = append(out, "## Record"+ending+ending...)
	}
	out = append(out, "```"+recordInfo+ending+rows+"```"+ending...)
	return splice(len(content), len(content), string(out[len(content):]))
}

// frontKey is where a key of the front matter is, by the lines of the file.
type frontKey struct {
	name string
	// line and column are where the key is, and the two below its value. A
	// column counts the bytes before it in the line.
	line        int
	column      int
	valueLine   int
	valueColumn int
}

// frontKeyLines returns the keys of front matter that is a mapping.
func (p *Plan) frontKeyLines() []frontKey {
	if p.doc.FrontMatter == nil {
		return nil
	}
	root, problem := markdown.ParseYAML(p.doc.FrontMatter.Content, 2, frontMatter)
	if problem != nil {
		return nil
	}
	var found []frontKey
	for _, key := range root.Keys() {
		found = append(found, frontKey{
			name: key.Name, line: key.Line, column: key.Offset, valueLine: key.Line, valueColumn: key.Offset,
		})
	}
	entries, _ := root.Mapping(names(frontKeys)...)
	for _, entry := range entries {
		for i := range found {
			if found[i].name == entry.Key {
				found[i].valueLine, found[i].valueColumn = entry.Value.Line(), entry.Value.Offset()
			}
		}
	}
	return found
}

func (p *Plan) frontKey(name string) (frontKey, error) {
	keys := p.frontKeyLines()
	i := slices.IndexFunc(keys, func(k frontKey) bool { return k.name == name })
	if i < 0 {
		return frontKey{}, editByHandError("the front matter has no " + strconv.Quote(name) + " line")
	}
	return keys[i], nil
}

// editByHandError refuses a change that cannot be made to lines alone.
func editByHandError(why string) error {
	return &api.Refusal{Code: api.CodeIO, Message: "the file cannot be changed by its lines, so make the change by hand: " + why}
}

// replaceValue replaces the value of a key, and keeps the rest of its line,
// such as quotes and a comment.
func replaceValue(content []byte, key frontKey, old, value string) (result, error) {
	at := lines(content)[key.valueLine-1]
	// The search starts at the value, because an earlier one can hold its text.
	from := min(at.start+key.valueColumn, at.end)
	i := bytes.Index(content[from:at.end], []byte(old))
	if i < 0 {
		return result{}, editByHandError(fmt.Sprintf("the value of %q is not on its line as %s", key.name, old))
	}
	return splice(from+i, from+i+len(old), value), nil
}

// indent returns the blanks at the start of the line.
func indent(content []byte, at line) string {
	text := content[at.start:at.end]
	return string(text[:len(text)-len(bytes.TrimLeft(text, " \t"))])
}

func (p *Plan) setPriority(content []byte, level Priority) (result, error) {
	keys := p.frontKeyLines()
	find := func(name string) int {
		return slices.IndexFunc(keys, func(k frontKey) bool { return k.name == name })
	}
	all := lines(content)
	if i := find("priority"); i >= 0 {
		key := keys[i]
		if level != "" {
			return replaceValue(content, key, string(p.Priority), string(level))
		}
		if key.valueLine != key.line {
			return result{}, editByHandError("the priority is over more than one line")
		}
		start, end := all[key.line-1].start, all[key.line-1].next
		if start > 0 && content[start-1] == '\r' && end < len(content) && content[end] == '\n' {
			return result{}, editByHandError("without the line, the endings around it would be read as one ending")
		}
		return splice(start, end, ""), nil
	}
	i := find("plan")
	if i < 0 {
		return result{}, editByHandError(`the front matter has no "plan" line`)
	}
	after := all[keys[i].valueLine-1]
	added := indent(content, all[keys[i].line-1]) + "priority: " + string(level) + endingAt(content, after.next)
	return splice(after.next, after.next, added), nil
}

func (p *Plan) addKeys(content []byte, id string) (result, error) {
	keys := p.frontKeyLines()
	if p.ScopeID() != "" || slices.ContainsFunc(keys, func(k frontKey) bool { return k.name == "plan" }) {
		refusal := &api.Refusal{Code: api.CodeHasID, Message: "the file has a \"plan\" key already"}
		if id := p.ScopeID(); id != "" {
			refusal.Message += ", with " + id
			refusal.Items = []api.Item{{ID: id}}
		}
		return result{}, refusal
	}
	if err := p.adoptable(content, id); err != nil {
		return result{}, err
	}
	ending := lineEnding(content)
	planLine := "plan: " + id + ending
	all := lines(content)
	if p.doc.FrontMatter == nil {
		start := 0
		if rest, ok := bytes.CutPrefix(content, []byte("\ufeff")); ok {
			start = len(content) - len(rest)
		}
		added := "---" + ending + "ratchet: 1" + ending + planLine + "---" + ending
		// A formatter puts a blank line between front matter and what follows.
		rest := content[start:]
		if len(rest) > 0 && len(bytes.TrimSpace(rest[:lines(rest)[0].end])) > 0 {
			added += ending
		}
		return splice(start, start, added), nil
	}
	if i := slices.IndexFunc(keys, func(k frontKey) bool { return k.name == "ratchet" }); i >= 0 {
		at := all[keys[i].valueLine-1].next
		added := indent(content, all[keys[i].line-1]) + "plan: " + id + endingAt(content, at)
		return splice(at, at, added), nil
	}
	blanks := ""
	if len(keys) > 0 {
		blanks = indent(content, all[keys[0].line-1])
	}
	// Ratchet writes its keys first (FMT-1).
	return splice(all[0].next, all[0].next, blanks+"ratchet: 1"+ending+blanks+planLine), nil
}

// adoptable refuses content that would not be a readable plan with the keys, or
// whose front matter takes no line. What is wrong is said by the lines of the
// content, which the result of the edit would have moved.
func (p *Plan) adoptable(content []byte, id string) error {
	if p.doc.FrontMatter != nil {
		root, broken := markdown.ParseYAML(p.doc.FrontMatter.Content, 2, frontMatter)
		switch {
		case broken != nil:
			return unreadablePlanError([]Problem{{Line: broken.Line, Message: broken.Message}})
		case root.Flow():
			return editByHandError("keys cannot be added to a flow mapping by lines")
		}
	}
	if adopted := asPlan(content, id); len(adopted.Errors) > 0 {
		return unreadableWithKeysError(adopted.Errors)
	}
	return nil
}
