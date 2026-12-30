# Status

Every status Ratchet reports is computed from two things in the plan file: the
checkbox marks on its todos and the rows in its record. Nothing else holds
state. This document defines the rows, how a step's and a plan's status are
computed from them, the hash that ties approval to text, and the views that
show the result.

## The rows

### STA-1. Every row has the same four common fields

**Requirement.** Every row has these fields, written in this order before any
other:

| Field | Meaning |
| --- | --- |
| `at` | When the row was written, or on a `gate` row, when the command ended. UTC, ISO 8601, to the second |
| `event` | One of the events in STA-2 |
| `by` | `user`, `agent` or `ratchet`: who ran the command that wrote the row (STA-3) |
| `via` | Optional. The name of the tool that ran the command for a user or an agent, such as `boss` |

The events in STA-2 and their fields are a closed set. A row with an unknown
event, an unknown field, or a missing required field is an error at the row's
line, and the plan is unreadable until it is fixed (FMT-11). A field whose
value is a map, such as `before`, is written with its keys sorted.

The order of rows in the file is the order they happened in. `at` is for
display, and status never sorts rows by it. Reuse compares the times of gate
rows, only to refuse a pass whose run overlapped a failure (GATE-7).

**Reason.** A closed set means Ratchet reports a typo in a hand-edited row at
its line. Ignoring a row that Ratchet does not understand would compute a status
from part of the evidence. An older Ratchet never reads an event it does not
know, because a Ratchet that writes a newer event raises the file's version in
the same write (FMT-13), and the older one then refuses the whole file.

Status uses file order because clocks disagree. Two machines that append to
copies of one plan home can write rows whose times are out of order when the
copies are merged, and every reader sees the same file order.

**Acceptance.**
- A row with `"event":"closed"` (not `close`) makes the plan unreadable, and the
  error names the row's line.
- A `gate` row with an extra field `"note"` is an error at its line.
- Two rows whose `at` values are out of order are read in file order, and the
  status follows the later line.

**Rejected.** Ignoring unknown events and fields for forward compatibility. The
version raise already keeps an older Ratchet from misreading a newer file, and
ignoring rows within one version only hides typos.

### STA-2. The events

**Requirement.** These are every event a row can hold. "Step fields" means
`step` (the step's ID) and `title` (the step's full heading text when the row
was written). Each step row carries both, so a row whose step has since been
retitled can be shown with the title it had (ID-5).

| Event | Who writes it | Fields after the common four |
| --- | --- | --- |
| `ready` | user, agent | `contract` and `text`: the plan's two hashes (STA-9) |
| `start` | ratchet | step fields; `trees`: a map of each of the plan's repositories to its fingerprint (GATE-8), or `null` for one that could not be taken. Written once per step, at its first start |
| `unready` | user, agent | `reason`: optional text |
| `gate` | ratchet | step fields; `run`, `repo`, `dir`; `exit`; `ended`, only when `exit` is `null`; `ms`; `before` and `after`: maps of repository name to fingerprint (GATE-8), or `null` for one that could not be taken |
| `close` | ratchet | step fields; `relied`: the gate passes the close relied on, each as `run`, `repo`, `dir`, the `step` and `at` of its `gate` row, and `reused`, true when the command did not run for this close; `trees`: the map of fingerprints at the close; `acks`: the ack names it counted |
| `checked` | ratchet | step fields; `relied` and `trees`, as in `close`. Written when `ratchet done` on the step finds its gate passing and an ack missing (AGC-3) |
| `reopen` | user, agent, ratchet | step fields; `reason`: text; `run`: the failing command, when a gate re-run caused it (GATE-14) |
| `ack` | user, agent | step fields; `ack`: the name; `channel`: one of `cli`, `prompt`, `relay`, `tool` |
| `block` | user, agent | step fields; `reason`: text; `kind`: `impossible` or `unnecessary`, only on a row a run wrote from an executor's blocked ending ([runs-and-executors.md](runs-and-executors.md), RUN-5) |
| `unblock` | user, agent | step fields; `note`: optional text |
| `skip` | user, agent | step fields; `todo`: the todo's ID; `text`: the todo's text; `reason`: text |
| `out_of_order` | user, agent | step fields; `todo`: the todo's ID; `steps`: IDs of the steps it was started ahead of; `plans`: IDs of the dependencies not met at the time |
| `park` | user, agent | `reason`: text |
| `unpark` | user, agent | `note`: optional text |

A row written by a role the table does not list for its event is an error at its
line. A `gate` row records every run, pass or fail, except those of
`ratchet plan verify` (GATE-14). `exit` is the command's exit code, or `null`
when it did not exit on its own, and `ended` then says why: `timed-out`,
`killed` by a signal Ratchet did not send, or `not-started`. `killed` is for a
signal that ends the shell that leads the command's group, such as `KILL` sent
to the group. A signal that shell catches, or one that ends only the command,
gives an exit code (GATE-2). A command the
caller canceled writes no row, because it neither passed nor failed. Nor does
one that exited 0 when the cancel kept git from taking a second fingerprint,
because it cannot be said to have done either (GATE-2). The rows of the other
commands that had ended are written. A row records a pass when
`exit` is 0 and each repository has the same value in `before` and `after`, two
`null` values included. Every other row records a failure.

In the rows of a gate and of a close, `before`, `after` and `trees` each hold
every repository that any command of the step's gate runs in. The `trees` of a
`start` row holds every repository of the plan. A start waits for the
fingerprint of a repository as long as that repository's gate timeout, and 2
minutes where none is set, since the 20 minutes that a gate has by default is
too long to hold up a todo. It takes each fingerprint before the write, holding
no lock, and one that it cannot take is `null` and is said in a note. A
repository that the plan's `repos` gains while the fingerprints are taken is
fingerprinted too, three times at most, and after that it is `null`.

The `channel` values mean:
- `cli`: a user ran the ack verb directly.
- `prompt`: an agent ran it after a user approved Claude Code's permission
  prompt.
- `relay`: an agent ran it to pass on what a user said, with no prompt.
- `tool`: another tool ran it on a user's action. `via` names the tool.

Agents in a session and other tools write `ack`, `ready`, `unready`,
`out_of_order`, `park`, `unpark` and `reopen` rows only outside a run. The
refusals are in [ordering.md](ordering.md) (ORD-4), STA-7, and
[runs-and-executors.md](runs-and-executors.md).

A value that says nothing is an error at its line too: an optional text field
that is present and empty, an empty `step` or `reason`, a negative `ms`, an `at`
of zero, a `\u` escape of half a surrogate pair, and a `tool` channel with no
`via`. Ratchet writes none of these, and refuses to write a row that it would
not read back as it is.

No row records starting, finishing or resetting a todo. Those are checkbox
marks. The one exception is the `start` row, written the first time any todo of
a step is started, which holds the step's starting point for a sweep (GATE-13).
A start succeeds even when a fingerprint cannot be taken. A skip also writes a
`skip` row, because its reason has nowhere else to go (FMT-7).

**Reason.** Each event exists because some status or check needs it, and one
table lists them all so that every later document adds to one place. Every event
is implementation state (P1 in [overview.md](overview.md#objectives)). What a
run was doing, such as a question it asked or why an attempt failed, is the
run's own state and stays in its log (P2, P3).

The `relied` list on a close identifies the runs that proved the step, so a
reader can find their `gate` rows and `check` can confirm that the close was
earned (STA-14). GATE-7 compares the `before` and `after` maps.

**Acceptance.**
- A test writes and reads one row of each event and compares every field.
- A `close` or `checked` row with `"by":"agent"` is an error at its line.
- An agent's first start in a step writes a `start` row with `"by":"ratchet"`.
- A gate killed by its timeout records `"exit":null` and `"ended":"timed-out"`,
  and counts as a failure.
- A close canceled while its gate runs writes no row for that command, and an
  earlier pass and ack still count.

**Rejected.** A row for each todo transition. A checkbox already says what a
reader of Markdown expects, and a row for each tick would grow the record by
dozens of rows per step and add nothing a status needs. The cost is that the
record does not say when a todo was started.

### STA-3. `by` says who ran the command, and it is self-reported

**Requirement.** Ratchet sets `by` itself on every row:
- `ratchet` for every row Ratchet writes on its own judgment: `start`, `gate`,
  `checked` and `close` rows, and a reopen caused by a failed gate re-run.
- `agent` when the process runs under an agent: the environment variable
  `CLAUDECODE` is set, `RATCHET_BY=agent` is set, or Ratchet's own run loop
  wrote the row for an executor.
- `user` when standard input is a terminal and neither variable is set.
- `agent` in every other case.

A tool acting on a user's click passes `--by user` and `--via <name>`.
`--by` accepts only `user` or `agent`, and it wins over the environment, so
a tool started from inside an agent's session can still record a user's
click.

Ratchet also sets `channel` on an `ack` row. It cannot see a permission prompt,
so it infers the channel:
- `tool` when `--via` is given
- `prompt` when `by` is `agent`, `CLAUDECODE` is set, and Claude Code's
  settings that apply to the working directory hold Ratchet's `ask` rule for
  the ack verb (see [overview.md](overview.md#the-ack-channel))
- `relay` for any other agent
- `cli` for a user.

The rule is `Bash(ratchet plan append ack:*)` in `permissions.ask`. The settings
read are the user's `settings.json`, in `$CLAUDE_CONFIG_DIR` or `~/.claude`, and
the `.claude/settings.json` and `.claude/settings.local.json` of the working
directory and of each folder above it, other than the home folder. A file that
cannot be read or is not JSON holds no rule. Managed settings are not read, so a
rule installed only there is recorded as a `relay`, which claims less. That
Claude Code reads the files of the folders above is assumed, not measured.

**Reason.** Ratchet cannot know who is at the keyboard, and the command does not
show it either, because users and agents both run commands such as marking a
plan ready. Claude Code sets `CLAUDECODE` in the shells it runs commands in, and
an agent's shell has no terminal on standard input. Both were checked in a
Claude Code session. Other harnesses set `RATCHET_BY=agent`, and `ratchet doc`
says so.

When nothing marks the caller, the default is `agent`. A user recorded as an
agent misleads no one, while an agent recorded as a user makes the record claim
that a user acted.

`by` is a claim, like `channel` ([overview.md](overview.md#the-ack-channel)):
any process can set the flag or clear the variables. The field is there to read
in an audit. Ratchet's decisions depend on it in three places only: the check
that each event's `by` is one the table in STA-2 allows, the events a run's hold
refuses to an agent (RUN-2), and the settings only a user may loosen (AGC-21). A
`prompt` channel says the rule was installed, not that a user saw the prompt.

One case is recorded wrongly. A user in a Claude Code session can run a shell
command directly with a leading `!`. In one measured case that command had
`CLAUDECODE=1` set, as an agent's commands do, so its rows say `agent`. A user
who means to act as the user there adds `--by user` (AGC-21).

**Acceptance.**
- With `CLAUDECODE=1` in the environment and standard input a terminal, a
  `ready` row has `"by":"agent"`.
- With no variable set and standard input from a pipe, `"by":"agent"`.
- With no variable set and a terminal, `"by":"user"`.
- `--by user --via boss` writes both fields. `--by ratchet` is refused.

**Rejected.**
- **Recording a name, such as git's `user.name`.** It is as self-reported as a
  role, and git already records who made each commit in the plan home.
- **Defaulting to `user`.** An agent that nothing marked would be recorded as a
  user.

## Step status

### STA-4. A step's status is computed from its todos and its rows

**Requirement.** A step's rows are the rows whose `step` is the step's current
ID. Its status is the first of these that applies:

| Status | When |
| --- | --- |
| closed | Its latest `close` row has no later `reopen` row, and that close is backed (STA-14) |
| waiting for acks | Every todo is done or skipped, the step's latest `checked` row counts (below) and is backed (STA-14), its `relied` covers every gate command the step now has, and at least one ack the step names is not given |
| working | Any todo is in progress or done, or any row names the step |
| open | Otherwise |

JSON writes the four as `closed`, `waiting-for-acks`, `working` and `open`.

Each status also carries these, where they apply:
- blocked, with the reason, while the step has a `block` row and no later
  `unblock` row or backed `close` row.
- reopened, with the reason, while its latest `reopen` row has no later
  backed `close` row.
- started ahead, while an `out_of_order` row names the step and any step or
  plan it lists is still not closed or not met as a dependency (ORD-4, ORD-9).
  A listed step that the plan no longer has counts as not closed, and a listed
  plan that cannot be found counts as not met, so the marker stays. A retitled
  step's old ID is never closed again, so a marker that lists it stays for
  good.
- closed, with open todos, when the step is closed and a todo in it is
  open or in progress. The check command reports each such todo at its line.

Starting, finishing, resetting or skipping a todo in a closed step is refused,
unless the command names a todo and would change nothing (FMT-8), or is a
`ratchet skip` that adds the missing `skip` row of a `[-]` todo (FMT-7), and the
refusal says the step must be reopened first. A user, an agent in a session, or
Ratchet reopens a step (see [overview.md](overview.md#who-may-do-what)). A block
on a closed step is refused the same way. A reopen needs a reason, and is
refused on a step that is not closed and has no `checked` row that counts
(below). A reopen of a step waiting for acks is how a user turns the work down.
It voids the `checked` row and any ack already given, and leaves the gate's
passes, which `ratchet done` reuses only while they still hold (GATE-7).

An `ack` or `checked` row counts only when it comes after the step's latest
`reopen` row and after its latest `gate` row that records a failure. An ack is
given when a row for it counts. After a reopen or a failure the work is about to
change, and both rows describe the earlier work.

Known limit: a todo reset on a step waiting for acks, or added to it by hand,
and then finished, makes the step wait again on the same `checked` row, because
no row records a todo change. The last ack still checks the gate against the
files as they are then (GATE-5).

**Reason.** A step leaves closed only when a row says so, and never through an
edit to its todos or to the plan's gates. The row is a `reopen`, written by a
user, by an agent in a session, or by Ratchet when a gate re-run fails, or a
later `close` that is not backed. If an edit to the file could do it, an agent could undo a close by resetting one todo,
and one command added to the plan's gates would undo every close in the plan at
once, with no row saying why. ORD-5 likewise keeps one event from undoing a
whole plan.

A `close` row that is not backed, below a backed one, moves the step out of
closed because the latest close decides. Ratchet writes no close on a closed
step (FMT-8), so such a row comes from a hand edit or a merge of two copies.
Closing the step again clears it (STA-14).

An agent may reopen because the usual reason is a review that asks for a fix,
and the agent is the one making the fix. A reopen undoes no proof: the step's
gates are checked again and its acks must be given again, so nothing can close
on the earlier approval.

Todo changes in a closed step are refused so that a fix made after a close goes
through a reopen and its gates are checked again
([overview.md](overview.md#the-loop)). Ratchet cannot refuse a todo added to a
closed step by editing the file, so it shows and reports it. Such an edit also
changes the plan's text, so a ready plan shows edited since ready (STA-9).

The `checked` row records that the step was said to be done while its gate
passed. Gate rows alone cannot show that, because `ratchet gate` writes them
before the work is finished, and a step with no gate command has none.

"Waiting for acks" is computed from rows alone, without taking a fingerprint
(STA-12), so the pass it reports is the recorded one. GATE-5 checks that the
pass still holds when the last ack arrives.

**Acceptance.**
- Resetting a todo in a closed step is refused, naming reopen.
- A todo added by hand to a closed step leaves the step closed, the listing
  shows "closed, with open todos", and the check command reports the todo's
  line.
- A step whose todos are done and whose gate passed, with `tearout-matched`
  missing, is waiting for acks and names `tearout-matched`.
- After a reopen, an ack given before it does not count, and the step needs
  the ack again.
- A step with an ack is closed, then reopened with nothing changed. It shows
  working, not waiting for acks, until `ratchet done` is run on it. The same
  holds when the step has no gate command.
- A step with an ack whose todos are all done, after `ratchet gate` passes and
  before `ratchet done`, shows working.
- An ack is given, and a gate of the step then fails. After the fix, the step
  needs the ack again.
- A `block` row followed by an `unblock` row leaves the step not blocked.

**Rejected.**
- **Computing "waiting for acks" from gate rows.** A step could ask for an ack
  before anyone said it was done, and a step that reused another step's pass has
  no gate row of its own.
- **A stored state per step, updated on each transition.** Such a field stops
  matching its evidence ([overview.md](overview.md#the-record)).
- **Keeping acks across a reopen.** The user would not have judged the changed
  work.

### STA-5. Rows that name no current step are shown as detached

**Requirement.** Rows whose `step` matches no step in the plan are grouped by
that ID and shown under the plan as detached, with the `title` from the latest
of them. They count toward no step's status (ID-5).

**Reason.** A retitled step has a new ID, so its old rows stop matching. ID-5
says why they are shown instead of moved or dropped.

**Acceptance.** A plan whose record has rows for `s-111111`, which no step
has, lists one detached group titled with the latest row's `title`.

## Plan status

### STA-6. A plan's status is computed as two values, approval and work, and shown as one word

**Requirement.** A plan's status is two values, computed separately.

Approval is one of:

| Approval | When |
| --- | --- |
| draft | No `ready` row, or the latest `ready` row is followed by an `unready` row |
| changed since ready | The latest `ready` row's `contract` hash differs from the plan's contract hash now (STA-9) |
| edited since ready | The `contract` hashes match and the `text` hashes differ |
| ready | Both hashes match |

The first row that applies wins, in the order written. "Ready" and "edited
since ready" both count as approved. "Draft" and "changed since ready" do not.

Work is one of:

| Work | When |
| --- | --- |
| parked | The latest `park` row has no later `unpark` row |
| finished | Every step is closed (STA-4), and no finding of the plan's own shows that a step or todo may be missing, or that a todo in a closed step is open (ORD-9). A plan with no steps is never finished |
| started | Any todo is not open, any step row exists, or every step is closed and such a finding keeps the plan from being finished |
| not started | Otherwise |

The first row that applies wins, in the order written. Alongside both, a plan
reports:
- waiting, with each dependency not met: its title, ID, and steps closed out
  of the steps before landing (ORD-9)
- ready to land: every step above the first after-landing step is closed
  (ORD-6). A plan with no steps is not ready to land, and neither is one with a
  finding that ORD-9 names. A plan whose first step is after-landing is ready
  to land, and still meets no dependency until it is finished (ORD-9)
- the count of blocked steps, steps started
  ahead, and detached groups.

Text views show the two values as one word from this list, the first that
applies, and add a flag only for what is out of the ordinary:

| Word | When |
| --- | --- |
| parked | work is parked |
| finished | work is finished |
| working | work is started |
| ready | approval is ready or edited since ready |
| draft | otherwise |

| Flag | When |
| --- | --- |
| never approved | working, and approval is draft |
| changed since approval | approval is changed since ready |
| edited since approval | approval is edited since ready |
| waiting on ... | the plan is waiting. The flag lists every dependency with its count |
| ready to land | working, ready to land, and the plan has an after-landing step |
| N blocked, N started ahead, N detached | the count is not zero |
| run in progress | a run on this machine holds the plan (RUN-2) |

JSON carries both values and every fact above, and no word or flag (STA-13).

**Reason.** Approval and work are independent facts. A plan can be started and
unapproved at once, and that case matters most, because it is work under way on
text nobody approved. A single stored value has to pick one of the two.

Text views show one word so that a user reading a listing does not have to
combine two columns. The word follows the plan's life, from draft to ready to
working to finished, and a flag marks anything that needs a user's attention, so
a healthy plan shows no flag. A tool that draws its own view, such as Boss,
reads both values from JSON and can draw them the same way.

Approval has two levels of change because a plan is edited while it is worked.
Agents write findings and decisions into the plan, and reword todos to match
what was done. If every such edit voided approval, every worked plan would need
marking ready again, and a run would stop for each note. So only a change to
what a run trusts voids approval: the gates, the acks, the files, the
dependencies, and which steps exist (STA-9). Any other edit shows a flag and
leaves the plan approved.

A run refuses unless the plan is approved, and a session prints its note when a
start moves a plan from not started to started while it is not approved (ORD-7).
Waiting is a flag, not a word, because it clears with no one acting when the
dependency is met (ORD-10).

**Acceptance.**
- A plan marked ready, then edited in one step's prose, shows `ready` with
  "edited since approval".
- A plan marked ready, then given a new gate command, is changed since ready,
  and a run refuses it.
- A plan marked ready and then `unready` shows `draft`.
- A started plan with no ready row shows `working` with "never approved".
- A plan with steps 1 and 2 closed and step 3 after-landing and open shows
  `working` with "ready to land".
- A plan waiting on one dependency shows its work word with "waiting on" the
  dependency's title and "2 of 3".

**Rejected.**
- **Two columns, one per value.** A reader has to combine them, and most
  combinations are normal and need no attention.
- **One stored status field.** It cannot represent "started" and "unapproved" at
  once, and it drifts from its evidence. One that was tried kept reading `ready`
  after the plan was edited.
- **One hash, where any edit voids approval.** Notes and reworded todos would
  void it constantly.

### STA-7. A parked plan is set aside, and nothing about it is lost

**Requirement.** `ratchet plan append park <plan> -m <reason>` appends a
`park` row, and `ratchet plan append unpark <plan>` an `unpark` row. While a plan is parked:
- every change to its work is refused, naming the park row's reason and
  `ratchet plan append unpark`: starting, finishing, skipping or resetting a
  todo, a close, an ack, a block or unblock, a reopen, and running its gates
  with `ratchet gate`, which appends gate rows
- it does not meet any dependency, and a plan waiting on it says the
  dependency is parked, with the reason
- default listings leave it out and count it, as they do finished plans
  (STA-10).

Marking a plan ready or unready, parking a parked plan, `ratchet plan verify`,
which appends no row (GATE-14), and every read are not refused. The out-of-order
flag (ORD-4) does not override a park: unparking is the only way to start work
again. A user or an agent in a session can park and unpark. A run cannot.

**Reason.** Plans are abandoned. In one plan home, two were set aside, each with
a note at the top saying why. Without a way to record this, an abandoned plan
reads as not started forever, and every plan that depends on it waits forever
with nothing saying why. A row keeps the reason in the record and leaves the
plan's history as it was.

A parked plan meets no dependency, even when its steps before landing are all
closed, because parking says its work is set aside. The waiting plan's message
mentions the park so that the user can decide whether to remove the dependency
or unpark the plan.

Ratchet refuses every change to a parked plan's work, and not only a start, so
that the work does not change while it is parked. `ratchet gate` is refused too,
because a failure it records can change a step's status.

**Acceptance.**
- Starting a todo in a parked plan is refused, naming the reason. So are an
  ack, a skip and `ratchet done` on a step.
- `ratchet plan verify` on a parked plan reports as usual and appends no row.
- A plan depending on a parked plan reports the dependency as parked, with its
  reason.
- `ratchet list` without a flag does not show a parked plan and counts it.
  With the flag that shows all, it shows it as parked.

**Rejected.**
- **Deleting an abandoned plan.** Its decisions and record are the evidence of
  why it was abandoned.
- **Counting a parked plan as finished for its dependents.** They would start on
  work that was never done.

### STA-8. Where a plan sits in the plan home means nothing to its status

**Requirement.** A plan's folder never affects its status. A finished plan in
the same folder as open ones is finished, and an open plan in a folder named
for finished work is open. The check command reports an open plan in a folder
whose name is `done` or `finished`, naming the folder (STA-15).

**Reason.** Status comes from the record (STA-6). Filing finished plans in a
folder stays possible, because moving a plan changes no ID (ID-1). One plan home
had a convention of filing them into `done/`, and a check that the convention
held. Ratchet's check command reports an open plan in such a folder, which finds
a plan that was filed too early.

**Acceptance.** An open plan under `done/` reports its open steps as usual,
and the check command reports it, naming the folder, and exits 1.

## The ready hash

### STA-9. A ready row holds two hashes: the contract a run trusts, and the text

**Requirement.** `ratchet plan append ready` is refused when the plan's own
file has a finding of `ratchet check` (AGC-22) that makes the contract, the
gates, the dependencies or the todo counts unreliable: `unreadable-plan`,
`bad-row`, `unreadable-block`, `block-outside-step`, `duplicate-plan-id`,
`unknown-mark`, `skip-missing`, `after-landing-order`, `dependency-unknown`,
`dependency-self` or `dependency-cycle`. The refusal lists each finding. A plan
that cannot be read at all, which is one with an `unreadable-plan` finding, is
refused as `unreadable-plan`, and otherwise the code is `plan-has-findings`. So
a plan whose errors are all bad rows is refused as `plan-has-findings`. Each of
these findings is cleared by editing the plan or by an ordinary command, such
as a `skip` with a reason.

Other findings do not refuse it. A close that is not backed stays in the
append-only record, and its step is simply not closed (STA-14). Closing the step
again clears the finding, and a run has to be able to do that. A group name near
another, a repeated `depends_on` entry and the rest change nothing a run relies
on. A finding in another file, such as a workspace file, does not refuse it
either, and neither does the result of a sweep (GATE-13).

A step with no gate command and no ack is allowed, and the command names each
such step in its output, since that step closes on `done` alone.

A `ready` row holds two hashes of the parsed plan, `contract` and `text`. Each
is the SHA-256 of a canonical form, written as `h1-` followed by all 64 hex
digits. A canonical form is a JSON document encoded as RFC 8785 says, which
fixes the order of keys, the escapes in strings and the form of numbers, and
leaves out whitespace.

The contract's canonical form is an object with two keys:

- `front`: the front matter as an object of parsed values, leaving out
  `ratchet`, `plan`, `priority` and `group`. YAML comments and layout are not
  part of a parsed value. Each `depends_on` entry is its text (ORD-8).
- `steps`: a list with one entry per step, in file order, each the parsed YAML
  value of the step's `ratchet` block, or `null` for a step with none. A block
  that has an error (FMT-10) is an object with one key, `unreadable`, whose
  value is the block's exact lines. So a typo in a gate of a ready plan makes it
  changed since ready, and fixing the typo makes it ready again. A step with two
  blocks has the lines of both here, in file order, and each block has its own
  lines in the text form below.

A YAML mapping is a JSON object, a sequence is a list, and a string or null is
the same JSON value. A boolean is a scalar written `true` or `false`. An integer
is one written in plain decimal digits, after `-` when it is negative, from
-(2^53 - 1) to 2^53 - 1, the range that RFC 8785's appendix B gives for whole
numbers. Every other scalar, including `True`, `0127` and `0x1F`, is a string
holding its text, which for a quoted or block scalar is the text it stands for.
A block with no content is `null`, as for a step with no block.

`unreadable` is one string, with the lines of the blocks one after another. A
block above the first step is an error of every step (FMT-10), so each entry of
`steps` is then `unreadable`, with the lines of the blocks above the first step
followed by those of the step's own.

Exact lines are a block's lines without the indentation and the `>` markers of
the list items and block quotes it is inside, each ended by a line feed. A code
block's are its content as CommonMark reads it, so the fences, the indentation
of the opening fence and the 4 columns of an indented block are left out. A
fenced block whose one line is empty has no lines, because Prettier 3.10.3
writes that line into an empty fence.

The text's canonical form is an object with one key, `blocks`: a flat list of
every block from the end of the front matter to the record's heading, that
heading not included, except the Decisions section (FMT-5), in the order the
blocks start in the file. The record's heading is the level-2 `Record` heading
that the record block is under, or one that is the last block of the file,
which the first record write can use. A Decisions section is left out with its
heading, and so is a second one. Each is an object with `kind`, `depth`, the number of
list items and block quotes the block is inside, not counting itself, so a
top-level item has depth 0, and these keys:

| `kind` | Other keys |
| --- | --- |
| `heading` | `level`, 1 to 6, whichever syntax wrote it, and `inline` |
| `paragraph` | `inline` |
| `list` | `ordered`, a boolean, and when it is true, `start`, the first number. The marker character is left out |
| `item` | `todo`, true only for a todo (FMT-5, FMT-6), and `inline`, the content of its first block when that is a paragraph, or an empty list. That paragraph has no entry of its own. For a todo, the checkbox and the space after it are left out. In any other item they are text |
| `table` | `align`, a list with `left`, `center`, `right` or `none` for each column, and `rows`, a list of rows, the header first, each a list of cells, each a list of inline nodes, and then, for a row with more cells than the header, one string (below) |
| `step` | `value`, as in `steps` above. Every fenced block with the info string `ratchet` is one, in a step or not |
| `code` | `info`, the info string (below), empty for an indented block, and `text`, its exact lines |
| `quote`, `break` | none |
| `html` | `source`, its exact lines |

In `info`, backslash escapes and entities are resolved. Each run of characters
with Unicode's `White_Space` property, a no-break space included, is one space,
and there is none at either end. It is not put in NFC.

A table has as many columns as its header, and a row's cells beyond them are
not shown. They are in the hash all the same, because an unescaped `|` in a code
span ends a cell, and the rest of a command would otherwise change unseen. The
string is their source text, split at the pipes that have no `\` before them,
each part in NFC with its runs of blanks as one space and none at its ends,
joined by `|`. The empty cells at the end and the row's closing pipe are left
out, so that realigning the table keeps the hash. When only empty cells are
left, there is no string. Being source, the string changes when a formatter
respells the markup in it, as Prettier turns `*a*` there into `_a_`, so
formatting such a table shows the plan as edited.

`inline` is a list of nodes: the parsed tree of the block's text, not its
source. Each node is an object with `kind` and these keys:

| `kind` | Other keys |
| --- | --- |
| `text` | `text` |
| `emphasis`, `strong`, `strikethrough` | `children`, a list of nodes |
| `code` | `text` |
| `link` | `target`, `title`, empty when there is none, and `children` |
| `image` | `target`, `title` and `alt` |
| `html` | `source` |

Neighboring text nodes are joined into one. A line break of either kind is a
space. In an `html` node's `source`, a line ending with the blanks around it is
one space, so that rewrapping a paragraph through a tag keeps the hash. Every
string in `inline` except `target` and `source` is in Unicode NFC, with every
run of characters that have Unicode's `White_Space` property replaced by one
space. When the first node of an `inline` list is a text node, a space at its
start is removed, and when the last node is one, a space at its end is. A text
node left empty is dropped. Escapes and entities are resolved, so `\*` is the
text `*`, and a `target` is otherwise as written, with no percent-encoding
added. The spaces at the start and end are removed only from an `inline` list
itself, not from the `children` of a node. A reference link is a `link` or
`image` with the target its definition gives, and the definition has no entry.
A list item's first block, whose inline content the item holds, is its first
one that is not a definition. An autolink is a `link` whose one child is its
text, with `mailto:` before an email address in its target. An `alt` is the
rendered text of the image's description, with inline markup removed. The
parser reads CommonMark 0.31.2 with GitHub's tables and strikethrough, and no
other extension.

A `step` node holds the value of its one block. A block outside any step is
read as a step's block is, and one above the first step is `unreadable`. A
block in the Decisions section is not one, above the first step too.

Nothing else of the source is in the text form. A link reference definition
that no link uses, a second definition of a label, and the link targets and HTML
inside an image's description are left out, because none of them is shown.

The record and the Decisions section are never part of either hash, with one
exception: a link reference definition in the Decisions section still gives its
target to a link outside it, and that target is in the text hash because the
link points there. A file with text that is not valid UTF-8 is unreadable
(FMT-10), so it has no hashes.

**Reason.** The two hashes answer two questions. The contract hash says whether
a run may still trust the approval. It covers the gates that prove each step,
the acks that stop it, the files it may change or read, the dependencies, and
which steps exist in what order, and changing any of those voids approval
(STA-6). The text hash says whether anything else a user approved has changed. A
change there is shown, and approval stands.

A step's title and its todos are in the text, not the contract, because agents
reword both while working. A new todo in an existing step is new work that the
approval did not see, but the step's gates still have to pass before it closes,
so the contract still holds. Adding or removing a step changes the contract,
because a new step brings gates of its own, or none, and a removed one takes its
gates away.

The Decisions section is in neither hash, so that an agent can record a finding
or a change of plan there while working without causing a flag.

What both hashes leave out, and why:
- Checkbox marks, the record, and the `ratchet` and `plan` keys are what
  Ratchet writes (FMT-12). Each of them is written while the plan is worked,
  so including any would flag every worked plan.
- `priority` and `group` arrange plans among each other (ORD-13).
- YAML comments, such as a dependency's title beside its ID (ORD-8), and the
  layout of YAML say nothing about what the plan does.
- How the Markdown is spelled. Prettier 3.3.3 with prose wrapping on was run
  over a fixture plan. Besides rewrapping lines, it changed `*em*` to `_em_`,
  `__strong__` to `**strong**`, `*` and `+` list markers to `-` and `*`, `1)` to
  `1.`, a setext heading to `#`, and the padding of a table. A project may still
  run such a formatter over its plans (FMT-14), and a hash of the source would
  flag each of them. IDs ignore line breaks for the same reason (ID-3).

What it keeps, and why:
- Link and image targets. A link to a design document that now points at a
  different document is a change to the plan.
- Emphasis and code spans, by kind. Marking a word as code or as emphasis can
  change what a sentence asks for.
- The exact lines of code blocks. Indentation and line breaks carry meaning in
  code and in shell commands.
- Nesting depth. A todo moved under another item changes the plan's shape.

The full 64 digits are kept because the hash is the evidence of what was
approved. A shorter prefix, such as 8 digits, is 32 bits, and an edit that
matches it can be found by trying variations of one sentence.

The `h1-` prefix identifies these canonical forms. A later version of Ratchet
that changes a form writes `h2-` and still computes `h1` to compare earlier
rows, so a change to a form does not void every approval (FMT-13).

**Acceptance.** Each of these edits to a ready plan makes it changed since
ready:
- a step's `gates`, `acks`, `files` or `after_landing`
- a YAML error in a step's block, until it is fixed
- front matter `gates` or `repos`
- adding, removing or replacing a `depends_on` entry
- adding or removing a step
- moving a step past one whose `ratchet` block differs from its own.

Each of these makes it edited since ready:
- a word of prose, a step title, or a todo's words
- adding a todo to an existing step
- a link's target
- a word changed from plain text to a code span
- one line inside a fenced code block that is not a step block, including its
  indentation
- moving a todo to a deeper level of nesting
- moving a step past one with an identical `ratchet` block, or past one with no
  block when it has none either.

Each of these leaves it ready, with no flag:
- adding, changing or removing text in the Decisions section, except a link
  reference definition that a link outside it uses
- every kind of Ratchet write: start, finish, skip, reset, a record append,
  the first record write, adding the plan's keys, and raising the version
- changing `priority` or `group`
- changing a YAML comment in front matter or a step block
- rewrapping a paragraph or a todo over different lines
- formatting the plan with prettier, prose wrapping on and
  `embeddedLanguageFormatting` `off`, and with Ratchet's formatter (FMT-14),
  except where it respells markup in a table row's extra cells, which are
  hashed as source.

A fixed fixture plan gives a fixed hash, pinned by a test with the value
written out. A property test applies every kind of Ratchet write to generated
plans and checks the hash is unchanged.

**Rejected.**
- **One hash over the whole plan.** An earlier version of this document had one.
  Every note an agent wrote into the plan voided approval, so a worked plan
  needed marking ready again after each.
- **A hash of the step titles in the contract.** Rewording a title would void
  approval, and titles are reworded as often as prose.
- **Flagging edits to the Decisions section.** Notes there are expected, and
  users stop reading a flag that appears on every plan in progress.
- **The raw bytes of the file above the record.** A comment fix, a rewrap, or
  Ratchet adding the plan's ID would each void an approval.
- **The source text of each block, with whitespace normalized.** Prettier
  changes emphasis and list markers when it formats, as measured above.
- **The rendered text.** It drops link targets and emphasis.
- **Normalizing whitespace everywhere, code included.** A change to a command's
  indentation or line breaks could change what it does and still match.

## Views

### STA-10. The overview lists every plan in the scope on one line each

**Requirement.** `ratchet list` shows each plan in the scope (DIS-1) on one
line: its priority, path, title, its word and flags (STA-6), and steps closed
out of total. A flag for waiting names each dependency by title.

Plans are arranged by group (ORD-16), and within a group by priority, then
path (ORD-14). Parked and finished plans are left out. A flag shows them.

The listing opens with one line: the number of open plans, which includes any
that cannot be read, how many finished and parked plans are not shown, and the
flag that shows them. Below it, a section lists every todo in progress in the
plans shown, each with its plan, step and ID, or says there is none. The plans
follow.

A listing of two groups might read:

```
5 open, 3 finished and 1 parked not shown (--all shows them)

in progress
  014-export.md  Step 3: Stream the file  t-4be019  Stream rows as they are read

billing
  P1  014-export.md   Export invoices as CSV   working  2/4  waiting on Ledger rewrite (1/5)
  P2  015-refunds.md  Refund flow              ready    0/3
  P2  016-ledger.md   Ledger rewrite           working  1/5  never approved
search
  P1  021-index.md    Rebuild the index        working  3/6  changed since approval
  P3  022-synonyms.md Synonym support          draft    0/2
```

A plan that cannot be read takes the place that its group and priority give it,
where those could be read, and shows its path and the error. `--group` and
`--priority` never leave out a plan that cannot be read, one with a step block
that cannot, or one with a todo in progress (AGC-12). The first line counts what
they do leave out. A dependency that no one plan has is shown by its
`depends_on` entry. A dependency on a plan that cannot be read, or that a
finding holds back, is shown with that reason and no step counts, because every
step of it can be closed and it still is not met.

The number of open plans counts those a filter leaves out. A filter is applied
before finished and parked plans are hidden, so the count of those that `--all`
shows is of plans that it does show. When a plan cannot be read, the in-progress
section says how many were not searched for todos. A group name that begins
with white space or a character that does not show is printed in quotes, since
its heading would otherwise read as a plan's line. Trimming it was not chosen,
because two groups would then print one heading.

**Reason.** The overview shows where everything stands in one screen. An agent
resuming work needs the todos in progress first, because a todo left in progress
is where a session stopped, and without the section it has to be found plan by
plan.

Finished and parked plans are left out by default because a plan home
accumulates them, and a list of fifty finished plans hides the five open ones.

The count and the todos in progress come before the plans because a harness that
shortens long output keeps the beginning (AGC-12).

**Acceptance.**
- A scope with two groups, an ungrouped plan, one finished plan and one parked
  plan opens with "3 open, 1 finished and 1 parked not shown", then lists the
  groups in name order, then the ungrouped plan.
- A todo in progress in each of two plans appears in the in-progress section,
  above every plan, with both plans named.
- A ready plan with no edits, not started and not waiting, shows no flag.

### STA-11. The detail view shows everything the record and the todos say about one plan

**Requirement.** `ratchet list <plan>` shows:
- the plan's title, ID, path, word and flags, both status values, ready to
  land, priority and group
- when approval is edited or changed since ready, the time of the ready row
- each dependency with its title, ID, and steps closed out of the steps before
  landing, or parked with the reason
- every plan whose `depends_on` names this one and that is not finished, by
  title and ID, in path order (ORD-11)
- each step in order: its ID, title, status and markers (STA-4), whether it is
  after-landing, and its todos with their IDs and states
- for every step: each gate command it declares, the plan's and its own, and for
  each its latest result, the time of the run that gave it, and whether the
  step's close or `checked` row reused it (GATE-9). The latest result comes from
  the step's own `gate` rows and from the passes its latest `close` or `checked`
  row relied on. A command with neither is shown as not run yet
- for a step whose newest gate log has no closing line (GATE-16): that its gate
  is running, or that it was interrupted, with the start time and the log's
  path. An interrupted gate is shown only while the step's status is working.
  Of logs that started in the same second, a running one counts over an
  interrupted one, and that over a finished one
- for a step whose todos are all closed and that is not closed: what its close
  needs, `ratchet done <step>`, or the acks still missing
- while a run holds the plan, no ack name, for any caller. `ratchet log` still
  prints the acks already given, and never a missing one. `by` is self-reported,
  so Ratchet cannot show them to a user and hide them from an executor (RUN-6)
- for a step that names acks: each ack with its `claim` (FMT-9), given or
  missing, and for a given one its time and channel
- the detached groups (STA-5)
- whether a run holds the plan, with its process ID and start time when the
  run has written them (RUN-2). A view tests the lock only when the lock file
  exists, and never creates one: no file means no run. When the machine
  state folder cannot be read, the view says once on standard error that it
  cannot tell whether a run holds the plan, and shows no flag.

The detail view of a parked plan names no command to close a step, which STA-7
refuses.

`ratchet log <plan>` prints every row in file order, each with its time, its
event, its `by` and `via`, and the step's title.

**Reason.** A user reads the detail view before deciding something about one
plan: whether to ack, to reopen, to park, or to change a dependency. Each item
in it answers one of those questions, so the user does not have to read the
record by hand. The log is for an audit, where the question is what happened in
what order.

**Acceptance.**
- A step waiting for acks shows "gate passed", the pass's time, and the
  missing ack's name.
- A plan waited on by two open plans and one finished plan lists the two open
  ones.
- A step whose gate has never run shows each declared command as not run yet.
- While a working step's gate runs, the detail view shows it as running. After
  that process is killed, the view shows it as interrupted, not failed.
- While a run holds the plan, the overview shows `run in progress`, and
  listing the plan creates no file in the machine state folder.
- `ratchet log` on a plan with ten rows prints ten lines in file order.

### STA-12. Computing a status starts no process

**Requirement.** Computing a status reads files and nothing else. It runs no
gate, takes no fingerprint, calls no git command, and writes nothing. A pass
shown in a view is shown as recorded, with its time. Whether it still holds
is decided when something relies on it: a step's close, an ack's close, or
`ratchet plan verify` (GATE-7, GATE-14).

**Reason.** Status is read far more often than a step closes. Taking a
fingerprint stages every working file into a copy of the index (GATE-8), and
that cost grows with the repository. How long it takes on a large repository has
not been measured. Doing it for every plan on every listing would make the
overview slow in the plan homes that most need it.

The cost is that a view can show a pass that no longer holds. The view shows the
pass's time, so a reader who doubts it knows when it ran.

**Acceptance.** Listing a scope with a test hook that fails on any process
start passes, and the plan files' bytes and modification times are unchanged.

**Rejected.** Checking each pass's fingerprint on every listing. Taking the
fingerprints would make every listing slow.

### STA-13. JSON carries the same facts, and an unreadable plan is reported in place

**Requirement.** Every view takes `--json`. The JSON holds the same plans, in
the same order, with the same facts as the text view, computed by the same
code. Its types are defined apart from the internal types, so a change to an
internal name never reaches the output. IDs, states and hashes are always
strings. A command for a single plan prints one document, and a listing
prints one document with a `plans` array.

A plan that cannot be read appears in its place with its path and the error,
naming the file and line, and no other fields. The command still lists every
other plan and exits 0, as AGC-14 says for a listing. `ratchet check` is the
command that fails on it (STA-15).

**Reason.** Agents and tools read JSON, and users read text. When the two are
computed separately they drift, and one listing and its JSON were seen to
disagree about which plans to show. One computation with two renderings keeps
them the same.

Reporting an unreadable plan in place keeps one broken file from hiding every
other plan from a tool such as Boss. The plan's entry has only the error, so the
tool shows nothing about it that might be wrong. The listing exits 0 because it
did what was asked, and a script that needs to know whether anything is broken
runs `ratchet check`.

**Acceptance.**
- For each fixture scope, the plans and their order are the same in the text
  and JSON views.
- A test renames an internal field and checks the JSON is byte-identical.
- A scope with one plan whose record has a bad row lists every other plan,
  gives that plan its path and error only, and exits 0. `ratchet check` on the
  same scope exits 1.

**Rejected.**
- **Failing the whole listing on any unreadable plan.** One bad row in a plan
  home of a hundred plans would hide all of them.
- **Omitting the unreadable plan.** A tool would show a plan home with a plan
  missing and no sign of it.

## Checking the record

### STA-14. A close must be backed by the rows before it

**Requirement.** A `close` row is backed when all of these hold, looking only
at rows above it in the file:
- each entry in `relied` matches a `gate` row with the same `step`, `run`,
  `repo`, `dir` and `at` that records a pass (STA-2), and whose `after` map has
  the same value as the close's `trees` for every repository in `trees`
- `trees` holds the `repo` of each entry in `relied`, as STA-2 requires, so
  that the comparison above covers the command's own files
- for each name in the close's `acks`, an `ack` row for the step with that name
  counts (STA-4).

A `checked` row is backed when the first two of these hold for it. A repository
that cannot be fingerprinted (GATE-8) has `null` in every map, so its gate can
still close the step.

A close is checked against what it says it relied on, never against the plan's
text as it is now. A failure of a command between the pass that a close relies
on and the close leaves it backed, unless the close names an ack given before
the failure, which the failure voids (STA-4). GATE-7 keeps Ratchet from relying
on such a pass, but a failure from another checkout can be recorded between a
close's gate run and its row, and that close is honest.

A close that is not backed does not close its step, and a `checked` row that is
not backed does not make it wait for acks (STA-4). The check command reports
either at its line, saying which part is missing, and the detail view marks the
step "close not backed". Neither does so once a later `close` row of the step is
backed, because the later close proves the step without the earlier one, or once
the step is detached (STA-5), because the row then counts toward no step.

**Reason.** Only Ratchet writes close rows, and it writes one only after the
rows that back it. So an unbacked close came from something else: a hand edit, a
bad merge of two copies of the plan home, or a bug. Treating it as closed would
let later steps start on a step that nothing proved.

This detects a forged close that names a pass the record does not hold, and a
merge that kept a close and lost the rows before it. It does not stop a forged
close that names real passes, or a forger who writes the gate rows too, a limit
that GATE-7 accepts. It also does not stop a forged close with an empty
`relied`, `trees` and `acks`, which closes a step that has a gate and acks and
is reported as backed, because a step with no gate closes in the same way.
`ratchet plan verify` and the recheck before a run (GATE-14) still run the gate
as it reads now. A field in the row that says what the gate held was not added,
because whoever forges the row writes that too.

The rule reads the close's own fields because the plan's text can change after a
close, and a change of text must not move a step without a row (STA-4). A gate
edited after a close is detected in other ways. The plan shows changed since
ready (STA-9), so no run starts on it. `ratchet plan verify` runs the gate as it
reads now and reports a failure. The next run, before it starts, does the same
and reopens the step, with a row, if it fails (GATE-14).

**Acceptance.**
- A plan whose record ends with a close row that names a pass, and holds no
  gate row for that step, reports the step as working and the close as not
  backed.
- A close whose `relied` names a `gate` row with `exit` 1 is not backed.
- A close that reused a pass from another step is backed by that step's `gate`
  row, and stays backed after the other step is retitled.
- In a plan with three closed steps, adding a command to the front matter
  `gates` leaves all three closed and the plan changed since ready.
  `ratchet plan verify` then runs the new command for each step and reports
  any failure without reopening.
- A close with a missing ack row is not backed, and the check names the ack.

**Rejected.**
- **Trusting every close row.** A row that Ratchet did not write would close a
  step.
- **Backing a close against the plan's current gate.** A change of text would
  then move a step out of closed with no row saying why.
- **Requiring the acks to come before the gate pass.** GATE-5 runs the gate
  first, so the acks come after.

### STA-15. Every finding of the check command fails it

**Requirement.** The check command has no warnings. Every finding it reports,
in this document and in every other, makes it exit 1. Listings may print
advice that the check command does not report.

**Reason.** The check command is designed to run as a git hook before each
commit. A finding that leaves the exit code at 0 stops nothing there, because
the hook passes and the line is easily missed. Advice that should not stop a
commit belongs in a listing, which a user reads.

**Acceptance.** Each kind of finding named in these documents, given a fixture
that has it, makes the check command exit 1.

## What this leaves out

- **A stored status, or a cache of computed status.** Status is computed on
  every read ([overview.md](overview.md#the-record)). How fast that is for a
  plan home of hundreds of plans is not measured. If it is too slow, the answer
  is a faster parse, since a cache is a stored status by another name.
- **Times for todo transitions.** No row records them (STA-2).
- **Who a user is.** Rows record a role, not a name (STA-3).
- **Merging two copies of a record.** Two copies of a plan home that both append
  rows conflict in git at the end of the record.
  [concurrency.md](concurrency.md) (CON-10) covers how to resolve that.
