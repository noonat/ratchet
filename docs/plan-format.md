# The plan file

A plan is one Markdown file. A user writes it by hand, or with an agent, and
reads it anywhere Markdown renders. Ratchet reads it, flips its checkboxes,
and appends to its record. Everything else in the file belongs to whoever
wrote it.

This document defines the file: front matter, steps, todos, the per-step block,
and the record's syntax.

## A complete example

````markdown
---
ratchet: 1
plan: p-7c41e09a
repos: [api, web]
gates:
  - run: make check
    repo: api
priority: P1
---

# Export invoices as CSV

Finance downloads invoices one at a time. This plan adds a CSV export of every
invoice in a date range. Design decisions are in docs/export.md.

## Step 1: Add the export query

```ratchet
gates:
  - run: go test ./invoices/...
    repo: api
files: [api/invoices/export.go, api/invoices/export_test.go]
```

- [x] Add a query returning invoices between two dates, oldest first
- [/] Test an empty range, a single day, and a range across a year end

## Step 2: Add the download button

```ratchet
gates:
  - run: npm test
    repo: web
acks: [tearout-matched]
```

- [ ] Add the button to the invoice list, matching the approved tearout
- [ ] Stream the file so a year of invoices does not load into memory
- [-] Add a progress bar

## Decisions

- 2026-12-21: Dates are compared in UTC. Finance confirmed invoices are dated
  in UTC, so a range never splits a day by time zone.

## Record

```ratchet-record
{"at":"2026-12-20T18:02:11Z","event":"ready","by":"agent","contract":"h1-53b1c34eff2832e9aa8fbe245e8e34087e53716b1be2fbc511580959e9a75922","text":"h1-5d9282899bbe5c74314a5b50dffe9974e78a7b256cc16039ab31ce8f61286e05"}
{"at":"2026-12-21T08:31:05Z","event":"start","by":"ratchet","step":"s-3a9f1c","title":"Step 1: Add the export query","trees":{"api":"606efd4d7b810f97e8769b3bcf3306452e7f9ca1","web":"b4c46292b8b1af1f2bd4b72422e6ee264011c041"}}
{"at":"2026-12-21T08:47:12Z","event":"skip","by":"agent","step":"s-81d2e4","title":"Step 2: Add the download button","todo":"t-49a0b2","text":"Add a progress bar","reason":"The export finishes in under a second"}
```
````

The step and todo IDs in these documents are illustrative. They have the right
form, and are not the hashes ID-3 computes from the text shown.

## The file

### FMT-1. The `ratchet` key marks a file as a plan and names its format version

**Requirement.** A plan file starts with YAML front matter between two `---`
lines on the file's first lines. The front matter holds `ratchet`, the format
version, and `plan`, the plan's ID. This document defines version 1. Ratchet
writes `ratchet` as the first key, and reads it anywhere in the front matter.
A UTF-8 byte order mark at the start of the file is skipped, so a file from an
editor that writes one is still a plan.

A Markdown file without front matter, or whose front matter has no `ratchet`
key, is a document and not a plan. Exception: a file whose front matter holds
any other Ratchet key, or a misspelling of `ratchet`, is treated as a plan with
an error, so an intended plan is never silently left out. A misspelling here is
one edit away, a swap of two neighboring letters counting as one, or differs in
case and separators alone. Two edits, which is
enough for a suggestion (FMT-2), is not enough here: `matches`, `patches` and
`watches` are each two edits from `ratchet`, and an ordinary note can use them.
A plan with a worse misspelling of `ratchet` still has its `plan` key.

Only the top-level keys of the front matter decide this, whatever their values
hold, so a note with a YAML tag or anchor in some value stays a document. In
these cases the keys cannot be read that simply:
- Front matter that is not valid YAML makes the file a plan with an error.
- When the first YAML document parses and a `...` or `---` line inside the
  front matter is followed by more, the keys of the first document decide. In a
  plan the rest is an error.
- When a first line of `---` has no second one, the lines after it, up to the
  first blank line and at most 100 of them, are read as YAML, leaving off any at
  the end that are not. If they hold a key that would make the file a plan, it
  is a plan with an error saying the front matter is not closed. Otherwise the
  `---` is a thematic break and the file is a document.
- When the front matter, closed or not, gives no mapping, a line that starts
  with `ratchet:` or `plan:`, among the first 100, makes the file a plan with an
  error. That covers `ratchet:1`, which YAML reads as text, and a mistake above
  the first key. The same holds for an unclosed front matter of which only the
  lines above a mistake parse. A blank line right after an unclosed `---` leaves
  a document, and so does a first line such as `--- # plan`, which is not a
  `---` line.

The value of `ratchet` is a whole number written in decimal digits without
quotes. `"1"` is an error, as `one` is.

A plan whose version is higher than the running Ratchet supports is listed with
an error naming both versions, and Ratchet refuses to start, finish or close
anything in it. That is the plan's only front matter error, because a newer
format can have keys and values that this one does not know. The version is
raised only by a format change that an older
Ratchet would read wrongly. When Ratchet writes something only a newer version
can read, it raises the file's version in the same write (FMT-13).

**Reason.** The front matter is required because it holds the plan ID (ID-1). A
near miss of another key does not count here, because ordinary keys are close to
some of them: `date` is two edits from `gates`, and `lang` two from `plan`. A
folder of plans also holds READMEs, TODO lists and notes, and some of those
contain checkboxes. If every file with a level-2 heading and a checkbox counted
as a plan, a TODO list would become work. An earlier rule made front matter
optional when a file was named directly and required in a folder scan, so the
same plan worked by name and was missing from the listing.

The `ratchet` key has the tool's name because other tools also read front
matter, and one of them may already use `plan`. It also holds the version, so
one line marks the file and gives its format. With a stated version, Ratchet
does not have to guess the format from the file's shape when it reads an earlier
form (FMT-13), and an older Ratchet can refuse a newer plan instead of
misreading it.

**Acceptance.**
- A file whose front matter holds `ratchet: 1` and `plan: p-1234abcd` is a
  plan.
- A file that has a level-2 heading and a checkbox but no front matter is absent
  from a folder listing and is refused when named directly, with an error saying
  it is not a plan and giving the command that makes it one.
- A file whose front matter has only `title: notes`, or only `date` and `lang`,
  is absent from a listing.
- A file whose front matter has `plan: p-1234abcd` and no `ratchet` key is
  listed with an error saying the `ratchet` key is missing.
- A file whose front matter has `ratchett: 1` is listed with an error
  suggesting `ratchet`.
- A plan with `ratchet: 2`, read by a Ratchet that supports version 1, is
  listed with an error naming both versions, and starting a todo in it is
  refused.
- `ratchet: 0` and `ratchet: one` are each an error naming the line.
- Front matter that does not parse as YAML, in a file whose first line is
  `---`, is listed with the parse error and its line.

**Rejected.**
- **The `plan` key alone as the marker.** `plan` is a common word that another
  tool may use in front matter, and it has no version.
- **A fenced `ratchet` block near the top of the file that holds the plan's
  keys, with no front matter.** The block would use the same syntax as the step
  block (FMT-9). Ratchet would own everything in it, so its closed set of keys
  (FMT-2) could not conflict with keys that another tool writes in front matter,
  such as a notes app's properties or a site generator's title. It was rejected
  because front matter has a fixed position. A folder scan can classify a file
  from its first lines, but to find a block it would have to parse the whole
  file and tell the real block from one inside an example. If plans later share
  files with other tools' front matter, the block becomes the better choice.
- **Claiming a directory or a file extension.** Folders that hold plans also
  hold other Markdown.
- **A version on each row or block.** Ratchet raises the file's version when it
  writes a newer form, so a version on each row would repeat it.

### FMT-2. Front matter accepts only the keys listed here

**Requirement.** These are the only front matter keys:

| Key | Required | Meaning | Defined in |
| --- | --- | --- | --- |
| `ratchet` | yes | The format version | FMT-1 |
| `plan` | yes | The plan's ID | [ids.md](ids.md) |
| `repos` | when any gate, `files` or `reads` exists | Names of the repositories the plan's gates run in and its paths are in | [discovery.md](discovery.md) |
| `gates` | no | Gate commands every step runs | [gates.md](gates.md) |
| `priority` | no | `P0` to `P3` | [ordering.md](ordering.md) |
| `depends_on` | no | Plan IDs this plan waits on | [ordering.md](ordering.md) |
| `group` | no | The line of work the plan belongs to | [ordering.md](ordering.md) |

A key of more than one word joins its words with underscores, as `depends_on`
does. The same holds for keys in the step block (FMT-9) and in `ratchet.json`
(see [discovery.md](discovery.md)). Command names and fence info strings, such
as `verify-proof` and `ratchet-record`, use hyphens, as command-line tools
usually do.

An unknown key is an error that gives the key and its line, and suggests the
nearest known key when the unknown one is a near miss. A near miss, meaning a
key close enough to get a suggestion, equals a known key once case and
separators are ignored, or can be turned into one by at most two edits. A swap
of two neighboring letters is one edit.

Values are checked as strictly as keys, in front matter and in the step block
(FMT-9). Each of these is an error that gives the key and its line:
- a key written twice in one mapping
- a key whose value is missing or `null`
- a value of the wrong type, such as a list where text is expected, or
  `after_landing` set to anything but `true` or `false`
- an empty or all-blank `run`, which the shell would pass while checking
  nothing
- an empty or all-blank `repo`, `dir`, `group`, ack `name` or `claim`, or
  entry of `repos`, `files`, `reads` or `depends_on`. It is not read as a key
  that was left out
- an ack name listed twice in one step, or a name listed twice in `repos`
- a `timeout` that is not a Go duration above zero, such as `90s` or `10m`. A
  bare number is refused, because its unit would be a guess
- a `dir`, or a path in `files` or `reads`, that is absolute or leaves its
  repository through `..`. Ratchet compares the text and reads no disk here
- a YAML tag, anchor or alias, which includes a value that starts with `!`,
  `&` or `*` without quotes. YAML reads `run: ! grep -q x` as the text
  `grep -q x`, so the gate would pass when it should fail
- a second YAML document, after a `---` or `...` line. A YAML decoder reads the
  first one, so any gate after the marker would be left out.

A plan that has a gate, `files` or `reads` anywhere and names no repository has
one error for it, at the first line that needs one. It is an error of the front
matter, which lacks the key (FMT-10).

A `#` after a space starts a YAML comment, and comments are allowed, so quote a
command that holds one: `run: grep -q #x f` without quotes is the command
`grep -q`. Quote a command with a comma in a list written in brackets too:
`gates: [go test -run a,b]` is two gates.

**Reason.** If Ratchet ignored a misspelled key, the gates under it would never
run. In one measured case, the gate key of a plan was misspelled by one letter,
and every step closed as passed with no command run. With a closed set, the
misspelling is an error at its own line.

**Acceptance.**
- `gate:` in front matter is refused with a suggestion of `gates`.
- `Priority:` is refused with a suggestion of `priority`.
- `colour:` is refused with no suggestion.
- A step block with `run: ""`, with `gates:` and no value, with `acks` listed
  twice, or with `after_landing: yes` is an error that gives the key and line.
- Adding a key to the table above is the only way to make a new key valid,
  and the parser's key list and this table are checked against each other by
  a test.

**Rejected.**
- **Ignoring unknown keys for forward compatibility.** A misspelled gate key
  would then fail silently.
- **A free-form `tags` list.** One was tried, and nothing ever filtered, grouped
  or gated on it.
- **A `status` key.** Status is computed from the record
  ([status.md](status.md)).

### FMT-3. A level-1 heading above the steps gives the plan its title

**Requirement.** Ratchet takes the plan's title from the first `#` heading above
the first step. A plan with no such heading is shown by its file name, with a
warning.

**Reason.** Lists and status views show plans by title, which says more than a
file name. A missing title is only a warning because an error would refuse a
working plan over how it is displayed.

**Acceptance.** A plan whose first `#` heading comes after its first step is
listed by file name, with the warning.

### FMT-4. Markdown is parsed as CommonMark, never by matching lines

**Requirement.** The body is parsed with a CommonMark parser. CRLF and lone CR
line endings are read as LF. Setext headings count as headings. Checkboxes in
code blocks, fenced or indented, are not todos. Nested lists are walked, so a
nested checkbox is a todo of the same step.

**Reason.** Plans contain examples of Markdown, including examples of plans. A
parser that matches lines would count the checkboxes in an example as work.
Files from other editors can have other line endings, and must parse the same
way.

**Acceptance.** Each of these has a fixture and a test:
- CRLF endings, and lone CR endings
- a setext level-2 heading opening a step
- a checkbox in a backtick-fenced block, a tilde-fenced block, and an indented
  block, none of which is a todo
- a checkbox nested two levels deep, which is a todo

## Steps and todos

### FMT-5. A step is a level-2 section that contains a todo

**Requirement.** Each level-2 heading opens a section, which runs to the next
level-2 heading, or to the end of the plan. A heading inside a list item or a
block quote opens no section. A section with at least one todo is
a step. A section with none is prose. Prose sections never block a start, never
need closing, and are skipped by every ordering rule. List items before the
first level-2 heading are ignored.

A section whose heading text is exactly `Decisions` is the plan's Decisions
section, and it is never a step. It holds notes written while the plan is
worked: findings, decisions, and changes of plan, each in any form the author
likes. A plan has at most one. A checkbox in it is not a todo, and the check
command reports it, along with a second Decisions section.

**Reason.** Plans mix work with explanation, such as background, testing
approach and notes. If those headings were empty steps, every plan would need
closes that prove nothing.

Agents are asked to keep a plan accurate while they work, so when a decision is
made or a finding changes the approach, they record it in the plan for later
readers. The Decisions section gives those notes a place that both approval
hashes leave out (STA-9), so a note never flags the plan as edited. The heading
is fixed so that Ratchet can find the section without a separate marker. A
checkbox there is reported because no count would include it.

**Acceptance.**
- A plan with sections Background, Step 1, Notes, Step 2 has two steps, in
  that order, and Notes does not prevent starting Step 2 once Step 1 closes.
- A checkbox above the first level-2 heading is not a todo and appears in no
  count.
- A Decisions section with a checkbox is not a step, the checkbox is in no
  count, and the check command reports it at its line.
- A plan with two Decisions sections is reported by the check command at the
  second heading.

### FMT-6. A checkbox at the start of a list item makes it a todo

**Requirement.** A list item, under any list marker, is a todo when its first
block is a paragraph whose text starts with `[` + mark + `]` and then a space or
tab. The marks and states are:

| Mark | State | Closed |
| --- | --- | --- |
| space | open | no |
| `/` | in progress | no |
| `x`, `X` | done | yes |
| `-` | skipped | yes |

Ratchet writes only space, `/`, lowercase `x` and `-`. Text that was meant as a
checkbox and is not one makes the line plain text, and Ratchet warns about it,
naming the line, as `unknown-mark`:

- brackets that hold at most one character once blanks are trimmed, with any
  other mark, such as `[?]`, `[]`, `[ x]` or two spaces, followed by a blank or
  by nothing
- a mark followed by nothing, as in `[ ]` alone on a line, or by a blank that is
  not a space or tab, such as a no-break space
- a list item whose first block is a heading or a table that starts with such
  brackets, as a line of dashes under a todo makes it
- a list item that starts with a link reference definition, when what follows
  starts with such brackets or with a correct mark, because the task list
  extension draws no checkbox after a definition

Nothing in the Decisions section is warned about this way, because no item there
is a todo (FMT-5).

A mark with its text against it, as in `[x]text`, is warned about too, unless
`(`, `[` or `:` follows the bracket, as in `[x](url)`. Other brackets with text
against them, as in `[1]text`, are not warned about. Neither are brackets that a link reference definition makes into a link,
or items above the first level-2 heading, which are never counted (FMT-5).

A checkbox in a list inside a block quote is not a todo.

A list right below a line such as `<details>` or `<div>`, with no blank line
between, is part of an HTML block in CommonMark and gives no todo. A line of
such a block that would be a todo is reported as `unknown-mark`, in every
section but Decisions. The warning says to put a blank line above the list, or
for a block that starts at `<pre>`, `<script>`, `<style>` or `<textarea>`, which
only the closing tag ends, to move the list out of the element. A line inside an
HTML comment is not reported, because a comment is how a todo is left out on
purpose.

A step with such a line in its section cannot be closed. `ratchet done` on it
is refused before anything runs, and the refusal names each line. The same refusal applies
at the write when the line was added while the gate ran.

A todo's text, for display and for IDs, is its first block as rendered: inline
markup is removed, so a link keeps its words and loses its URL, an image keeps
its alt text, and inline HTML is dropped.

**Reason.** Space and `x` are the standard task-list marks, and every renderer
that draws checkboxes supports them. There is no common standard for in progress
or skipped. `/` was kept for in progress after other marks were tried and none
worked better. An unknown mark gets a warning because a mistyped one would
otherwise turn a todo into plain text that nothing tracks. A close is refused
for the same reason, and a warning would come too late, since it would be read
after the step had closed without that work.

**Rejected.** `~` as a mark: it is strikethrough in Markdown, so it renders
wrongly.

**Acceptance.**
- `- [x]`, `* [x]` and `+ [x]` are each a done todo.
- `- [X]` is read as done, and ticking any todo writes `x`.
- `- [?] thing` is not a todo, and the warning names its line.
- Two todos that differ only in a link's URL have the same text.
- `- [ x] a`, `- [x ] a`, `- [  ] a`, `- [ ]` alone, and `- [ ]` followed by a
  no-break space are each warned about.
- `- [ ] a` with a line of dashes under it, which makes a heading, is warned
  about, and so is `- [ ] a | b` over `--- | ---`, which makes a table.
- `- [x](url)` and `- [1]text` are not warned about.
- A step with a `- [?]` line is not closed, and the refusal names the line.

### FMT-7. A skipped todo is closed without being done, and the record says why

**Requirement.** `ratchet skip <todo> -m <reason>` marks the todo `[-]` and
appends a `skip` row holding the todo's ID, its text and the reason (see
[status.md](status.md), STA-2). The reason is required. A skipped todo counts
as closed when deciding whether a step can close, and is counted apart from
done todos, so progress shows "3 of 4 done, 1 skipped". Only an open or
in-progress todo can be skipped. A done todo must be reset to open first.

The detail view shows each skipped todo with the reason from its latest
`skip` row. A `[-]` todo with no `skip` row for its ID is reported by the check
command, which names `ratchet skip <todo> -m <reason>` as the fix. That covers
a mark written by hand and a skipped todo whose text was edited afterwards,
which changes its ID (see [ids.md](ids.md)). Skipping a todo already skipped
appends a new `skip` row, the one exception to FMT-8, except in a closed step,
where it appends none unless the todo has none. A `skip` row whose todo
ID no longer matches any todo is shown under the plan as detached, the way
ID-5 shows rows for a step that no longer exists.

**Reason.** Plans change while they are worked. A todo that no longer makes
sense should not keep its step open, and should not be ticked as if it were
done. Skipping a done todo takes two commands, because one command should not
undo finished work.

The same command writes the mark and the reason, so it cannot leave a skip
without a reason. It does not change the todo's text, so the ID stays the same.
Neither ready hash includes the mark (STA-9), so a skip does not flag a ready
plan as edited.

The command is called "skip" because that says the work was not done. A word
like "drop" suggests that the todo was deleted from the plan.

**Acceptance.**
- A step with three done todos and one skipped can close.
- A skip with no reason is refused, and nothing is written.
- A skip leaves the todo's ID unchanged, and the detail view shows its reason.
- Skipping a done todo is refused, and the refusal names the reset command.
- Starting or finishing a skipped todo is refused, and the refusal names the
  reset command.
- A `[-]` todo with no `skip` row is reported by the check command.
- Rewording a skipped todo makes the check report it. `ratchet skip` on the
  new ID with a reason clears the finding, and the old row shows as
  detached.

**Rejected.** Writing the reason into the todo's text before the skip: nothing
forced the author to write one. Editing the text also changed the todo's ID, so
a skip took three commands: edit, list again, then skip.

### FMT-8. Repeating a transition succeeds

**Requirement.** Starting a todo that is in progress, finishing one that is
done, or resetting one that is open succeeds and changes nothing in the file.
Skipping a todo already skipped is the exception: it appends a new `skip` row
(FMT-7), in a step that is not closed. These are all the transitions, by the todo's mark:

| Command | open | in progress | done | skipped |
| --- | --- | --- | --- | --- |
| `start` | in progress | no change | refused | refused |
| `done` | refused | done | no change | refused |
| `skip` | skipped | skipped | refused | skipped, with a new row |
| `reset` | no change | open | open | open |

A park refuses every one of them (STA-7). A closed step (STA-4) refuses each
one that would change its mark, and takes a `skip` row only for a `[-]` todo
that has none, so skipping a todo again there succeeds and appends nothing.

These also succeed when there is nothing to change:
- `ratchet done` on a closed step runs nothing, changes no todo, and says that
  the step is closed. A run's hold (RUN-2) and a park (STA-7) still refuse it
  first.
- `unblock` on a step that is not blocked and `unpark` on a plan that is not
  parked append no row.
- an ack already given appends no second row, and neither does one that the
  step's close counted.

`block` on a blocked step and `park` on a parked plan each append a new row, and
the latest reason is the one shown.

Starting a step that has no open todo left succeeds the same way: it changes
nothing, says that no todo in the step is open, and its hint gives what comes
next, such as `ratchet done <step>`. The refusals that come before a start
still apply first: a closed step (STA-4), a parked or waiting plan (STA-7,
ORD-9), and step order (ORD-1).

**Reason.** An agent that is unsure whether a command ran will run it again. If
the second run failed, the agent would debug a problem that does not exist.

Finishing an open todo is refused because only a start checks the step order
(ORD-1). If `done` accepted it, a later step could be worked before an earlier
one closed.

**Acceptance.** Running the same start twice leaves the file byte-identical
after the second run, and both runs exit 0. `ratchet done` on an open todo is
refused, naming `ratchet start <todo>`, and the file is unchanged. A table test
runs every cell of the table above.

## The step block

### FMT-9. A fenced block in the step declares its gates

**Requirement.** A step may have one fenced code block with the info string
`ratchet`, before its first todo. It accepts only these keys, checked the same
way as front matter:

| Key | Meaning | Defined in |
| --- | --- | --- |
| `gates` | Gate commands this step runs, after the plan's | [gates.md](gates.md) |
| `acks` | Acks this step needs. Each is a name, or a mapping with `name` (required) and `claim`, one sentence saying what the user agrees to and what happens if they refuse | [overview.md](overview.md#the-nouns) |
| `files` | The only files an executor may change in this step, checked when a run closes it | [plans-for-local-models.md](plans-for-local-models.md) (LOC-3) |
| `reads` | Files the step reads and does not change | [plans-for-local-models.md](plans-for-local-models.md) |
| `after_landing` | `true` if the step is worked after the plan's work is merged | [ordering.md](ordering.md) |

A gate command is a string, or a mapping with `run` (required), `repo`, `dir`
and `timeout`. `repo` names one of the plan's `repos`, and may be left out only
when the plan names exactly one. `dir` is a directory inside that repository.
The same keys and shapes apply to the plan's `gates` in front matter.

A path in `files` or `reads` starts with the name of one of the plan's `repos`,
and the rest is the path from that repository's root, as in
`api/invoices/export.go`. This holds when the plan names one repository too. A
path whose first part is not such a name is an error, and so is a name with no
file after it. The same path twice in one list changes nothing and is accepted.

A fenced block is a step block when the first word of its info string, without
the punctuation around it, is within one edit of `ratchet`, in any case. Any
info string other than `ratchet` is then an error, so `rachet`, `ratchet:`,
`ratchet,yaml` and `{ratchet}` are not read as ordinary code. A fence within one
edit of `ratchet-record` is read as the record in the same way (FMT-11). An info
string with `ratchet` or `ratchet-record` as a later word, as in `yaml ratchet`,
is a misspelling too. A step block counts wherever it is, inside a list or a
quote too. Lines indented as code and the content of an HTML block are not
fences and declare nothing. A step's section that holds what looks like a gate
there is an error (FMT-10).

A fence left open takes the opening line of the next fence as its content, and
that fence's closing line as its own, so what was meant as a step block or the
record disappears. So every line of the body that would open such a fence, after
blanks and the markers of lists and quotes, has to open a block. One that does
not makes the plan unreadable, unless it is indented code or HTML, or is inside
a closed fence of the other character or of a longer run, which is how a plan
shows an example.

A step block has its own closing line. A fence also ends where the list or
quote around it does, so one line without its `>` or indentation would cut a
gate off, and what is left can still be valid YAML. A step block with no closing
line makes the plan unreadable, like any unclosed block (FMT-10).

A step's gates add to the plan's. A step cannot remove a plan gate.

An ack's `claim` is shown wherever the ack is shown outside a run: the detail
view, its JSON (AGC-13) and the hand-back that asks for the ack. It is never
shown to an executor (RUN-6). The claim is part of the step block, so it is in
the contract hash (STA-9), and rewording a claim after approval voids the
approval, as any change to what the user agreed to should.

**Reason.** A step often needs a check or an ack that the others do not. With
nowhere to declare it, one coherent plan would have to be split into several
files. Rendered Markdown shows a fenced block, so a reviewer sees the gate, and
formatters do not rewrite its contents.

A step can only add gates. Under an earlier rule, a step's list replaced the
plan's list, so a step that declared one extra test lost every plan-wide check
without a warning. A plan gate that some step cannot run belongs in the steps
that can run it, not in front matter.

**Acceptance.**
- A plan with gate A and a step with gate B runs A then B for that step, and
  A alone for a step with no block.
- The same command in two places runs once. The same command with a different
  `repo` or `dir` is a different command and runs in both.
- A block after the step's first todo, a second block in one step, a block
  higher up than the first step, and a fence such as `ratchet yaml` with extra
  words are each an error that gives the line.
- A gate with `repo: web` in a plan whose `repos` lacks `web` is an error.
- A gate with no `repo` in a plan naming two repositories is an error.
- A file listed in both `files` and `reads` is an error naming the line.
- `files: [invoices/export.go]` in a plan whose `repos` is `api` is an error
  that names `api`.
- A step that marks itself `after_landing` and is followed by a step that does
  not is a finding of `ratchet check` at that following step's heading, and
  refuses a ready mark (STA-9). The plan can still be read and worked.

**Rejected.**
- **An HTML comment.** It hides the gate from a reader.
- **A blockquote.** It looks like prose, and it conflicts with quoted text.
- **A second `---` fence in the body.** It is ambiguous with front matter.
- **A `replace` switch that lets a step drop plan gates.** The unsafe rule had
  already dropped checks before the safe one replaced it, and a switch that
  relaxes a gate invites its use to get a step closed.

### FMT-10. An error's reach matches where it is

**Requirement.**
- An error in front matter makes the whole plan unreadable. The plan is still
  listed, with the error, and Ratchet refuses to start, finish or close anything
  in it.
- An error in a step block makes only that step's gate unknown. Work on its
  todos goes on as usual, but the step cannot close, and any view that would
  report its gate reports the error instead.
- A step block in a section below the first step that has no todo, and so is
  not a step (FMT-5), changes no step's gate. In the Decisions section it is an
  example and nothing more, wherever that section is, above the first step too.
  In any other, `ratchet check` reports it as `block-outside-step`, which also
  refuses a ready mark (STA-9), because the gates in it would never run. The
  usual cause is a step whose todos are not written yet.
- A step block above the first step, outside a Decisions section, belongs to no
  step, and was most likely meant as gates for every step. So it makes every
  step's gate unknown. Work on todos goes on as usual, and no step can close
  until the block is moved or removed. Each close's refusal names the block's
  line.
- Gates that a step's section holds and that are not read are an error of that
  step's block, at their line, so its close cannot run less than the author
  wrote. They are:
  - a line of indented code (4 spaces or a tab) or of an HTML block that opens a
    fence whose info string is `ratchet`, or a near miss of it (FMT-9)
  - in a section with no step block, a line that starts a `gates:` key, after
    blanks and the markers of lists and quotes. That covers a fence with another
    info string or none, indented code, an HTML block, a comment included, and
    plain text, such as a paragraph, lines between `---`, and what follows a
    wrong fence such as two backticks or `'''`. The key counts in any case, as
    in `Gates:`. A line of dashes under the key makes it a heading, which is
    read with the section above and not as a section of its own.

  The error says that this looks like the step's gates and was not read, and how
  to write the block. The cost is that a step with no block of its own cannot
  show an example with `gates:` in its section. The example moves to Decisions,
  which is not read for gates, or the step gets a block.

  Known limit: a key that does not start its line is not seen, as in
  `{gates: [make]}` and `**gates:**`.
- The same lines above the first step, outside a Decisions section, make every
  step's gate unknown, as a step block there does, because they were most likely
  meant as gates for every step. Each close's refusal names their line. The cost
  is that an example with `gates:` above the first step moves to Decisions.
- A merge conflict marker makes the whole plan unreadable, because the two
  sides of a conflict can hold different steps and todos, and a line of
  `>>>>>>>` starts a quote, whose todos are not the plan's (FMT-6). A marker is
  a line that starts with `<<<<<<<` or `>>>>>>>` and a space, outside code
  blocks. Inside a step block it makes that step's gate unknown. In the record
  it is reported as CON-10 says.
- A line inside a fenced block that would open a fence of the same character,
  at least as long, and has an info string, makes the whole plan unreadable. It
  is where a forgotten closing line shows: that next block's closing line ends
  the open one, and every heading, todo and step block between them is read as
  code. A real nested example needs a longer or another fence around it, because
  CommonMark would end the outer one early. A quoted line and one indented 4
  spaces cannot end it, so they are content.
- A fence with no closing line makes the whole plan unreadable, and so does an
  HTML block that needs an end marker, such as `<!--`, and has none, at any
  depth and whatever it holds. Such a block ends where the file or the list or
  quote around it does, so todos and gates written after it can be read as its
  content, and at the end of the file the record that Ratchet appends would be
  too. Ratchet refuses instead of guessing where it was meant to end.
- Text that is not valid UTF-8, anywhere in the file, is an error at its line. A
  row of the record cannot hold such text and the plan has no hash, so a plan
  that read without an error could never be worked.
- Every error names its file and line. For a YAML syntax error, Ratchet cuts
  the YAML off after each line in turn, and reports the line after the last cut
  that does not fail as the whole does. That is usually the line with the
  mistake. Inside a quoted or bracketed value that runs over several lines it
  can be above the mistake, because the value cut off short fails the same way.
  More than 200 lines above the end, the search skips lines to stay fast and can
  report an earlier line. The parser's own line number is not used, because for
  some errors it is one line low or gives the start of an enclosing list.

**Reason.** Ratchet refuses everything a broken gate would decide, and nothing
else. An error in one step's block should not stop work on another step. If the
block did not parse, any gate Ratchet reported for that step could be wrong, so
it reports the error instead.

**Acceptance.**
- With a typo in front matter, starting any todo is refused, naming the line.
- With a typo in Step 2's block, a todo in Step 2 can be started and finished,
    Step 2's close is refused naming the line, and Step 1 closes normally.
- With a step block in a section after Step 1 that has no todo, `ratchet check`
  reports the block's line, a ready mark is refused, and Step 1 closes normally.
- With a step block above Step 1, a todo in Step 1 can be marked in progress
  and done, and Step 1's close is refused naming the block's line.
- A YAML error on the fourth line of a step block is reported at that line of
  the file, not at line 4.
- A step whose section holds `gates:` in a `yaml` fence, in indented code, in an
  HTML block or as plain text, and has no step block, is reported by
  `ratchet check` at that line and cannot be closed. Its todos can be worked.
  The same `yaml` fence in a step with a block, or in Decisions, is not
  reported.
- With `gates:` above the first step and outside Decisions, in a `yaml` fence,
  in indented code, in an HTML block or as plain text, no step can be closed,
  and `ratchet check` reports the line.

## The record

### FMT-11. The record is a fenced block of JSON lines, last in the file

**Requirement.** The record is a fenced code block with the info string
`ratchet-record`, preceded by a level-2 heading `Record`, and it is the last
thing in the file. Each line inside it is one row: a JSON object on a single
line. Every row has `at` (UTC, ISO 8601, to the second), `event`, `by`
(`user`, `agent` or `ratchet`), an optional `via`, and the fields its event
needs. Ratchet writes the keys of a row in a fixed order.

A record after both steps have closed reads as follows. The fields of each event
are defined in [status.md](status.md) (STA-2).

```ratchet-record
{"at":"2026-12-20T18:02:11Z","event":"ready","by":"agent","contract":"h1-53b1c34eff2832e9aa8fbe245e8e34087e53716b1be2fbc511580959e9a75922","text":"h1-5d9282899bbe5c74314a5b50dffe9974e78a7b256cc16039ab31ce8f61286e05"}
{"at":"2026-12-21T08:31:05Z","event":"start","by":"ratchet","step":"s-3a9f1c","title":"Step 1: Add the export query","trees":{"api":"606efd4d7b810f97e8769b3bcf3306452e7f9ca1","web":"b4c46292b8b1af1f2bd4b72422e6ee264011c041"}}
{"at":"2026-12-21T08:47:12Z","event":"skip","by":"agent","step":"s-81d2e4","title":"Step 2: Add the download button","todo":"t-49a0b2","text":"Add a progress bar","reason":"The export finishes in under a second"}
{"at":"2026-12-21T09:14:40Z","event":"gate","by":"ratchet","step":"s-3a9f1c","title":"Step 1: Add the export query","run":"make check","repo":"api","dir":".","exit":0,"ms":11840,"before":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9"},"after":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9"}}
{"at":"2026-12-21T09:14:52Z","event":"gate","by":"ratchet","step":"s-3a9f1c","title":"Step 1: Add the export query","run":"go test ./invoices/...","repo":"api","dir":".","exit":0,"ms":3120,"before":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9"},"after":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9"}}
{"at":"2026-12-21T09:14:53Z","event":"close","by":"ratchet","step":"s-3a9f1c","title":"Step 1: Add the export query","relied":[{"run":"make check","repo":"api","dir":".","step":"s-3a9f1c","at":"2026-12-21T09:14:40Z","reused":false},{"run":"go test ./invoices/...","repo":"api","dir":".","step":"s-3a9f1c","at":"2026-12-21T09:14:52Z","reused":false}],"trees":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9"},"acks":[]}
{"at":"2026-12-21T09:20:18Z","event":"start","by":"ratchet","step":"s-81d2e4","title":"Step 2: Add the download button","trees":{"api":"2d456806c9696e60e13ef97d32d7b2b9f6d4a0d9","web":"b4c46292b8b1af1f2bd4b72422e6ee264011c041"}}
{"at":"2026-12-21T14:02:31Z","event":"gate","by":"ratchet","step":"s-81d2e4","title":"Step 2: Add the download button","run":"make check","repo":"api","dir":".","exit":0,"ms":11902,"before":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"},"after":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"}}
{"at":"2026-12-21T14:02:44Z","event":"gate","by":"ratchet","step":"s-81d2e4","title":"Step 2: Add the download button","run":"npm test","repo":"web","dir":".","exit":0,"ms":24310,"before":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"},"after":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"}}
{"at":"2026-12-21T14:02:45Z","event":"checked","by":"ratchet","step":"s-81d2e4","title":"Step 2: Add the download button","relied":[{"run":"make check","repo":"api","dir":".","step":"s-81d2e4","at":"2026-12-21T14:02:31Z","reused":false},{"run":"npm test","repo":"web","dir":".","step":"s-81d2e4","at":"2026-12-21T14:02:44Z","reused":false}],"trees":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"}}
{"at":"2026-12-21T15:30:07Z","event":"ack","by":"agent","step":"s-81d2e4","title":"Step 2: Add the download button","ack":"tearout-matched","channel":"prompt"}
{"at":"2026-12-21T15:30:08Z","event":"close","by":"ratchet","step":"s-81d2e4","title":"Step 2: Add the download button","relied":[{"run":"make check","repo":"api","dir":".","step":"s-81d2e4","at":"2026-12-21T14:02:31Z","reused":true},{"run":"npm test","repo":"web","dir":".","step":"s-81d2e4","at":"2026-12-21T14:02:44Z","reused":true}],"trees":{"api":"9343f9d89f8e5c7038ec97e651896ea6348729a6","web":"977588a87e10582032716712ccf5d85d18a5fccf"},"acks":["tearout-matched"]}
```

The first row marks the plan ready at its two hashes (STA-9). Each `start` row
holds the plan's repositories as they were when the step began. The `skip` row
holds the reason a todo of Step 2 was skipped. The two gate rows record Step 1's
plan gate and step gate passing, each with the same fingerprint before and after
its run, and the close row names both runs and that fingerprint. After Step 2's
`start` row, the next three rows record its gates passing, and that the step was
then said to be done with its ack missing. The `ack` row follows: an agent ran
the ack verb after a user approved Claude Code's permission prompt (see
[overview.md](overview.md#the-ack-channel)). The last row closes Step 2 on the
passes already recorded, so each is marked `reused`.

The record's fence says `ratchet-record` and nothing else, and the block has a
closing line, under a level-2 `Record` heading and outside any list or quote. A
fenced block whose info string is within one edit of `ratchet-record` (FMT-9),
anywhere else or written any other way, is an error. So is, directly under the
`Record` heading, any other fence that would be a misspelled step block, such as
`ratchet-reco`. When the section has no todo, so is any other code block directly
under the heading, whatever its name, and so are rows with no fence: a paragraph
there with a line that starts with `{`. These find a record whose fence or
heading is damaged. Rows anywhere else, such as in a list item or in a block
further below the heading, are not read and are not reported. Each row
has exactly the fields of its event (STA-2), and no field twice. A record block
whose lines are all blank has no row, because Prettier writes a blank line into
an empty fence, and the first row Ratchet appends replaces those lines. A blank
line beside a row is an error.

Ratchet creates the heading and block on its first write to a plan that has
none, at the end of the file after a blank line, or under a `Record` heading
that ends the file. Ratchet appends rows and never edits, reorders or removes one. A plan
whose record does not parse is unreadable, like a front matter error, and the
error names the row's line.

**Reason.** Formatters do not change the contents of a fenced code block, so a
row stays exactly as Ratchet wrote it. A JSON object on one line can be parsed
in only one way, needs no extra escaping rules, and makes each append a one-line
diff. The `Record` heading separates the block from the last step. The section
has no todos, so it is prose (FMT-5).

**Acceptance.**
- After a run of `prettier --write` and of a Markdown linter over a plan with
  ten rows, every row is byte-identical.
- Appending a row changes exactly one line of the file in `git diff`.
- A row edited by hand to be invalid JSON makes the plan unreadable, with the
  row's line in the error.
- Text after the record block, other than blank lines, is an error.

**Rejected.**
- **A Markdown table.** Formatters realign every column when a row is added, so
  each append would rewrite the whole table. Cell text could not contain a pipe
  without an escaping rule.
- **YAML.** It has implicit typing (`no` and `on` are read as booleans),
  significant indentation and several string styles. Each is a way to fail that
  a one-line JSON object does not have.
- **A separate state file.** Most readers look at a plan by opening it, and the
  plan file would then say nothing about its progress
  ([overview.md](overview.md#the-record)).

## How Ratchet writes

### FMT-12. Ratchet changes only what it owns, by line, and leaves the file formatter-clean

**Requirement.** Apart from `ratchet fmt` (FMT-14), Ratchet makes exactly five
kinds of change to a plan: it changes one checkbox mark, it appends rows to the
record (creating the record on its first write), it adds the `ratchet` and
`plan` keys when asked to (see [ids.md](ids.md)), it raises the `ratchet`
version when it writes a newer form (FMT-13), and it changes the `priority` line
when a caller of the library asks (ORD-17). Each is a change to specific lines
of the file as read. No command except `ratchet fmt` parses the file into a
model and renders it back.

Every such write keeps:
- the indentation of a todo's continuation lines
- every other byte of the line it changes
- exactly one newline after the last line
- no blank line added or removed outside the record, but for the one that new
  front matter needs before the text
- only ASCII punctuation in text of its own. Text it copies, such as a step's
  title in a row, is written as it is, in UTF-8 and not escaped

- the line ending of the file's first line, on every line it adds.

Before writing, Ratchet re-reads the file under its lock and finds each target
again by its ID, so a line number is always taken from the text being replaced
(see [concurrency.md](concurrency.md), CON-3).

A change that adds keys puts `ratchet` first and `plan` after it, with the
indentation of the keys that are there. Where there is a `ratchet` key already,
`plan` goes after it. A flow mapping, such as `{group: g}`, is refused as `io`,
because no line can be added inside it. A file with no front matter gets one,
and a blank line before its text. A file with any `plan` key is refused as
`has-id`.

Ratchet parses the result of each change before it writes it. The front matter's
other keys, the text above the record with its checkbox marks aside, the other
steps and todos and the rows that were there all have to read as they did. It
also compares bytes: each change names the ranges it replaces, and every byte
outside them has to be as it was, which shows a change to a comment, a blank
line or a line ending outside those ranges. A change inside a range that it
names is not compared, so the tests of each change give the whole text that it
should make. Otherwise nothing is written.

A line that a change adds has the file's line ending, except where that would
join a byte beside it into one ending, such as a LF added after a CR. Adding the
keys to a file that would not be a readable plan with them is refused as
`unreadable-plan`. Any other change that its lines cannot express, such as adding
a line to front matter written as one flow mapping, is refused as `io`, to be
made by hand.

**Reason.** Users revert a tool's changes when it reformats what they wrote.
Changing only specific lines keeps comments, key order, wrapping and list shapes
as they were. Earlier writes that did not follow these rules broke project
formatters in five ways:
- an extra blank line after the last line of the file
- two blank lines after a close
- continuation lines indented by two spaces where the plan had six
- an em dash that a lint rule against dashes rejected
- a wrapped in-progress todo, which a formatter indented differently from open
  and done ones.

Every project fixed this by running a formatter before each commit, and every
agent then had to remember to do it.

A change is found by one parse and made to lines, and a line can mean more than
what it was found for: in a flow mapping, the line of one key holds them all.
Parsing the result again catches that. Measured on a plan of 118 KB, with 500
todos and 1,000 rows, on a Ryzen 7 PRO 8845HS with Go 1.26.8: a parse took 12 ms,
and a mark change with its two parses and the comparison took 26 ms.

**Acceptance.**
- A corpus of fixture plans, each passing `prettier --check` with prose
  wrapping on and a Markdown linter, still passes both after every kind of
  Ratchet write: start, finish, skip, reset, a record append, the first
  record write, adding the plan's keys, raising the version, and changing the
  priority. Under
  prettier, a wrapped todo is the exception whenever its mark moves between
  a space or `x` and `/` or `-`: a start, a skip, a finish from in progress,
  and a reset from in progress or skipped. Under Ratchet's own formatter
  (FMT-14) there is no exception.

  Prettier and oxfmt read only a space and `x` as checkbox marks, so `-` is
  affected the same way as `/`.
- A todo wrapped over three lines, indented six spaces, keeps all three lines
  and their indentation when it is ticked.
- A front matter comment and the order of its keys survive adding the plan's
  keys.

**Rejected.**
- **Parsing into a model and rendering the whole file.** Lossless Markdown
  rendering is hard, and every difference in the renderer would become a diff in
  the user's text.
- **Running the project's formatter after each write.** Ratchet would have to
  find, trust and run another tool, and formatting before a commit is the
  agent's job.

### FMT-13. Read every earlier form, write only the current one

**Requirement.** When the format changes, Ratchet keeps reading every form it
ever wrote and writes only the current one. The file's `ratchet` version says
which form it holds (FMT-1). Ratchet never rewrites what a file already holds
into a newer form. When it writes something only a newer version can read, it
raises the version in the same write, so an older Ratchet refuses the file
instead of misreading it.

**Reason.** Closed plans keep their history. Rewriting every stored plan after a
format change would add churn to repositories that Ratchet does not own, and a
faulty migration would damage files there. When the reader and the writer of a
structure were in different files, the writer was changed without the reader,
and nothing reported it. So the reader and writer of each structure Ratchet
writes are kept together, and a property test over generated inputs checks that
reading a written value returns that value.

**Acceptance.** For the record row and each checkbox write, a property test
checks that reading a written value returns it. Each retired form has a
fixture that still parses. A version 1 fixture given a write that needs a
newer version comes out with the new version and every earlier line
unchanged.

### FMT-14. `ratchet fmt` formats plans, and `--check` says which are not formatted

**Requirement.** `ratchet fmt [<path>...]` formats the plans in the scope, or
the plans among the paths given, and prints the path of each one it changed. A
path is taken as `ratchet check` takes it (AGC-22), so a file that is not a plan
is left alone. `--check` writes nothing, prints the path of each plan that is
not formatted, and exits 1 when there is one.

The formatter is part of Ratchet, written in Go, and runs no other program. It
covers the same formatting that Prettier applies to Markdown, except that it
treats every checkbox mark the way Prettier treats `[ ]`:
- **Paragraphs** are wrapped to 80 columns, a wide character such as a Chinese
  one counting as two. A code span, a link's target or a word is never broken. A
  hard line break stays.
- **List items** have one space after the marker. The later lines of a todo's
  text start under its first word, six spaces in for a top-level `- [ ]`,
  whatever the mark. The later lines of any other item, and nested blocks, start
  at the column after the marker, two spaces in for `-`.
- **List markers** are `-`, and `*` for a list directly after another one, so
  that the two stay separate. Ordered lists count up from their first number, or
  repeat it when the first two are the same.
- **Emphasis** is `_`, and strong is `**`. Emphasis inside a word keeps its `*`,
  because `_` there is plain text.
- **Tables** have padded columns that line up, however wide the table gets.
- **Thematic breaks** are `---`.
- **Blank lines:** one between blocks, and none at the end of the file, which
  ends with one newline. A list keeps its items together or apart as they were
  written.

Front matter, the record, and the content of every fenced block, indented code
block and HTML block are kept as written. That includes trailing spaces, which
Prettier removes even in code.

The rules above are a summary. For a detail they leave out, the reference is the
output of Prettier 3.10.3 with `proseWrap` set to `always`, `printWidth` 80 and
`embeddedLanguageFormatting` `off`, for the same plan with every mark written as
`[ ]`. The tests compare against outputs that are checked in, so neither
building nor testing Ratchet needs Node.

**A block that cannot be formatted safely is left as written.** `ratchet fmt`
works through the top-level blocks in file order, a whole list counting as one.
A block and the blank lines before it are one change. After each change it
parses the result and compares it with the file it read: the plan's IDs, the
contract hash, and the canonical text form (STA-9), here with the Decisions
section included and each hard line break kept as a node. When any differs it
undoes that change and goes on. It repeats the pass until one changes nothing,
and then writes the file once. It names each block the last pass left, on
standard error, by its line in the file as the command leaves it, and `--check`
does not count such a block as unformatted.

It writes under the same lock as every command (CON-1), and is refused as
`held-by-run` on a plan a run holds, because the run would stop at a change it
did not make (RUN-15). A plan that cannot be read is refused as
`unreadable-plan`. Each of these refuses that plan only. `--check` is never
refused for a run.

A project that formats Markdown with another tool leaves plans out of it,
through `ignorePatterns` for oxfmt or `.prettierignore` for Prettier.

**Reason.** Neither oxfmt nor Prettier can format a plan so that it stays
formatted. Both read only a space and `x` as checkbox marks. oxfmt 0.84.0 and
Prettier 3.10.3 were run over one wrapped todo in each state. Both indented the
later lines of the `[ ]` and `[x]` todos by six spaces and those of the `[/]`
and `[-]` todos by two, with prose wrapping on and with it off. Ratchet changes
only the mark (FMT-12), so a start or a skip left the todo indented in a way the
formatter then rejected. One project's lint failed whenever a todo was in
progress.

Indenting every state the same way fixes this, because a change of mark then
changes one character and no wrapping. oxfmt loads no plugins, so it could not
be taught the marks.

The rest follows Prettier so that a plan is easy to read as raw Markdown, and so
that a diff shows changes in the text and not in its layout. Aligned tables and
one spelling for each mark do most of that. A plan whose marks are only `[ ]`
and `[x]` then also passes Prettier with the settings above, unless a block was
left as written.

Ratchet does not run Prettier, because that would need Node on every machine.
The cost is that Ratchet has to implement and maintain this formatting itself.

Each change is compared because a formatter rewrites text that a user approved,
which FMT-12 avoids everywhere else. Prettier 3.10.3 with the settings above was
run over 24 real plans and changed the meaning of none, and a second run changed
nothing. Over 78 plans written to be awkward it changed the meaning of six. In
one, a wrap put `<div>` at the start of a line, where it began an HTML block. In
another, a wrap left a backslash at the end of a line, which became a hard line
break. Leaving such a block alone costs an odd layout that stays, and one odd
item keeps its whole list from being formatted. The command names the line so
that the user can fix it.

**Acceptance.**
- Formatting each fixture plan twice changes nothing on the second pass.
- On each fixture where no block is left as written, the output is the same
  bytes as the checked-in reference.
- On each formatted fixture, `ratchet fmt --check` passes after every kind of
  Ratchet write, start included.
- A wrapped todo has the same later lines in all four states.
- A record of ten rows, a step block and front matter with a comment are
  byte-identical after formatting.
- Formatting a ready plan leaves it ready, with no flag.
- `foo*bar*baz` keeps its asterisks, and `*em*` becomes `_em_`.
- Two neighboring lists, one with `-` and one with `*`, are still two lists.
- A paragraph where a wrap would put `<div>` at the start of a line is left as
  written and named, and `ratchet fmt --check` exits 0.
- A recipe's tab in a fence inside an item is still a tab.
- `ratchet fmt README.md` changes nothing and exits 0.
- With a defect planted that drops a word from one paragraph, in a step or in
  the Decisions section, the top-level block that holds it is left as written
  and named, and the rest of the plan is formatted.
- A todo whose text is one URL of 90 characters keeps its ID.

**Rejected.**
- **Refusing the whole plan when one block cannot be formatted.** The user would
  have to change a valid layout before anything else in the plan was formatted.
- **Changing only wrapping, indentation and blank lines.** It is simpler to
  build, but it leaves tables unaligned and marks mixed, so plans are harder to
  read and their diffs noisier.
- **A different in-progress mark that general formatters treat like the
  others.** No other mark that was tried worked better, and there is no common
  standard to adopt (FMT-6).
- **Leaving formatting to the project alone.** The measurement above shows that
  its formatter and Ratchet's writes disagree.
- **Changing the indentation when the mark changes, to match those formatters.**
  With prose wrapping off, the result passed both. With it on, the indentation
  changes how many words fit on a line, so Ratchet would have to wrap the todo
  exactly as the project's formatter does.
- **A plugin for Prettier.** It would not cover oxfmt, and Prettier's plugin
  documentation describes no way to change how one kind of list item prints
  without supplying the whole Markdown printer.

## Left out on purpose

- **A command to append a decision.** The Decisions section (FMT-5) is
  edited by hand, like the rest of the plan. It is outside both approval
  hashes, so a command would add nothing a hand edit lacks.
- **Pull request references on a close.** Landing work is the job of the tool
  that uses Ratchet.
- **Plan-wide acks.** An ack on every step stops the work at every step (see
  [overview.md](overview.md#the-nouns)).
