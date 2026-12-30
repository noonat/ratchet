# IDs

Every plan, step and todo has an ID. An agent passes IDs to Ratchet's
commands, and the record refers to steps by ID. This document defines how IDs
are made, what changes them, and what Ratchet does when one no longer matches.

The short version: a plan's ID is random and written once into its front
matter. A step's and a todo's IDs are hashes of their text, scoped by the plan
ID. Editing an item's words changes its ID. Moving, renaming or reformatting
the file does not.

## The plan ID

### ID-1. A plan's ID is random, and written once into its front matter

**Requirement.** A plan ID is `p-` followed by 8 lowercase hex characters from
a random source. It is the value of the `plan` key in front matter (see
[plan-format.md](plan-format.md), FMT-1). Ratchet writes it in two cases only:
when it creates a plan file, and when a user or agent runs the command that
makes an existing file a plan, which adds the `ratchet` and `plan` keys. Every
other command, given a file that is not a plan, refuses and prints that
command.

That command is `ratchet plan init <path>`:
- A file that does not exist is created with the two keys, and with `--title`
  the heading `# <title>` below them. Its name has to end in `.md`, because a
  folder search reads no other (DIS-2), and its folder has to exist. A title
  that ends in `#` is escaped where CommonMark would read it as the closing of
  the heading.
- A file that exists gets the two keys and no other change, so `--title` is
  refused. A link is followed to its target (CON-1), and a link to nothing is
  refused.
- A file that is moved or removed while the command waits for the lock is
  refused, and nothing is written (CON-5).
- A `ratchet.json`, and the file given to `--workspace`, are refused: the keys
  would break the settings.
- A new plan's ID is one that no plan of the scope has, plans that cannot be
  read included.
- The command runs without a scope (DIS-1). When the list command of the same
  scope flags will not show the plan, the output gives every reason that
  applies, and what to do about each: there is no scope, the file is outside
  it, it is under a folder whose name starts with `.`, or its name does not end
  in `.md`.
- A file that would not be a readable plan with the keys is refused as
  `unreadable-plan`, with the lines counted as the file has them.

**Reason.** Ratchet is meant to be used by other tools, and a tool that stores a
plan's ID as a key breaks when that ID changes. The ID should therefore change
only when someone means to change it. A random value written into the file is
not computed from the file's name, location or contents, so changing those does
not change it.

Hashing the file's path was tried. Renaming one plan file to add a number
changed all 8 of its step IDs and all 34 of its todo IDs. The agent working the
plan listed it again and continued. A tool that tracks plans could not do that,
because it would see the renamed plan as a new one.

A step's or todo's ID comes from its text (ID-3), so a tool that stores one must
expect an edit to change it. ID-5 says what Ratchet shows when that happens.

Ratchet writes the ID only on an explicit command, so its writes stay within the
kinds it owns (FMT-12) and a read never changes a file.

**Acceptance.**
- Renaming a plan file, and moving it to another folder, leaves its plan ID
  and every step and todo ID unchanged.
- Listing a folder that holds a plan with no ID changes no file.
- The command that adds an ID refuses a file that already has one.

**Rejected.**
- **Hashing the file's path.** This works for agents, which list again after a
  change, but not for tools that store IDs.
- **Hashing the plan's title.** A plan with a new title would lose its record.
- **A sequence number.** It needs a shared counter, and two workspaces would
  take the same number.

### ID-2. Two files with one plan ID are both refused

**Requirement.** If two files in the same listing have the same plan ID, both
are listed with an error naming the other, and neither can be worked. The error
says how to give the copy a new ID: delete its `plan` key and its `Record`
section, which belong to the original, set every checkbox back to `[ ]`, and run
`ratchet plan init` on it.

A plan that a command is given from outside the listing is not one of its two
files. The plan of `--plan`, and a file given to `ratchet check` that the scope
does not hold, take the place of the scope's plans with the same ID, because it
is likely the same plan in another checkout (DIS-3, AGC-22). Two files of the
scope with one ID are still refused, and reported when either of them is given,
and so are two given files.

**Reason.** The usual cause is a plan copied as a starting point for another.
The copy keeps the original's ID, so the step IDs of the two plans collide and
their records cannot be told apart. Ratchet refuses both so that the user
chooses, because refusing only one would be a guess.

**Acceptance.** Copying a plan file and listing the folder shows both files with
the error, and starting a todo in either is refused. After those edits and
`ratchet plan init`, the copy is a draft with an ID of its own.

## Step and todo IDs

### ID-3. Step and todo IDs are hashes of normalized text, scoped by the plan

**Requirement.**
- A step ID is `s-` followed by the first 6 hex characters of the SHA-256 of
  the plan ID, a zero byte, and the step's normalized title.
- A todo ID is `t-` followed by the first 6 hex characters of the SHA-256 of
  the plan ID, a zero byte, the step's normalized title, a zero byte, and the
  todo's normalized text.

Normalizing takes the rendered text (inline markup removed, per FMT-6),
applies Unicode NFC, replaces every run of whitespace, including line breaks,
with one space, and trims both ends. The checkbox mark is never part of the
text.

**Reason.** Ratchet stores nothing per item, so plans stay plain Markdown, and
one plan gives the same IDs however it is read. Whitespace is normalized so that
a formatter that rewraps a paragraph does not change an ID. In one tool the
hashed text kept its line breaks, so rewrapping a two-line todo changed its ID.
For that reason alone, one project put off adopting a formatter that rewraps
prose until no plan was open.

A todo's ID includes its step's title because plans repeat todo text across
steps. Otherwise "Run the full test suite" in every step would have one ID.

**Acceptance.**
- A todo's ID is the same when its text is on one line, wrapped after the
  third word, or wrapped after the fifth.
- A todo's ID is the same with `**bold**` markup and without it, and with a
  link's URL changed.
- Ticking a todo leaves its ID unchanged.
- The same todo text in two steps gives two IDs.
- A fixed plan ID, title and text give a fixed ID, pinned by a test with the
  expected value written out.

### ID-4. Editing an item's words changes its ID

**Requirement.** Changing a todo's words changes its ID. Changing a step's
title changes the step's ID and the ID of every todo in it. Changing anything
else in the file changes no ID: other sections, prose, front matter other than
`plan`, checkbox marks, the step block, and the record.

**Reason.** An ID made from text cannot survive an edit to that text. That is
the cost of storing nothing, and it is accepted. The costs of storing an ID
beside each item are below. In practice, an agent has to list IDs again after an
edit, and a refusal tells it to (ID-6). A wrong ID then fails with an error
instead of matching a different item.

**Acceptance.** Each kind of edit listed above is applied to a fixture plan,
and every ID is compared before and after: the todo edit changes one ID, the
step retitle changes the step's and its todos' IDs, and every other edit
changes none.

**Rejected.**
- **IDs stored in the file next to each item**, as comments or attributes. They
  survive edits, but each item then contains text a user must not change, a
  copied step copies its IDs, and Ratchet would have to write into the user's
  prose.
- **Sequential numbers such as "step 3".** Splitting or reordering steps
  renumbers them silently, and a reference written elsewhere then means a
  different step. In one plan, the second step moved to another repository, and
  the other steps were left as 1, 3 and 4 so that references to them stayed
  correct.

### ID-5. A record row naming a step that no longer exists is shown, never dropped

**Requirement.** When the record names a step ID that matches no step in the
plan, Ratchet lists those rows under the plan as detached, with the title the
step had (which the row carries). A detached close does not close any current
step. The step under its new title is not closed, and closes through the usual
path: its gates are checked again, and any acks are given again.

**Reason.** A new title changes a step's ID (ID-4), so its close row stops
matching. Moving the history to the new title would mean guessing which step it
was, and dropping it would make a closed step look as if it had never closed. A
detached row shows the reader what happened. Closing the step again costs little
when nothing else changed, because gate passes are reused by fingerprint
(GATE-7) and only the acks need a user.

A new title after the plan is marked ready also changes the plan's text hash, so
the plan shows as edited since approval (STA-9). That is intended, because an
edit to an approved plan should be visible.

**Acceptance.**
- Closing a step, then retitling it, shows the old close as detached with the
  old title, and the step as working.
- Saying the retitled step is done, with nothing else changed, closes it without
  running its gates again, when it has no acks. The close is backed (STA-14) by
  the `gate` rows recorded under the old ID (GATE-7).

**Rejected.** A command that moves a detached history onto a new step: an agent
could use it to give a close to a step that never passed its gates.

### ID-6. A missed ID tells the caller to list again, with the exact command

**Requirement.** When no item has the given ID, the error says IDs change when
text is edited and prints the exact list command to run, with the same scope and
flags. A step ID given where a todo ID is expected, or the reverse, is an error
that names both kinds. Where one plan can be told, the command lists that plan,
since the overview shows only the IDs of todos in progress: the plan of a
`p-xxxxxxxx:` prefix, the only plan with an item of the wrong kind, or the only
plan of the scope.

**Reason.** The usual cause of a missed ID is an edit, not a typo, and an agent
follows a printed command far more reliably than a description of one. The
prefix gives the kind of each ID, so passing one kind where the other belongs
fails at once.

**Acceptance.**
- Editing a todo's text and then finishing it by its old ID fails with the
  list command for the scope that was used.
- `ratchet reset` given an `s-` ID fails, naming both kinds.

### ID-7. Lookups span the whole scope, and an ambiguous ID is refused

**Requirement.** A bare step or todo ID is looked up in every plan in the scope.
If it matches in one plan, that is the item. If it matches in two or more, the
command is refused, naming each plan and the qualified form,
`p-xxxxxxxx:s-xxxxxx`, which every command accepts. Within one plan, two items
with the same ID, from duplicate text or a hash collision, make the plan
unreadable, naming both lines.

**Reason.** Step and todo IDs are unique within a plan because of the parse
check, but not across plans. Six hex characters give about 16 million values. In
a scope of 5,000 items, the birthday bound puts the chance of at least one
collision at roughly one half, though the chance that any one lookup hits one is
small. Refusing an ambiguous ID prevents a command from acting on the wrong
plan. In the common case, the short form remains easy to read and copy.

The length of six is a judgment, not a measurement: no test compared six with
eight. In the nearest evidence, four local models copied a four-character hex
tag 210 times and made one mistake. Hex also has no letter and digit that look
alike, such as O and 0.

**Acceptance.**
- Two plans with a todo whose ID collides, built by searching texts for a
  collision in a test, make a bare-ID finish fail naming both plans, and the
  qualified form succeed.
- A step with two todos of the same text is refused at parse time, naming both
  lines.

**Rejected.** Longer IDs everywhere: every ID would be harder to copy, to avoid
a rare collision that a refusal already handles.
