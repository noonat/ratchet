package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/noonat/ratchet/internal/errors"
)

// Event is what a row of the record says happened (STA-2).
type Event string

const (
	// EventReady records the current contract and text hashes when a user or agent marks the plan ready.
	EventReady Event = "ready"
	// EventStart captures repository fingerprints when the first todo of a step starts.
	EventStart Event = "start"
	// EventUnready clears the plan's ready state, with an optional reason.
	EventUnready Event = "unready"
	// EventGate records a finished gate run and the fingerprints used to determine whether it passed.
	EventGate Event = "gate"
	// EventClose records the gate passes, repository fingerprints, and acknowledgments that closed a step.
	EventClose Event = "close"
	// EventChecked records passing gates when a missing acknowledgment keeps a step open.
	EventChecked Event = "checked"
	// EventReopen records why a closed step was reopened.
	EventReopen Event = "reopen"
	// EventAck records the name and channel of an acknowledgment for a step.
	EventAck Event = "ack"
	// EventBlock records a reason a step cannot proceed.
	EventBlock Event = "block"
	// EventUnblock clears a step's block, with an optional note.
	EventUnblock Event = "unblock"
	// EventSkip records which todo was skipped and why.
	EventSkip Event = "skip"
	// EventOutOfOrder records the preceding steps or unmet dependencies when a todo starts early.
	EventOutOfOrder Event = "out_of_order"
	// EventPark records why work on the plan was paused.
	EventPark Event = "park"
	// EventUnpark ends a plan's parked state, with an optional note.
	EventUnpark Event = "unpark"
)

// Role is who ran the command that wrote a row (STA-3).
type Role string

const (
	// RoleUser means a person ran the command that wrote the row.
	RoleUser Role = "user"
	// RoleAgent means an agent ran the command that wrote the row.
	RoleAgent Role = "agent"
	// RoleRatchet means Ratchet itself wrote the row as part of an operation.
	RoleRatchet Role = "ratchet"
)

// Ended is why a gate's command did not exit on its own (STA-2).
type Ended string

const (
	// EndedTimedOut means the command exceeded its configured time limit.
	EndedTimedOut Ended = "timed-out"
	// EndedKilled means an external signal terminated the shell leading the command group.
	EndedKilled Ended = "killed"
	// EndedNotStarted means the command could not be started.
	EndedNotStarted Ended = "not-started"
)

// Channel is how an ack was given (STA-2).
type Channel string

const (
	// ChannelCLI means a user ran the acknowledgment command directly.
	ChannelCLI Channel = "cli"
	// ChannelPrompt means an agent ran the command after the user approved a Claude Code permission prompt.
	ChannelPrompt Channel = "prompt"
	// ChannelRelay means an agent relayed an acknowledgment the user gave in conversation.
	ChannelRelay Channel = "relay"
	// ChannelTool means another tool ran the command in response to a user action and is named in Via.
	ChannelTool Channel = "tool"
)

// BlockKind is what a block row says is wrong with a step (STA-2).
type BlockKind string

const (
	// BlockKindImpossible means the executor reported that it could not complete the step.
	BlockKindImpossible BlockKind = "impossible"
	// BlockKindUnnecessary means the executor reported that the step was no longer needed.
	BlockKindUnnecessary BlockKind = "unnecessary"
)

// Row is one row of the record. Each event uses the fields that STA-2 lists for
// it, and the others are zero.
type Row struct {
	// Line is the position in the plan file and is omitted from the JSON row.
	Line int
	// At is when the row was written, or when the gate command ended, in UTC to the second.
	At time.Time
	// Event identifies the event and determines which fields the row uses.
	Event Event
	// By is the role that ran the command that wrote the row.
	By Role
	// Via names the tool that ran the command, when one is recorded.
	Via string
	// Step is the step ID in a step event.
	Step string
	// Title is the step title in a step event.
	Title string
	// Contract is the contract hash in a ready row.
	Contract string
	// Text holds the text hash in a ready row or the todo text in a skip row.
	Text string
	// Trees contains fingerprints by repository, with nil for an unavailable fingerprint.
	Trees map[string]*string
	// Before contains the fingerprints taken before a gate ran, with nil for an unavailable fingerprint.
	Before map[string]*string
	// After contains the fingerprints taken after a gate ran, with nil for an unavailable fingerprint.
	After map[string]*string
	// Run is the gate command associated with the event.
	Run string
	// Repo is the repository where the gate command ran.
	Repo string
	// Dir is the directory where the gate command ran.
	Dir string
	// Exit is the command's exit status, or nil when the command did not exit on its own.
	Exit *int
	// Ended says why the command did not exit on its own.
	Ended Ended
	// Millis is the elapsed time of the gate run in milliseconds.
	Millis int64
	// Relied lists the gate passes used by the close or check.
	Relied []Relied
	// Acks lists the acknowledgment names counted by a close.
	Acks []string
	// Ack names the acknowledgment given in an ack row.
	Ack string
	// Channel is how the acknowledgment was given.
	Channel Channel
	// Reason records the reason for the event.
	Reason string
	// Note holds optional context for the event.
	Note string
	// Todo identifies the todo associated with the event.
	Todo string
	// Kind classifies the issue in a block row.
	Kind BlockKind
	// Steps lists the steps that an out-of-order todo started ahead of.
	Steps []string
	// Plans lists the dependency IDs that were unmet when the todo started.
	Plans []string
}

// Relied is a gate pass that a close relied on.
type Relied struct {
	// Run is the gate command that passed.
	Run string
	// Repo is the repository where the gate command ran.
	Repo string
	// Dir is the directory where the gate command ran.
	Dir string
	// Step is the ID of the step that ran the gate.
	Step string
	// At is the time of the passing gate event.
	At time.Time
	// Reused reports whether the operation used an existing pass without rerunning the command.
	Reused bool
}

// stampLayout is UTC in ISO 8601, to the second.
const stampLayout = "2006-01-02T15:04:05Z"

// member is a field of a JSON object that is read into a T. One table of them
// reads and writes an object, so the two agree (FMT-13).
type member[T any] struct {
	name     string
	optional bool
	read     func(into *T, raw json.RawMessage) error
	// value returns what is written, and nil for an optional field that is left
	// out.
	value func(from *T) any
}

func (m member[T]) omittable() member[T] {
	m = m.filled()
	m.optional = true
	write := m.value
	m.value = func(from *T) any {
		if v := write(from); v != "" {
			return v
		}
		return nil
	}
	return m
}

// decode reads a value of one JSON type. null is not one of any.
func decode[V any](raw json.RawMessage, wanted string) (V, error) {
	var v V
	if string(raw) == "null" {
		return v, errors.New("has to be " + wanted + ", not null")
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, errors.New("has to be " + wanted)
	}
	return v, nil
}

// filled refuses an empty value, of a field that may be left out or that says
// which step or why.
func (m member[T]) filled() member[T] {
	read := m.read
	m.read = func(into *T, raw json.RawMessage) error {
		if string(raw) == `""` {
			return errors.New("is empty")
		}
		return read(into, raw)
	}
	return m
}

// textMember is a field of text. With allowed values, it takes only those.
func textMember[T any, S ~string](name string, at func(*T) *S, allowed ...S) member[T] {
	return member[T]{
		name: name,
		read: func(into *T, raw json.RawMessage) error {
			s, err := decode[string](raw, "text")
			if err == nil && len(allowed) > 0 && !slices.Contains(allowed, S(s)) {
				err = errors.New("has to be one of " + joinText(allowed))
			}
			*at(into) = S(s)
			return err
		},
		// A string, so that omittable can compare it with "".
		value: func(from *T) any { return string(*at(from)) },
	}
}

// joinText lists values of a type of text.
func joinText[S ~string](values []S) string {
	texts := make([]string, len(values))
	for i, v := range values {
		texts[i] = string(v)
	}
	return strings.Join(texts, ", ")
}

func stampMember[T any](name string, at func(*T) *time.Time) member[T] {
	return member[T]{
		name: name,
		read: func(into *T, raw json.RawMessage) error {
			s, err := decode[string](raw, "text")
			if err != nil {
				return err
			}
			// Parse takes a fraction of a second that the layout does not have.
			t, err := time.Parse(stampLayout, s)
			if err != nil || t.Format(stampLayout) != s {
				return errors.New("has to be a UTC time such as 2026-12-21T09:14:40Z")
			}
			*at(into) = t
			return nil
		},
		value: func(from *T) any { return at(from).UTC().Format(stampLayout) },
	}
}

func treesMember(name string, at func(*Row) *map[string]*string) member[Row] {
	const wanted = "a map from each repository to its fingerprint or null"
	return member[Row]{
		name: name,
		read: func(into *Row, raw json.RawMessage) error {
			keys, values, err := object(raw)
			if err != nil {
				return errors.New("has to be " + wanted)
			}
			for _, repo := range keys {
				var tree *string
				if string(values[repo]) != "null" {
					s, err := decode[string](values[repo], wanted)
					if err != nil {
						return err
					}
					tree = &s
				}
				if *at(into) == nil {
					*at(into) = map[string]*string{}
				}
				(*at(into))[repo] = tree
			}
			return nil
		},
		value: func(from *Row) any {
			if *at(from) == nil {
				return map[string]*string{}
			}
			return *at(from)
		},
	}
}

func listMember(name string, at func(*Row) *[]string) member[Row] {
	const wanted = "a list of text"
	return member[Row]{
		name: name,
		read: func(into *Row, raw json.RawMessage) error {
			items, err := decode[[]json.RawMessage](raw, wanted)
			if err != nil {
				return err
			}
			for _, item := range items {
				s, err := decode[string](item, wanted)
				if err != nil {
					return err
				}
				*at(into) = append(*at(into), s)
			}
			return nil
		},
		value: func(from *Row) any { return append([]string{}, *at(from)...) },
	}
}

var reliedMembers = []member[Relied]{
	textMember("run", func(r *Relied) *string { return &r.Run }),
	textMember("repo", func(r *Relied) *string { return &r.Repo }),
	textMember("dir", func(r *Relied) *string { return &r.Dir }),
	textMember("step", func(r *Relied) *string { return &r.Step }),
	stampMember("at", func(r *Relied) *time.Time { return &r.At }),
	{
		name: "reused",
		read: func(into *Relied, raw json.RawMessage) error {
			reused, err := decode[bool](raw, "true or false")
			into.Reused = reused
			return err
		},
		value: func(from *Relied) any { return from.Reused },
	},
}

var (
	fAt    = stampMember("at", func(r *Row) *time.Time { return &r.At })
	fEvent = textMember("event", func(r *Row) *Event { return &r.Event })
	fBy    = textMember("by", func(r *Row) *Role { return &r.By })
	fVia   = textMember("via", func(r *Row) *string { return &r.Via }).omittable()

	fStep   = textMember("step", func(r *Row) *string { return &r.Step }).filled()
	fTitle  = textMember("title", func(r *Row) *string { return &r.Title })
	fRun    = textMember("run", func(r *Row) *string { return &r.Run })
	fText   = textMember("text", func(r *Row) *string { return &r.Text })
	fTodo   = textMember("todo", func(r *Row) *string { return &r.Todo })
	fReason = textMember("reason", func(r *Row) *string { return &r.Reason }).filled()
	fNote   = textMember("note", func(r *Row) *string { return &r.Note }).omittable()

	fBefore = treesMember("before", func(r *Row) *map[string]*string { return &r.Before })
	fAfter  = treesMember("after", func(r *Row) *map[string]*string { return &r.After })
	fTrees  = treesMember("trees", func(r *Row) *map[string]*string { return &r.Trees })
	fAcks   = listMember("acks", func(r *Row) *[]string { return &r.Acks })

	fExit = member[Row]{
		name: "exit",
		read: func(into *Row, raw json.RawMessage) error {
			if string(raw) == "null" {
				return nil
			}
			n, err := decode[int](raw, "a whole number or null")
			into.Exit = &n
			return err
		},
		// A nil pointer is written as null, and is not a field left out.
		value: func(from *Row) any { return from.Exit },
	}
	fMillis = member[Row]{
		name: "ms",
		read: func(into *Row, raw json.RawMessage) error {
			n, err := decode[int64](raw, "a whole number")
			if err == nil && n < 0 {
				err = errors.New("has to be 0 or more")
			}
			into.Millis = n
			return err
		},
		value: func(from *Row) any { return from.Millis },
	}
	fRelied = member[Row]{
		name: "relied",
		read: func(into *Row, raw json.RawMessage) error {
			items, err := decode[[]json.RawMessage](raw, "a list of gate passes")
			if err != nil {
				return err
			}
			for _, item := range items {
				var pass Relied
				if err := readObject(&pass, item, reliedMembers); err != nil {
					return errors.WithMessage(err, "an item")
				}
				into.Relied = append(into.Relied, pass)
			}
			return nil
		},
		value: func(from *Row) any {
			items := []json.RawMessage{}
			for _, pass := range from.Relied {
				items = append(items, writeObject(&pass, reliedMembers))
			}
			return items
		},
	}
)

type eventRule struct {
	by     []Role
	fields []member[Row]
}

// events is the table of STA-2, with each event's fields in the order they are
// written.
var events = func() map[Event]eventRule {
	anyone := []Role{RoleUser, RoleAgent, RoleRatchet}
	people := []Role{RoleUser, RoleAgent}
	tool := []Role{RoleRatchet}
	with := func(by []Role, fields ...member[Row]) eventRule { return eventRule{by: by, fields: fields} }
	stepped := func(by []Role, fields ...member[Row]) eventRule {
		return eventRule{by: by, fields: append([]member[Row]{fStep, fTitle}, fields...)}
	}
	return map[Event]eventRule{
		EventReady: with(people, textMember("contract", func(r *Row) *string { return &r.Contract }), fText),
		EventStart: stepped(tool, fTrees),
		// The reason of an unready row is the one that may be left out.
		EventUnready: with(people, fReason.omittable()),
		EventGate: stepped(
			tool,
			fRun,
			textMember("repo", func(r *Row) *string { return &r.Repo }),
			textMember("dir", func(r *Row) *string { return &r.Dir }),
			fExit,
			textMember("ended", func(r *Row) *Ended { return &r.Ended }, EndedTimedOut, EndedKilled, EndedNotStarted).omittable(),
			fMillis,
			fBefore,
			fAfter,
		),
		EventClose:   stepped(tool, fRelied, fTrees, fAcks),
		EventChecked: stepped(tool, fRelied, fTrees),
		EventReopen:  stepped(anyone, fReason, fRun.omittable()),
		EventAck: stepped(
			people,
			textMember("ack", func(r *Row) *string { return &r.Ack }),
			textMember("channel", func(r *Row) *Channel { return &r.Channel }, ChannelCLI, ChannelPrompt, ChannelRelay, ChannelTool),
		),
		EventBlock: stepped(
			people,
			fReason,
			textMember("kind", func(r *Row) *BlockKind { return &r.Kind }, BlockKindImpossible, BlockKindUnnecessary).omittable(),
		),
		EventUnblock: stepped(people, fNote),
		EventSkip:    stepped(people, fTodo, fText, fReason),
		EventOutOfOrder: stepped(
			people,
			fTodo,
			listMember("steps", func(r *Row) *[]string { return &r.Steps }),
			listMember("plans", func(r *Row) *[]string { return &r.Plans }),
		),
		EventPark:   with(people, fReason),
		EventUnpark: with(people, fNote),
	}
}()

// OfStep reports whether the event's rows have the step fields, "step" and
// "title" (STA-2).
func (e Event) OfStep() bool {
	return slices.ContainsFunc(events[e].fields, func(m member[Row]) bool { return m.name == fStep.name })
}

// members returns the fields of an event's rows, the common ones first.
func (r eventRule) members() []member[Row] {
	return append([]member[Row]{fAt, fEvent, fBy, fVia}, r.fields...)
}

// object splits a JSON object into its keys, in order, and their values. A key
// written twice is refused, because only one of its values would be read.
func object(raw []byte) ([]string, map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	bad := func(err error) ([]string, map[string]json.RawMessage, error) {
		return nil, nil, errors.Wrap(err, "not valid JSON")
	}
	first, err := decoder.Token()
	if err != nil {
		return bad(err)
	}
	if first != json.Delim('{') {
		return nil, nil, errors.New("not a JSON object")
	}
	var keys []string
	values := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return bad(err)
		}
		// The decoder returns only text where a key belongs.
		key := fmt.Sprint(token)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return bad(err)
		}
		if _, found := values[key]; found {
			return nil, nil, errors.New("has the field " + fmt.Sprintf("%q", key) + " twice")
		}
		keys, values[key] = append(keys, key), value
	}
	if _, err := decoder.Token(); err != nil {
		return bad(err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("not one JSON object: there is text after it")
	}
	return keys, values, nil
}

// readObject reads an object that has exactly the members' fields, but for the
// optional ones it leaves out.
func readObject[T any](into *T, raw []byte, members []member[T]) error {
	keys, values, err := object(raw)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if !slices.ContainsFunc(members, func(m member[T]) bool { return m.name == key }) {
			return errors.New(fmt.Sprintf("has an unknown field %q", key))
		}
	}
	for _, m := range members {
		value, found := values[m.name]
		switch {
		case found:
			if err := m.read(into, value); err != nil {
				return errors.WithMessage(err, fmt.Sprintf("%q", m.name))
			}
		case !m.optional:
			return errors.New(fmt.Sprintf("has no %q field", m.name))
		}
	}
	return nil
}

// encodeJSON writes a value on one line, with keys of maps sorted and text as
// it is, but for what JSON has to escape (FMT-12).
func encodeJSON(v any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// The values are text, numbers, booleans and lists and maps of those, none
	// of which the encoder refuses.
	_ = encoder.Encode(v)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

func writeObject[T any](from *T, members []member[T]) []byte {
	var fields [][]byte
	for _, m := range members {
		if v := m.value(from); v != nil || !m.optional {
			fields = append(fields, slices.Concat(encodeJSON(m.name), []byte(":"), encodeJSON(v)))
		}
	}
	return slices.Concat([]byte("{"), bytes.Join(fields, []byte(",")), []byte("}"))
}

// ParseRow reads one line of the record. Its error says what is wrong with the
// row, and the caller says where it is.
func ParseRow(line string) (Row, error) {
	var row Row
	if !utf8.ValidString(line) {
		return row, errors.New("is not valid UTF-8")
	}
	_, values, err := object([]byte(line))
	if err != nil {
		return row, err
	}
	// The decoder reads a lone surrogate as U+FFFD silently.
	if loneSurrogate(line) {
		return row, errors.New(`has a \u escape of half a surrogate pair`)
	}
	// The event says which other fields the row has.
	raw, found := values["event"]
	if !found {
		return row, errors.New(`has no "event" field`)
	}
	name, err := decode[string](raw, "text")
	if err != nil {
		return row, errors.WithMessage(err, `"event"`)
	}
	rule, known := events[Event(name)]
	if !known {
		return row, errors.New(fmt.Sprintf("has an unknown event %q", name))
	}
	if err := readObject(&row, []byte(line), rule.members()); err != nil {
		return Row{}, err
	}
	switch {
	case !slices.Contains(rule.by, row.By):
		return Row{}, errors.New(fmt.Sprintf("a %q row cannot be written by %q", row.Event, row.By))
	case row.Event == EventGate && (row.Exit == nil) == (row.Ended == ""):
		return Row{}, errors.New(`has to have "ended" when "exit" is null, and only then`)
	case row.Channel == ChannelTool && row.Via == "":
		return Row{}, errors.New(`has the "channel" tool, so it needs "via" to name the tool`)
	case row.At.IsZero() || slices.ContainsFunc(row.Relied, func(pass Relied) bool { return pass.At.IsZero() }):
		return Row{}, errors.New("has an \"at\" of zero, which is no time")
	}
	return row, nil
}

// Encode returns the row as a line of the record, without its ending. It
// refuses a row that ParseRow would refuse or would read as another one: a field
// that the event does not have, text that is not UTF-8, or a time with a
// fraction of a second.
func (r Row) Encode() (string, error) {
	rule, known := events[r.Event]
	if !known {
		return "", errors.New(fmt.Sprintf("has an unknown event %q", r.Event))
	}
	line := string(writeObject(&r, rule.members()))
	read, err := ParseRow(line)
	if err != nil {
		return "", errors.WithMessage(err, "the row")
	}
	if !reflect.DeepEqual(read.comparable(), r.comparable()) {
		return "", errors.New("the row would not be read back as it is")
	}
	return line, nil
}

// comparable returns the row with what a line does not say taken out: its line
// number, a time's zone, and whether a list or a map with nothing in it is nil.
func (r Row) comparable() Row {
	r.Line = 0
	r.At = r.At.UTC().Round(0)
	trees := func(m map[string]*string) map[string]*string {
		if len(m) == 0 {
			return nil
		}
		return m
	}
	r.Trees, r.Before, r.After = trees(r.Trees), trees(r.Before), trees(r.After)
	list := func(l []string) []string { return append([]string(nil), l...) }
	r.Acks, r.Steps, r.Plans = list(r.Acks), list(r.Steps), list(r.Plans)
	r.Relied = append([]Relied(nil), r.Relied...)
	for i := range r.Relied {
		r.Relied[i].At = r.Relied[i].At.UTC().Round(0)
	}
	return r
}

// loneSurrogate reports a \u escape of one half of a surrogate pair without the
// other, in a line that is valid JSON, where only a string holds a \.
func loneSurrogate(line string) bool {
	escaped := func(i int) rune {
		if i+6 > len(line) || line[i:i+2] != `\u` {
			return 0
		}
		n, _ := strconv.ParseUint(line[i+2:i+6], 16, 32)
		return rune(n)
	}
	for i := 0; i < len(line); i++ {
		if line[i] != '\\' {
			continue
		}
		first := escaped(i)
		switch {
		case !utf16.IsSurrogate(first):
			i++
		case utf16.DecodeRune(first, escaped(i+6)) == unicode.ReplacementChar:
			return true
		default:
			i += 11
		}
	}
	return false
}
