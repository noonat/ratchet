# Ordering

A plan's steps are worked in the order they are written, and a plan that waits
on other plans is not started until their work is done. This document defines
both rules, the one override, priority, and groups of plans.

## Steps

### ORD-1. Steps are worked in file order

**Requirement.** Starting a todo is refused while any step above the todo's own
step is not closed. Only steps above it count. Prose sections are not steps and
never hold a start (FMT-5). The refusal names the first unclosed step in the
plan, says what that step still needs (todos, a gate pass, or an ack, naming
each missing ack), and names the command that shows it. While a run holds the
plan, it says that an ack is missing and does not name it (RUN-6).

**Reason.** The work is checked at the boundary between steps. Before this rule
existed, an agent finished every todo in one step and started the next while the
first was still waiting for its close. That skipped the check the close would
have run, and the next step was built on work the check might have changed. The
instructions loaded at the start of that session already said to work in order.
Instructions loaded early have less effect as the conversation grows, while a
refusal appears at the moment of the start it refuses.

The refusal says what the earlier step is waiting for because the next action
depends on it: finish its todos, say it is ready, or ask a user for an ack.

**Acceptance.**
- In a plan with steps 1, 2 and 3, and step 1 closed, a todo in step 2 can be
  started, and a todo in step 3 is refused naming step 2.
- A plan with sections Background, Step 1, Notes, Step 2: with Step 1 closed,
  a todo in Step 2 starts. Notes holds nothing.
- With step 1's todos all done and its gates not yet run, the refusal for a step
  2 todo says step 1 is waiting for a gate pass and names `ratchet done <step>`.
  With step 1 waiting for acks and `tearout-matched` missing, it names that ack.

**Rejected.** A limit of one todo in progress per plan. This was tried and
removed. An agent often has several todos under way. Under the limit, it delayed
marking them started, and then marked them all finished when the step ended. The
in-progress mark no longer showed what was under way.

### ORD-2. Only starting is ordered

**Requirement.** Finishing, resetting and skipping a todo are never refused
because of step order. Neither are saying a step is done, running its gates,
giving an ack, or closing it. ORD-1 applies to starting a todo and nothing
else.

**Reason.** The order prevents new work from being built on unchecked work, and
only a start begins new work. A user or agent must always be able to back out of
a todo, or a todo started by mistake could not be undone. A step started out of
order (ORD-4) must be able to close on its own gates and acks, or the override
would lead to a step that can never finish.

**Acceptance.**
- With step 1 open and a step 2 todo started under the override, that todo can
  be finished, reset and skipped, and step 2 closes once its gates pass.
- Resetting a todo in step 3 while step 1 is open succeeds.

### ORD-3. A step waiting on an ack holds the next step

**Requirement.** A step whose gates have passed and whose acks are not all
given is not closed, and holds every later step under ORD-1, like any other
step that is not closed.

**Reason.** An ack is a user's check of the step, such as a screen looked at, a
decision made, or a device tried. Work built on the step before that check may
have to change because of it, which is the failure ORD-1 prevents.

Two recorded uses are evidence for the opposite rule. In one project's plans, an
override of this order was used twice. Both times the earlier step was waiting
on something outside the work:

- One step would close only when its branch had merged and was live. That case
  is now an `after_landing` step (ORD-6).
- In the other, the last todo had become the user's action. An ack now expresses
  that, and the override (ORD-4) covers it at the cost of a recorded row.

Two uses in one project are too few to justify a rule that lets a start pass
every step waiting on an ack without the override.

**Acceptance.** A step with passed gates and a missing ack refuses a start in
the next step, and the refusal names the missing ack.

**Rejected.** Letting the next step start while the earlier one waits only on
acks: every ack would become a review that comes after the work built on it.

### ORD-4. An out-of-order start is a recorded override, and no refusal names it

**Requirement.** `ratchet start --out-of-order` starts a todo that ORD-1 or
ORD-9 would refuse. Ratchet appends a row naming who started it, the todo, and
every step or plan it was started ahead of. Listings show that row against the
step until the skipped step closes or the skipped plan meets the dependency
(ORD-9). A user or an agent in a session can pass the flag. In a run nobody
can: Ratchet's loop never passes it, and Ratchet refuses the flag for any todo
in a plan that a run currently holds, whoever calls it. A Claude Code
executor's permission settings also deny it, as they deny the ack verb.

No refusal, hint or other output names the flag. `ratchet doc` documents it,
as a step a user decides on.

**Reason.** The override is for the rare case in ORD-3, where the user knows
that the earlier step's open check will not change what comes next. Both
recorded uses were that kind of judgment.

*No output names the flag.* A refusal that ended with the flag would invite its
use. In the case described in [overview.md](overview.md#who-may-do-what), a
local model ran a close command with an ack flag after being told not to,
because the refusal it had just read ended with that command. Session agents run
on stronger models that were not seen doing this, but the override skips exactly
the check that the order exists for. The refusal therefore gives the ways to
finish the earlier step, and only `ratchet doc` describes the override.

*A row, not only a warning.* The row shows the override to every later reader. A
warning printed once to standard error is lost when the session ends, and the
plan then looks as if it was worked in order.

*Ratchet refuses the flag itself.* A Claude Code executor has a shell. A
permission rule matches the start of a command, and the flag can appear anywhere
after it, so the rule alone would not be enough.

**Acceptance.**
- A refused start prints no text containing `--out-of-order`. A test searches
  the output of every refusal in ORD-1, ORD-3 and ORD-9 for it.
- A start with the flag appends one row naming the skipped step's ID, and the
  listing marks the started step until the skipped step closes.
- The run loop's tests show that a run never starts a todo out of order: given
  a plan whose step 1 is waiting on an ack, a run stops and starts nothing in
  step 2.
- While a run holds a plan, `ratchet start --out-of-order` on one of its todos
  is refused from any shell, and the refusal names the run, not the flag.

**Rejected.**
- **No override at all.** Both recorded uses were legitimate. Without a flag,
  the user would edit the plan to move the step, which hides what happened.
- **A warning without a row.** The warning is lost when the session ends.

### ORD-5. Reopening an earlier step leaves later steps as they are

**Requirement.** When a step is reopened, by a user, by an agent in a session,
or by a run because its gates failed (GATE-14), later steps keep their state. A
later step that is closed stays closed. A todo in progress stays in progress. A
new start in any later step is refused under ORD-1 until the reopened step
closes again.

**Reason.** A later step closed on its own gates, which passed at its own
fingerprint. Whether the reopened step's fix breaks it is for those gates to
show the next time they run, and Ratchet runs every closed step's gates again on
request and before a run starts or resumes. Reopening every later step at once
would discard closes that may still hold, and one failed re-run would undo a
whole plan.

**Acceptance.**
- With steps 1 to 3 closed, reopening step 1 leaves steps 2 and 3 closed.
- With step 2 in progress, reopening step 1 leaves step 2's started todos in
  progress, and starting a new todo in step 2 is refused naming step 1.

**Rejected.** Reopening every later step with the earlier one, for the reason
above.

### ORD-6. After-landing steps come last, and Ratchet never decides whether the work has landed

**Requirement.** A step marked `after_landing` is worked after the plan's work
has been merged into the branch it targets, such as installing, restarting a
service, or checking the live result. Once any step is marked, every later step
must be marked too (FMT-9). Ratchet applies ORD-1 to these steps like any other.
It never refuses a start because the work has not landed, since it cannot tell.
Whoever merges says when: in a session by starting the step, and for a run by
giving `--after-landing` (RUN-1). Without it, a run ends before the first
after-landing step.

Ratchet reports, as part of each plan's status, whether every step above the
first after-landing step is closed and no finding takes that back (ORD-9, and
see [status.md](status.md)). A tool that
merges reads that to decide whether the plan's work is ready to merge.

**Reason.** Some proof can exist only after a merge, such as a service restarted
on the merged code or a configuration applied to a machine. If the plan had no
place for it, that work would run outside any gate, or the plan would contain a
todo that cannot be finished before the merge. Ratchet has no knowledge of
branches or merging, so another tool or a user does the merge.

These steps come last because a step after them would also have to wait for the
merge, and would then be one of them.

**Acceptance.**
- A plan whose steps 1 and 2 are closed and whose step 3 is after-landing
  reports that every step before landing is closed.
- A todo in step 3 starts with no check of any branch.
- The JSON status of each step carries whether it is after-landing.

**Rejected.**
- **A hook command that each repository runs on every merge.** The work after a
  merge belongs to one plan and changes with it. A hook also has no agent
  attached when its command fails, so the failure waits until someone notices.
- **Instructions for after the merge, kept as a front matter value.** They would
  have no todos to track and no gates to prove them.

## Starting a plan that is not ready

### ORD-7. A session may start a plan that is not ready, and a run may not

**Requirement.** In a plan whose approval is draft or changed since ready
(STA-6), a start in a session succeeds. When it moves the plan from not started
to started (STA-6), it prints that starting implies the plan was approved, and
that if it was not, the agent should stop and ask. A run refuses to start on
such a plan (see [runs-and-executors.md](runs-and-executors.md)).

**Reason.** A run works for hours with nobody watching, so a user must have
approved the text it works from. In a session a user is watching, and a refusal
would stop quick work on a plan that is still being shaped. A hard refusal on a
draft was considered before, and a note was chosen instead, on the reasoning
that drafting and trying the first step often happen together. Nothing was
measured, and the question was later reopened without an answer.

Without the note, an agent's start on a draft would be silent, and the user
might not know that the plan was never marked ready.

**Acceptance.**
- A start in a draft plan in a session exits 0 and prints the note once. A
  second start in the same plan prints no note.
- A run given a draft plan refuses before starting an executor, naming the
  missing ready row, or the `unready` row that followed it.
- A run given a plan whose contract changed since its ready row refuses,
  saying so. A run given a plan whose prose alone was edited proceeds.

**Rejected.** Refusing in a session too, because it would stop quick work on a
plan that is still being shaped. If agents are found starting drafts that nobody
approved, this requirement changes.

## Dependencies between plans

### ORD-8. `depends_on` lists the plan IDs a plan waits on

**Requirement.** The front matter key `depends_on` is a list of plan IDs. Each
entry is read as the text written, so `014` stays `014` and is not read as a
number. Each entry must have the plan ID form (ID-1). An entry that is not a
plan ID is an error at its line, and when the entry names a plan by the rule
in DIS-3, the error gives that plan's ID and title. Listings and status views
show each dependency by title and ID, never by ID alone.

```yaml
depends_on:
  - p-3e9a0c51  # Add the invoice query
  - p-b20f7d18  # Stream large downloads
```

**Reason.** A plan ID never changes once written (ID-1), so a dependency on one
still resolves after the plan is renamed, renumbered or moved into a folder for
finished work. When dependencies were written as names, authors had to be told
to write a bare number, because a path broke when the plan was moved to that
folder. A number was still ambiguous across projects, and it was resolved only
among the plans in reach.

An ID means nothing to a reader, so every view shows the title beside it. In the
file, a YAML comment beside each entry does the same, as above, and Ratchet's
front matter writes keep comments (FMT-12).

**Acceptance.**
- A dependency on a plan that is then renamed and moved to another folder in
  the scope still resolves.
- `depends_on: [014]`, where `014` names `014-export.md`, is an error that gives
  `014-export.md`'s plan ID and title.
- The listing of a waiting plan shows each dependency's title.

**Rejected.**
- **Paths and file names.** They break when the plan moves.
- **Titles.** They change, and two plans can share one.
- **Accepting both IDs and names.** There would be two ways to write one fact,
  and the name form would still break on a move.

### ORD-9. A dependency is met once its work is done, and an unresolved entry is not met

**Requirement.** A dependency is met when the plan it names is ready to land:
every step above its first after-landing step is closed (ORD-6). For a plan
with no after-landing steps, that is every step. A plan whose first step is
after-landing has no work before landing, so it meets a dependency only when it
is finished. A plan with no steps never meets a dependency, and neither does a
parked plan (see [status.md](status.md)) or a plan that cannot be read. A plan
with any dependency not met is waiting, and starting any of its todos is
refused.

A plan also meets no dependency, and is not ready to land, while it has one of
these findings about its own content (AGC-22), because its steps or todos
cannot then be relied on: `unreadable-plan`, `bad-row`, `unreadable-block`,
`block-outside-step`, `unknown-mark`, `skip-missing`, `after-landing-order` or
`open-in-closed-step`. With `unreadable-block`, `block-outside-step` or
`unknown-mark`, a step or a todo may be missing from the plan's counts, so it
is not finished either. A fence that is closed too late, for one, takes in the
todos above its closing line. With `open-in-closed-step` it is not finished,
because a todo of it is visibly open. The step stays closed (STA-4). A mistyped
heading, such as `##Two`, leaves a step's todos in the closed step above it.
`after-landing-order` stops counting once every step is closed. The refusal
names the finding.

A plan's dependency on itself is never met (ORD-12). An entry whose ID two
files have (ID-2) is not met, because which of them it means cannot be known.
When front matter does not parse, or is not closed, and holds exactly one
top-level `plan:` line with a plan ID, that ID finds the plan among the others
and is used for nothing else, so a plan that depends on it waits on a plan that
cannot be read, and a copy of it is still reported. Without such a line, a
dependency on that plan is unknown.

An entry that names no plan in the scope is not met. The refusal says which
scope was searched (DIS-1) and that a wider scope may find it.

The refusal names each dependency that is not met, with its title, ID, and
steps closed out of the steps before landing. Waiting is computed from the
plans as they are on disk each time. It is not a state anyone sets, and it is
not the blocked result a worker reports (see [overview.md](overview.md)).

**Reason.** In one project, 81 plans had a free-text line that named what they
depended on, mostly by local plan number. Nothing read it, so work started on
plans whose foundations were not finished. A dependency that cannot be resolved
counts as not met because its likeliest cause is a typo or a scope that is too
narrow, and either one should stop work until it is fixed.

*Done, not landed.* Work often depends on unmerged work when several plans move
at once. In one project, a piece of work was built on the branches of two others
before either had merged, and 9 of the 14 commits in its pull request were
theirs, still unfinished. If a plan also had to wait for the dependency's
after-landing steps, it could not start until the earlier work had merged and
been deployed, long after that work was available. "Ready to land" is the point
where the dependency's own work is complete, and Ratchet already computes it for
the tool that merges.

*The workspace needs the branch.* Ready to land does not mean merged. A plan
whose dependency is ready to land in an unmerged branch can start, but its
workspace must be built on that branch to have the work. Ratchet knows nothing
of branches, so whoever creates the workspace, such as Boss or a user, has to
arrange that.

*Other workspaces.* A dependency that is ready to land in another workspace is
met here only after this workspace's copy of the plan home has its close rows.
Ratchet reads files and never fetches.

**Acceptance.**
- A plan whose dependency has 2 of 3 steps closed refuses a start, naming the
  dependency's title and "2 of 3".
- When the third step closes, the same start succeeds.
- A dependency whose steps before landing are all closed, and whose one
  after-landing step is open, is met.
- An entry naming a plan outside the scope refuses a start and names the
  scope searched.
- A dependency on a plan with no steps is never met.
- A dependency whose only step is after-landing is not met while that step
  is open, and is met once it closes.

**Rejected.**
- **Met only when every step is closed, after-landing steps included.**
  Dependent work would wait until the dependency is deployed.
- **A row in the dependent plan saying its branches already hold the
  dependency's unfinished work.** An earlier design had this row, with a command
  to write it and one to withdraw it. It covered a dependency still in progress,
  which ready to land does not. It was removed because that case did not justify
  a verb, two row types, rules about who may write them, and a claim Ratchet
  cannot check. The row was also in the plan, so it was wrong in every checkout
  of the plan home whose branches lacked the work. Starting on a dependency that
  is still in progress is an early start, and the out-of-order flag (ORD-4)
  records it.
- **A key in the workspace file listing plans whose work the branches hold.**
  Ratchet never writes a tracked workspace file (DIS-7), and a reader of the
  plan would not see why a waiting plan started.

### ORD-10. A waiting plan is not a blocked step

**Requirement.** Status views show a waiting plan as waiting, with what it
waits on. They never show it as blocked, and a blocked report on a step never
makes its plan waiting.

**Reason.** Blocked is a worker's report that it cannot continue, with a reason
a user must read. Waiting is a fact Ratchet computes, and it ends without any
action when the dependency is met. If both looked the same, a user would look
for reasons that do not exist.

**Acceptance.** A plan waiting on another and a plan with a blocked step show
two different states in listing and JSON.

### ORD-11. Ratchet shows what waits on a plan

**Requirement.** The detail view of a plan lists every plan whose `depends_on`
names it and that is not finished, by title and ID, in path order. JSON
carries the same list.

**Reason.** Before changing or abandoning a plan, a user needs to know what is
waiting on it. Without this view, the user would have to read every plan's front
matter.

**Acceptance.** With plans B and C both after A, and C finished, the detail
view of A lists B and not C.

### ORD-12. A bad dependency is an error at the `depends_on` line

**Requirement.** The check command, and every listing, report each of these
at the line of the `depends_on` entry:
- an entry that names no plan in the scope
- a plan listed in its own `depends_on`
- an entry listed twice
- a cycle, with every plan in it named in order. Each entry that is in a cycle
  is reported, with the shortest cycle through it, so two cycles that share a
  plan are both named, and a plan that only leads into a cycle is not part of
  it. No cycle runs through a plan ID that two files have.

**Reason.** A self-entry is never met, so it would hold its plan forever and
nothing would say why. A cycle is reported and refuses a ready mark, because
none of its plans can start before another one of them is done. A repeated
entry does not affect the rule, but it is usually an edit that meant to name a
different plan.

**Acceptance.** Fixtures with each case report it at the right line. A cycle
of three plans names all three in the order the `depends_on` entries lead.

### ORD-13. Changing `depends_on` voids approval, and changing `priority` or `group` changes nothing

**Requirement.** `depends_on` is part of the plan's contract, the hash whose
change voids approval. `priority` and `group` are in neither of the ready
row's hashes, so changing them neither voids approval nor shows the plan as
edited. [status.md](status.md) defines both hashes (STA-9) and must agree with
this.

**Reason.** What a plan waits on is part of what was approved. Removing a
dependency lets work start that the approval assumed would wait. Priority ranks
plans, and users change it often. If a change flagged the plan, re-ranking
twenty ready plans would flag all twenty, and the flag would stop meaning
anything. Moving a plan to another group is the same kind of edit: it changes
how plans are arranged, not what any of them will do.

**Acceptance.**
- Editing `depends_on` on a ready plan voids its approval.
- Editing `priority` or `group` on a ready plan leaves it ready, with no
  edited flag.

## Priority and groups

### ORD-14. Priority has four fixed levels

**Requirement.** `priority` is one of `P0` (stop other work), `P1` (next),
`P2` (soon) and `P3` (someday). The front matter value must be one of these
exactly. On the command line the level is read without regard to case. A plan
with no priority sorts after `P3`. Listings sort by priority, then by path.
A filter for a level keeps that level and every higher one.

**Reason.** A user looking for urgent work across several projects filters by
level, and that works only if `P1` means the same in each project. Four levels
are enough to sort a list, and few enough that each has a plain meaning.

**Acceptance.**
- `priority: p1` in front matter is an error. `--priority p1` on the command
  line means `P1`.
- A list of plans at P2, none and P0 sorts as P0, P2, none.
- A filter for `P1` shows P0 and P1 plans and no others.

**Rejected.** Levels defined by each project: a filter across projects would be
meaningless.

### ORD-15. A plan's priority is its own, and changes nothing a start allows

**Requirement.** No view shows a priority a plan does not have in its front
matter. A plan that a P0 plan waits on keeps its own level. Priority never
changes whether a start is allowed, so a P0 plan with an unfinished
dependency is refused like any other. An agent proposes a level when it drafts
a plan, and the user approving the plan decides it. An agent proposing a level
also proposes one for each plan the new plan waits on that has none, since a
dependency with no level sorts after `P3` and is easy to miss.

**Reason.** An inherited priority was built once and removed before the work was
finished. A plan took the highest level of every open plan waiting on it, and
listings sorted by that. When a view displays the inherited level, it misstates
the plan's own front matter. When only the sort uses it, a P3 plan appears
beside P0 plans and nothing on the screen explains why. Inheritance was meant to
show that urgent work waits on a plan, and ORD-11 shows that instead.

**Acceptance.**
- A P3 plan that a P0 plan waits on is listed as P3 and sorts with the P3
  plans.
- A P0 plan waiting on an unfinished plan refuses a start.

**Rejected.** Inherited priority, for the reasons above.

### ORD-16. A group names a line of work, and listings are arranged by it

**Requirement.** The front matter key `group` is a short label naming the line
of work a plan belongs to, such as `billing` or `search-rewrite`. Listings show
each group's plans together under the group's name, groups in name order, and
plans with no group last. Within a group, plans sort as ORD-14 says. A filter
for a group shows only its plans. JSON carries each plan's group.

A group changes nothing else. It does not order plans, does not make one plan
wait on another, and does not change what a start allows. Plans in one group
can live in different folders, and a plan can depend on a plan in another
group.

The check command reports a group used by one plan when another group's name is
within two edits of it, folding case and separators, and names the near
match.

**Reason.** One plan home often has several independent lines of work written up
and in progress at once. A listing sorted only by priority and path mixes them,
and a user who wants the state of one line has to remember which plans belong to
it. A group keeps each line together, and a filter shows one line alone. A label
for a line of work was tried before and changed no behavior, because listings
showed it but neither grouped nor filtered by it.

The near-match check exists because a group is free text. A plan labeled
`biling` beside nine labeled `billing` would be in a group of its own, and
nothing else would report it.

**Acceptance.**
- Plans in groups `search` and `billing` and one with no group list as
  `billing`, then `search`, then the ungrouped plan.
- A filter for `billing` shows only the `billing` plans.
- One plan labeled `biling` beside plans labeled `billing` is reported by the
  check command, naming `billing`.
- Two plans in different groups, one depending on the other, are ordered by
  the dependency alone.

**Rejected.**
- **Subfolders as groups.** This was considered because moving a plan does not
  change its IDs (ID-1). But a plan would have to move to join a group, and a
  plan home already uses folders for other things, such as one per project and
  one for finished plans.
- **A group that holds starts, as if every plan in it waited on the one
  before.** `depends_on` already says that, and two ways to say it would
  disagree.

### ORD-17. The library can change a plan's priority

**Requirement.** The engine (ENG-2) has a call that sets a plan's `priority` to
one of the four levels, or removes it. It follows CON-1 and FMT-12:
- with a `priority` line, it replaces the value and keeps the rest of the line,
  such as a comment
- without one, it adds the line after `plan`
- to remove the level, it removes the line
- when the plan already has that level, it writes nothing.

It appends no row, and works on a plan in any state, including one that a run
holds (RUN-15). It refuses a plan whose front matter has an error, and one with
no `plan` key. It also refuses a change that it cannot make by lines, such as
removing a value that is written below its key (FMT-12).

There is no command for it.

**Reason.** Boss lets the user change a priority on a screen, and it writes to
no plan itself. If it did, it would need its own copy of the rules for a write.
A user or an agent at a command line edits the line as text
([out-of-scope.md](out-of-scope.md)).

A row is not needed because the priority changes nothing approved (ORD-13), and
git shows who changed it.

**Acceptance.**
- `priority: P2 # after the audit` set to P0 becomes
  `priority: P0 # after the audit`, and no other byte changes.
- On a ready plan without a priority, setting P1 adds one line after `plan`, and
  the plan stays ready with no edited flag. Removing it again gives the original
  file.
- Setting the level that the plan has leaves the file's modification time.

## What this leaves out

- **Conditional dependencies**, such as waiting on a plan only in one
  environment. They stay in the plan's prose, where a user reads them.
  Ratchet reads only `depends_on`.
- **Order between steps of different plans.** A dependency is on a whole plan.
  A plan that needs only part of another is split, or waits on all of it.
