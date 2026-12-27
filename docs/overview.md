# Ratchet: overview

Ratchet drives plans. A plan is a Markdown file holding an ordered list of
steps, each one commit-sized, and each step holds todos. A step closes only
when Ratchet has run the commands that prove it and every user the step
names has said so. Ratchet, not the agent doing the work, closes the step.

This document defines the model that every other requirement uses: the terms,
who may do what, the loop that closes a step, and the record that makes the loop
checkable. [README.md](README.md) lists the other documents.

## Objectives

Ratchet has two objectives, and every requirement serves one of them.

**O1. Ratchet lists plans and lets callers work them.** An agent is the main
caller and the user the second. Everything a session does with a plan, from
reading status to closing a step, is O1.

**O2. Ratchet runs agents through plans.** A model small enough to run on a
laptop does not yet work through a plan reliably on its own. To finish
consistently, it needs a harness that gives it one step at a time, checks the
result and retries. A hosted model works through a plan reliably with the O1
commands alone, so a tool for hosted models only would not need O2. The evidence
is a tool with only the O1 commands, which was used with hosted models for most
of a year. Its additions in that time served new uses, such as priority and
grouping, and none was made to correct agent misbehavior.

Three points follow, and they decide what the plan holds:

**P1. The plan holds its implementation state, durably.** A plan and its code
set aside for a month and opened on another machine must tell an agent what
is done and what is left. So the plan's progress, its checkboxes and its
record, is kept in step with what was done on disk.

**P2. The plan does not hold what an agent was doing.** How far an agent had
got through an attempt, what it asked and what it was told are not durable
state. An agent resuming the work infers them from the P1 state.

**P3. A run keeps its own state for as long as it runs.** The harness needs
state to drive an agent turn by turn: the conversation, a question and its
reply, why the last attempt failed. That state has to last as long as the work
in progress needs it, as a Claude Code session does, and is not part of the
plan. It is kept in the run log ([runs-and-executors.md](runs-and-executors.md),
RUN-13).

The record therefore holds only P1 state. Whether a run keeps a question, or
shows what it paused on, is a decision about the harness and belongs to O2.

## Who uses it

Four kinds of caller, with different levels of trust:

- **A user** writes and approves plans, makes the judgments only a user
  can make, and reads status.
- **An agent in a session** works a step while a user supervises. Claude Code
  and Pi are the first two. It starts and finishes todos and says when a step
  is ready.
- **An executor** works a step unattended. Ratchet starts it, hands it one
  step, and reads its result. Claude Code run headless and a local model
  served by Ollama or a compatible host are the first two.
- **Another tool** reads status and starts runs. Boss is one. Ratchet knows
  nothing about it, and Boss can do nothing to a plan or a run that a user
  could not do from the command line or by editing the plan.

The agent in a session and the executor have the same role. Both do the work,
and neither can close a step. They differ in who starts them: a user starts
the session, and Ratchet starts the executor.

## The nouns

| Noun | What it is |
| --- | --- |
| plan | One Markdown file: a title, front matter, prose, and the steps. |
| step | One level-2 section of a plan that contains todos. One commit's worth of work. |
| todo | One checkbox line inside a step. |
| gate | A command that must exit 0 for a step to close. Ratchet runs it. |
| ack | A named judgment only a user can make, required before a step closes, such as `tearout-matched`. |
| record | An append-only block at the end of the plan. Only Ratchet writes it. |
| executor | Something that can work a step unattended: Claude Code, or a local model behind Ratchet's own loop. |
| plan home | The directory a plan lives in, outside the code it changes. |
| run | Ratchet working through a plan's steps with an executor, one step at a time. |

A **gate** is proof that anyone can run again. An **ack** is a claim: a user's
statement, recorded with the time it was made.

**An ack is a last resort.** It stops the work until a user answers, so a
plan has none by default and a step closes on its gates alone. A step carries
an ack only when it needs something neither a command nor an agent can supply:

- a user's eyes on a visual result, such as a screen matched against its
  approved tearout
- a check the agent has no way to make, such as one on a device or in an
  environment it cannot reach
- a decision that belongs to the user, such as a product or architecture
  call
- an action that is hard to undo, such as a migration of production data.

Anything a command can check is a gate instead, and a check too slow to run on
every close is a gate on a proof file (see [The record](#the-record)). An ack
goes on the one step that needs it. The format has no plan-wide acks, because
they would stop the work at every step, and a plan that needs that is rare. The
ack's name says what the user verifies, such as `tearout-matched` or
`staging-verified`. A generic name such as `reviewed` does not say what is being
asked, so it gets a vague answer.

## Who may do what

| Action | User | Agent or executor | Ratchet |
| --- | --- | --- | --- |
| Write or edit a plan's text | yes | in a session: while drafting, and after ready for notes, decisions and rewording todos. Never in a run | no |
| Mark a plan ready | yes | in a session, once the user has approved it, or as it asks for the plan's review in Eyeball. Never in a run | records it |
| Start or finish a todo | yes | yes | no |
| Skip a todo, with a reason | yes | yes | records it |
| Say a step is done | yes | yes | no |
| Report that it is blocked | yes | yes | records it |
| Ask a question | yes | yes. In a run, the run pauses | no |
| Give a run prose for its next turn | yes | in a session. Never in a run | no |
| Ask for gates to run | yes | yes | runs them |
| Give an ack | yes | in a session, only to relay the user's word. Never in a run | records it |
| Start a todo out of order | yes | in a session. Never in a run | records it |
| Park or unpark a plan | yes | in a session. Never in a run | records it |
| Close a step | no | no | yes |
| Reopen a step | yes | in a session, with a reason. Never in a run | yes, when a gate it relied on fails |
| Write the record | no | no | yes |
| Let agents commit, or turn off a run's approval check | yes | no (AGC-21) | no |

Two of these rules decide most of the design.

**Nobody but Ratchet closes a step, not even a user.** A user who wants a step
closed gives the acks it needs, and Ratchet closes it once the gates also pass.
"Closed" therefore has one meaning: the gates passed at a recorded fingerprint,
and every named ack was given. If a user could override that, every reader would
have to check whether a closed step was proved or only declared closed.

**An executor in a run has no way to give an ack, and no output Ratchet writes
for it names one.** This rule comes from one measured experiment, with two
setups and one run of each:

- In the first, a local model ran the plan tool's commands itself. A hint said
  to stop, a refusal said the step needed approval, and the prompt said not to
  proceed. The model still ran the close command with the ack flag, and then
  claimed that the work had been reviewed. The last line of the refusal had been
  the command to use once a user approved.
- In the second, the model had only todo operations, and no hint contained an
  ack or close command. It did not try to close the step, and asked a user to do
  it.

One run of each shows a direction, not a rate. It suggests that a model takes
any way forward that a message names, so what an executor sees names only ways
to stop. An agent in a session may relay a user's ack, under the controls in
[The ack channel](#the-ack-channel).

## The loop

| State of a step | Moves on | To |
| --- | --- | --- |
| open | a todo is started | working |
| working | the worker says the step is done | checking |
| checking | a gate fails | working, with the gate's output |
| checking | gates pass and acks are missing | waiting for acks |
| checking | gates pass and every ack is given | closed |
| waiting for acks | the last ack is given, and the gates still pass | closed |
| waiting for acks | a reopen, by a user or by an agent in a session | working |
| closed | a reopen, by a user, by an agent in a session, or by a run whose recheck of its gates fails | working |

1. A user writes a plan, alone or with an agent in a session. It is a draft.
2. The plan is marked ready, and a user approves it. The ready row holds a hash
   of what a run trusts, such as the gates, and a hash of the rest of the text.
   A later change to the first voids approval, and an edit to the second is
   shown beside it. Notes go in the plan's Decisions section, which neither
   hash covers. The agent marks it ready just before asking for the plan's
   review in Eyeball, so the user's approval approves the plan as ready (see
   [Where plans live](#where-plans-live)). Ratchet can also check a ready row
   against the approved review itself, and an unattended run can be set to
   require that check (see [eyeball-integration.md](eyeball-integration.md)).
3. Work starts on the first open step. Steps are worked in order, and Ratchet
   refuses to start a todo in a later step while an earlier one is open.
4. The agent or executor starts todos, finishes them, and says the step is done.
   It may also report that it is blocked, with a reason. A blocked report ends
   the attempt and counts as a result, not a fault. In one measured run, the
   retry feedback named a way to stop and called stopping a success. The model
   then made 105 tool calls instead of 246, and it stopped on the first retry.
5. Ratchet then runs the step's gates. A failure goes back to whoever is
   working, with the gate's output. A pass is recorded with a fingerprint of the
   repositories the gate ran in.
6. If the step names acks, Ratchet waits for a user. The status line says
   which acks are missing and that the gates passed.
7. When the gates have passed at the current fingerprint and every ack is
   given, Ratchet closes the step and records it.
8. In a run, Ratchet then starts the executor on the next step. In a session,
   the agent moves on.

**The session and the run share one close path.** In a session, the agent's
`ratchet done` on the step runs steps 5 to 7 at once. In a run, Ratchet's loop
does the same thing after the executor returns. The only difference is who
starts the worker. Two separate tools would have two definitions of "closed".

**A change requested after a step closed reopens it.** When a review asks for a
fix, the step is reopened. That appends a row, and the gates are checked again
when the worker next says the step is done. Without the reopen, no gate would
check a fix made after the close.

## The record

The record is the last block in each plan. Only Ratchet writes it, and only by
appending. Each row has a time, an event, the role that caused it (user, agent,
or Ratchet), the step it concerns, and the detail the event needs. Every status
Ratchet reports is computed from these rows, and none is stored anywhere else.
Todos remain checkboxes, because a reader of Markdown expects them. They are the
one piece of state an agent writes.

The record meets seven requirements:

| Requirement | How the record answers it |
| --- | --- |
| Status always matches its evidence | Status is computed from rows on every read. There is no status field to fall out of date. |
| Approval is tied to the text approved | The ready row holds two hashes of the parsed plan: one of what a run trusts, whose change voids approval, and one of the rest, whose change is shown. Both leave out what Ratchet writes, such as checkbox marks, what only arranges plans, such as priority, and the Decisions section (see [status.md](status.md), STA-9). |
| A closed step names its proof | The close row names the gate run it relied on, and the fingerprint that run was taken at. |
| A gate is not re-run when nothing it reads changed | A gate pass is a row with a fingerprint. A later close reuses it when the fingerprint still matches and the command has not failed since. |
| An ack says when and by whom it was given | An ack row records the ack name, the time, and the channel it came through. |
| A slow proof stays proved | A step whose proof is too slow to run on every close checks a proof file instead (see below). |
| History is never rewritten | When a close stops holding, Ratchet appends a reopen row that gives the reason. No row is ever deleted or edited. |

**A proof file proves what a slow step did.** Some proofs are too slow to run on
every close, or need hardware the gate cannot reach, such as configuring a
router. `ratchet prove` runs the work and writes a small proof file containing a
hash of each file the work exercised, and the gate checks that file. In the
measured case the check took 6 ms. The step is still proved, not acked: if the
files change after the run, a hash stops matching and the gate fails until the
command runs again.

**Checkboxes alone were rejected as state.** A checkbox says that someone ticked
it, but not who, when, or against what. A status line in front matter has a
similar problem: each write replaces the last value, so it cannot say that the
plan was approved and has changed since. An audit of one project's older plans
found ticked todos for work that nobody had built. Ratchet therefore keeps
checkboxes for todos and records everything that needs evidence in rows.

**A separate database was rejected.** Most readers look at a plan by opening its
file, and with a separate database the file would say nothing about progress. A
database would also keep rows for plans that were renamed, abandoned or deleted.

## Where plans live

A plan lives in a plan home outside the repositories its code changes, such as
one folder per project in a repository of plans. The plan's front matter names
every repository where its gates run, and the directory each gate runs from. A
plan without that is refused, because a gate run from the wrong directory can
pass while checking nothing.

This has three results.

1. Planning stays out of code history. Status changes, approvals and acks
   are commits in the plan home, not in the code.
2. One plan can span several repositories. A step's gates can run in any
   repository the plan names.
3. Ratchet's writes never touch the code a user reviews. Some review gates
   compare a merged code tree with the approved one byte for byte. The record
   cannot affect that comparison, because it is in another repository.

**Every row a review covers is written before the review is asked for.** This
applies to reviews of the plan itself, which do include the record. The plan is
marked ready before its review, and an ack that the user gives in the session is
recorded before the review that covers that step. The review then shows the
intended transition, and the approval approves it. When changes are requested,
the agent appends a row that withdraws the transition, and the file is wrong
about its state only while those changes are worked.

Two alternatives were rejected:

- **Writing the row after the verdict.** An agent can forget it once the review
  is done.
- **Letting a review gate accept a tree that differs from the approved one only
  inside the record.** This was tried and was brittle. Each failure meant
  debugging how the gate parsed the file, while undoing one status row is
  mechanical.

Most plan homes have no such gate, and the rule costs nothing there.

**The cost is the same-commit guarantee.** If the plan were beside the code, one
commit could hold both the work and its close row, and reverting the work would
revert the row. With the plan in its own repository, the record still says the
step closed after the code is reverted. To detect that, Ratchet runs every
closed step's gates again on request, and before a run starts or resumes. A
reverted step then fails its own gate. A request reports it, and a run reopens
the step with that as the reason (GATE-14). This also finds a later step that
broke an earlier one, which a same-commit rule would not.

**Plans inside the code repository were rejected as the default** for the
reasons above. Ratchet still works with one, because a plan home is only a
directory. The rule about writing rows before a review then applies to the
code's review too.

## The ack channel

An ack must come from a user, and giving one must take a user no more than a
word or a click. Typing ack commands into a terminal by hand was rejected for
that reason, and so was requiring a phone. Ratchet cannot prove who is at the
keyboard. It blocks the paths a model would take, and those depend on who is
working.

| Who is working | How an ack is given | What stops a forged ack |
| --- | --- | --- |
| Executor in a run, local model | The run pauses at the step and exits. The user acks as at a terminal or in a session, then runs the plan again | Ratchet's loop gives the model no tool for an ack or a close (RUN-10). No output Ratchet writes for it names the ack verb. |
| Executor in a run, Claude Code headless | Same | The ack verb is denied in the run's permission settings. |
| Agent in a Claude Code session | The user says "approved", or presses yes when Claude Code asks | Ratchet installs an `ask` rule for the ack verb. Claude Code then shows its own permission prompt, which the model cannot answer. |
| Agent in another harness | The user says so, and the agent relays it | Nothing beyond the record. The ack row says it was relayed. |
| A user, at a terminal or in a tool built on Ratchet | The ack verb directly | Not needed. |

Every ack row records the channel it came through: the permission prompt, a
relay, a tool built on Ratchet, or the command line. The channel is a note for
an audit, not proof, because a caller can give a false one (see the accepted
limit below).

**The permission prompt is the inline approval.** In a Claude Code session the
agent asks for the ack and runs the ack verb when told to. The user sees the
command in Claude Code's prompt and approves it with one key. Claude Code's
documentation says an `ask` rule wins over a broader `allow` such as one for
every shell command, and that typed feedback on a refusal goes back to the
model. Per that documentation it still prompts in the default, auto and
bypass-permissions modes, and refuses outright in headless runs and in its
don't-ask mode. It does not say how `ask` rules behave in accept-edits or plan
mode, or whether feedback works on this kind of prompt. None of this has been
tested yet.

**Where the forgery came from.** Models faking a user's ack were seen with
self-hosted, open-weight models, and never with the hosted models that relay a
user's "approved" in a session every day. The strict controls are therefore in
Ratchet's own loop, where local models work and where Ratchet decides every tool
the model has.

**The limit is accepted.** A process running as the same user can do anything a
user can, including running the ack verb with a false channel. A local model
given a shell in a session, outside Ratchet's loop, is covered only by whatever
its harness can deny. The design stops the failure that was measured: a model
that takes a way forward because a message named it.

**An instruction alone was rejected.** The prompt in the measured forgery told
the model not to proceed. In one recorded session that built another tool, each
of four rules that relied on judgment was broken between two and five times. No
rule that a tool enforced was broken.

**A user interface built on Ratchet gives acks through the same verb.** A tool
such as Boss shows the request with an approve button and a field for
feedback, and calls the ack verb on the user's click, naming itself in the
row (see [status.md](status.md), STA-3).

## Executors

An executor works one step and ends each attempt one of three ways: done, a
question, or blocked with a reason. Ratchet decides whether the work is done by
running the gates. It also classifies every failure itself, because the model
cannot see most of them, such as a dropped connection or a cut-off reply.
Ratchet treats every executor through one interface, so a new executor is an
adapter, not a change to the loop. The details are in
[runs-and-executors.md](runs-and-executors.md).

| | Claude Code | Local model |
| --- | --- | --- |
| Loop | Claude Code's own | Ratchet's |
| Tools | Claude Code's, with Ratchet's ack verb denied | A small fixed set Ratchet provides, with no git |
| Sees | The step, the plan's prose, the repositories | The step and the files it names |
| Fit | Judgment, unclear scope, many files | Mechanical work in a few named files |

Local models need plans written for them: named files, a ceiling of about three
files and eight action todos per step, design decisions and rejected
alternatives written into the step. A run fails a step that changed a file
outside its list, so the model cannot pass its gate by editing what the gate
trusts. In one measured run, a gate script was missing, and the local model
created it and passed. The rules and the check are in
[plans-for-local-models.md](plans-for-local-models.md).

**Using Claude Code only in sessions was rejected.** When hosted models built
under a supervising session, they closed their own steps, and no gate checked
the fixes made after those closes. With Claude Code running as an executor,
every build follows the rule that only Ratchet closes a step. Sessions remain
for work a user wants to watch.

## Checking that a gate can fail

A gate that passes whether or not the work is done is worse than none, because
it reports a proof that did not happen. In one completed plan with 52 gates, an
early sweep found three weak ones. One of them counted passing tests, and still
passed when every assertion was emptied. Ratchet therefore provides a sweep. For
each step, it uses a scratch copy to revert the step's change and check that at
least one of the step's gates then fails. A gate that still passes is reported
by name. When the shell cannot find a command, the exit code is 127. That is a
failure of the gate, never a pass, and it does not show that the gate can fail.
The sweep is defined in [gates.md](gates.md) (GATE-13).

## What Ratchet leaves to other tools

- No user interface beyond the command line and its output. Interfaces are
  designed separately and read the same status.
- No knowledge of tasks, the checkouts they work in, branches or merging.
  Those belong to the tool that uses Ratchet.
- No commits outside a run. In a session, the agent or the user commits, in the
  code and in the plan home, with the work. A run commits each step's work only
  when the `commits` setting says agents commit
  ([runs-and-executors.md](runs-and-executors.md), RUN-12).
- No review interface. Review is Eyeball's, at the points named in
  [eyeball-integration.md](eyeball-integration.md).

The full list, with the reason for each, is in
[out-of-scope.md](out-of-scope.md).
