# Plans for local models

A local model can finish a plan that a hosted model would also finish, but only
when the plan is written for it. This document fixes what Ratchet checks before
a local run, what it prints for the agent writing such a plan, and how a run
holds a step to the files it names.

The reader who writes the plan is a capable agent, working with the user in a
session. The reader who works it is a local executor in a run, which gets the
brief in [runs-and-executors.md](runs-and-executors.md) (RUN-6) and the tools
in RUN-10. Apart from the check that holds a step to its `files` list (LOC-3),
which every run makes, nothing here applies to a session or to a Claude Code
executor, though a plan written this way works for both.

## What the evidence rests on

The sizing figures come from one setup: a machine with 24 GB of video memory,
running models of 20 to 30 billion parameters with 40,000 to 64,000 tokens of
context. They are calibrated there, not constants. A larger model or window
moves them, and nothing here measures by how much.

On that setup, a 30-billion-parameter model at 4-bit precision finished an
11-step migration of a JavaScript project unattended, with every gate passing:
494 tool calls in 26 minutes. Given a loose description of one bug from that
project instead of a step, that model broke the program. Steps 1 to 5 were
repeated twice. Steps 6 to 11 ran once.

Most lessons below are rules for the agent writing the plan. A tool cannot
count most of them, so Ratchet prints them rather than enforcing them (LOC-4).
Three things Ratchet does check or provide: a local run pauses at a step it
cannot work (LOC-1), a step can name the files it reads (LOC-2), and a run
fails a step that changed a file it did not name (LOC-3).

## What Ratchet checks

### LOC-1. A local run pauses at a step with no `files` list, and warns ahead of it

**Requirement.** A run with `--executor local` that reaches an open step with
no `files` list (FMT-9) pauses there and exits 0, saying the step has no files
for the executor to change and must be worked in a session. Before it starts,
the run prints a warning naming every such step, and one naming every step
whose `files` list holds more than three files. Neither warning stops it.

The pause writes no row. The step is open in the plan's status, and the next
run reaches it again until it is closed.

**Reason.** A local executor can change only the files in the step's list
(RUN-10), so it cannot work a step with no list. Such steps are expected: a step
whose files are not known yet is research (LOC-4, rule 1), and research needs
the judgment that a session supplies. The run therefore works every step before
it, which a local model can finish, and pauses where the user is needed, as it
does for an ack. The warning at the start tells the user where the run will
stop, before it has spent hours getting there.

The rules in LOC-4 set a ceiling of three changed files. Exceeding it is only a
warning, because the ceiling was calibrated on one setup, and a user running a
larger model may know better.

The plan names no executor. The executor is chosen when the run starts, and a
session, a Claude Code executor or a local one can work the same plan. These
checks therefore belong to the local run, and `ratchet check` cannot make them
because it does not know the executor.

**Acceptance.**
- A local run on a plan whose second step has no `files` list prints a
  warning naming that step, closes the first step, then pauses at the second
  and exits 0, with no row appended for the pause.
- After the second step is closed in a session, the same command starts the
  third step.
- The same plan run with `--executor claude-code` prints no warning and does
  not pause for it.
- A local run on a plan whose step lists four files starts, and prints a
  warning naming the step.
- `ratchet check` reports nothing for either plan.

**Rejected.**
- **Refusing the whole run when any step has no `files` list.** A plan written
  by the rules has research steps, so the refusal would block local runs on
  well-made plans until every research step was done.
- **An `executor` key in front matter, so `ratchet check` could apply the
  rules.** It ties the plan to one executor, and the same plan is often worked
  by a session first and a run later.
- **Refusing a step over the file ceiling.** The ceiling was calibrated on one
  setup.
- **Counting todos.** A raw todo count was tried on a real plan and flagged a
  correct step of nine todos that all wrote one test file. The count that
  matters is of actions (LOC-4), and a tool cannot tell an action from a
  checkbox.

### LOC-2. A step may name the files it reads

**Requirement.** The step block (FMT-9) takes a `reads` key: a list of files
the step reads and does not change. A local executor's `read` tool accepts a
file in `files` or `reads` (RUN-10), and its brief lists both, with `reads`
marked read-only (RUN-6). A file in both lists is an error at its line.

**Reason.** A local model that is given no files spends its tool calls finding
them, and each call can go wrong. A model that mishandles 15 percent of its
calls gets through a 20-call step about 4 percent of the time, because 0.85
raised to the 20th is 0.039. One model needed 25 calls to change two lines, and
used most of them to search for those lines.

When `read` was limited to `files`, a step could not give the model a file to
read without also letting it change that file. `reads` separates the two. The
list saves the search. It grants nothing new, because the model can still read
any file through `bash` in its container.

The `reads` list is part of the step block, so the contract hash covers it
(STA-9).

**Acceptance.**
- A local executor's `read` of a file in `reads` returns it, and its `edit` of
  the same file is refused, naming the `files` list.
- The brief for a step with `reads` lists each file under a read-only heading.
- A file in both `files` and `reads` is an error naming the line.

**Rejected.** A read-only mark on entries in `files`. One list with a flag per
entry is easier to get wrong than two lists, and every consumer of `files` would
have to learn the flag.

### LOC-3. A run fails a step that changed a file outside its `files` list

**Requirement.** When a run reaches a step, Ratchet takes the step's baseline:
the fingerprint (GATE-8) of each mapped repository that any step of the plan
names in its `files`, its `reads` or the directories of its gates, taken after
any `setup` commands (RUN-11, GATE-15), and written to the run log. For a step
with a `files` list, the check compares the repositories with the baseline and
lists every path that differs: changed, added or deleted. A path outside the
step's `files` list is a scope failure (RUN-3). The check runs twice:
- when the executor ends with done, before the gates
- after the gates end, before the step closes or the run pauses for an ack. A
  path outside the list is then a scope failure, even when the change also
  failed the gate (GATE-2).

Files in the plan's `proofs` folder (GATE-12) are not compared. The plan file is
not compared by path, since Ratchet writes its checkboxes and rows. Instead, its
contract hash (STA-9) is compared with its value at the baseline. A changed
contract stops the run with exit 1, naming the plan, and the plan then needs
approval again before any run (RUN-1).

A path changed outside an attempt is not the executor's doing, and the check
does not hold it against the executor. Ratchet records the fingerprints again
when each attempt starts, and when it ends, after any gates it led to. At the
start of the next attempt at the same step, any path that differs from that
record takes its current content as its baseline. This covers an edit the user
makes between a pause and a resume. An attempt that started and has no end
record crashed, and its changes are never taken into the baseline this way
([concurrency.md](concurrency.md), CON-9). After an outside commit (RUN-14), the
paths that commit changed take their new content as their baseline.

The feedback for the next attempt (RUN-7) names each path and offers two ways
on: put the file back as it was at the baseline, or end with blocked as
`impossible` (RUN-5) when the step cannot pass without changing it. A local
executor puts a file back with `revert_file` (RUN-10), which accepts a path the
check named. For a Claude Code executor, the feedback gives the command that
prints the baseline content, `git -C <repository> show <tree>:<path>` with the
path from the repository's root and the tree that holds that path's baseline,
which reads and changes nothing. Putting back a file the step added deletes it.

The baseline is kept across attempts, and across a pause and resume while the
run log holds it. A baseline that cannot be taken, such as in a repository
with a modified submodule (GATE-8), or whose tree can no longer be read, stops
the run with exit 1 and the reason. The executor cannot fix either.

This applies to any executor, and only in a run. A close in a session has no
baseline to compare with.

**Reason.** The `files` list already says which files a step may change (FMT-9).
A local executor's `edit` and `write` refuse other paths, but its `bash` can
write to any file in the mounted repositories, and a Claude Code executor has
its own tools. This check enforces the list at the one point every executor
passes through.

*What it protects.* The most important files are the ones a gate trusts: a lint
or test configuration, a CI definition, a dependency manifest, a snapshot.
Changing one can make a gate pass without the work being done, and a local model
told to weaken one did so. Every file outside the list is checked, so the plan
writer does not have to say which files those are. New files count as well as
changed ones, because a new configuration file or script can change what a gate
does.

*Every repository the plan names.* These are the repositories a local run's
container mounts writable (RUN-11). A baseline of only the ones the step's gate
runs in would miss a change in the others, and a step with no gate would have no
baseline at all. The cost is one more fingerprint for each such repository, and
a modified submodule in any of them stops the run.

*A baseline, not `HEAD`.* A check against `HEAD` sees nothing once Ratchet
commits a step (RUN-12). In one tool built that way, a check that a test count
only rises compared nothing once the step was committed, and nobody noticed.
Here each step is held to its own baseline, and so was the step before it, so a
change the executor made outside the list cannot survive a close. That is also
true with `commits` set to `user`, because the fingerprint does not depend on a
commit.

*The second check.* The gates run code the executor wrote. A test in the list
could rewrite the lint configuration while the gate runs.

*Kept across attempts.* An attempt can change a file outside the list and then
end without done. If the next attempt took a new baseline, it would include that
change. The executor cannot forge a tree with a given ID, and the run log is on
the host, outside the container (RUN-11). This check is not measured. A related
one was: a per-file hash written in the plan as a gate command survived 55
deliberate tries to defeat it, one of which searched git's object store for a
file with that hash.

*The plan file.* A plan kept inside a mounted repository is within reach of
`bash`, and an executor that changed the plan could widen its own `files` or
weaken its own gates. Without the contract hash comparison, the next run would
refuse the changed plan, but the run in progress would not notice.

*Ratchet does not put the files back.* The executor may have changed a file
because the step cannot pass without it. Only the executor can say so, by
choosing between putting it back and reporting blocked. If Ratchet put it back,
it would also lose an edit the user made during the attempt.

**Costs.**
- A command the step runs that rewrites a tracked file, such as a package
  install that updates the lockfile, a snapshot update or a formatter, fails
  the step unless the plan lists that file. The same goes for untracked output
  that is not ignored. LOC-4 rule 9 tells the writer to list them. How often an
  unlisted file fails a correct step is not measured.
- A file the user changes outside the list during an attempt fails the
  attempt, and the feedback offers the executor the choice of putting back the
  user's edit. The user sees the path in the run log.
- Ignored files are not seen (GATE-8). A gate that trusts an ignored file,
  such as a generated bundle, gets no help from this check.
- A step started in an earlier run, whose log is gone, gets a new baseline
  when it is reached again, and a change made before then is not seen.

**Acceptance.**
- A local executor that changes a file outside `files` through `bash` and ends
  with done gets a scope failure naming the file, and the gates do not run.
  Its next attempt's feedback offers `revert_file` and blocked.
- After `revert_file` of that path, done runs the gates and the step closes.
- A user edits an unlisted file while the run is paused, and the next attempt
  changes it too. `revert_file` then restores the user's edit, and done runs the
  gates.
- An attempt that changes a file outside the list and ends on its budget,
  followed by one that leaves the file alone and ends with done, still gets a
  scope failure.
- A test in `files` that rewrites a file outside the list while the gate runs
  gets a scope failure after the gates end, and the step does not close.
- In a plan with repositories `api` and `web`, an executor that changes a file
  in `web` during a step whose files and gates are all in `api` gets a scope
  failure.
- A step that needs an ack and changed a file outside its list gets a scope
  failure, and the run does not pause for the ack.
- With `commits` set to `agent`, step 1 changing a file outside its list fails
  step 1, and step 2 listing the file closes after changing it.
- A run paused at a question, after which the user edits a file outside the
  list and resumes, gets no scope failure for that file.
- An executor that adds a path to its own `files` in a plan inside the
  repository stops the run with exit 1, naming the plan.
- A step with no `files` list in a Claude Code run gets no check.
- A new untracked file outside the list is reported. A new ignored file is
  not.

**Rejected.**
- **A pin per file, as a gate command checking a hash written in the plan.** The
  writer had to compute the hash, write it as a heredoc, and place it in the
  gates of each step before the one that changes the file, because a plan gate
  would fail that step. A file the writer did not think to pin was not
  protected.
- **A `pins` key naming files for Ratchet to check.** It removes the hash and
  the placement, but still protects only the files the writer named. The `files`
  list already holds what the check needs.
- **A check that the file has no uncommitted changes.** Like any check against
  `HEAD`, it sees nothing once the step is committed.
- **Ratchet putting the files back itself.** Only the executor knows whether the
  step needs the change, and an edit the user made during the attempt would be
  lost.

## What Ratchet prints

### LOC-4. `ratchet doc` prints the rules for a plan a local model can finish

**Requirement.** The plan-writing part of `ratchet doc` (AGC-17, item 2) has a
section on plans for a local executor. It holds the rules below, each with its
reason in a sentence.

1. **Name every file.** Each step lists the files it changes in `files` and the
   files it reads in `reads`, each written as the repository's name and the path
   from its root (FMT-9). A step that cannot name its files yet is research:
   make it a step of its own, with an ack, before the steps that depend on it. A
   local run pauses there, and the step is worked in a session (LOC-1). Leave
   `files` out of a step that needs `ratchet prove` too, because a local
   executor cannot write a proof file (GATE-12).
2. **Keep each step small.** Each step does a single kind of work, with the
   tests for that work in the same step. At most three files changed, and at
   most eight actions. An action is a change to one file or one command to run,
   so ten checkboxes that together describe what goes in one file count as one
   action. A step should also fit in about 20 tool calls and 30,000 tokens, but
   nobody can count those while writing the plan, so the three countable limits
   are the ones to hold. The figures were calibrated on one setup (see above).
3. **Split before showing.** A step over a limit is split before the user sees
   the plan: by kind of work first, then by file, then by phase. Many small
   steps cost nothing, since the order in the plan sequences them.
4. **Write down every decision, and every rejected alternative.** The step's
   prose says how it is to be done and what was ruled out, and why.
5. **Leave no judgment open.** No todo says "as appropriate" or "refactor as
   needed". Where reading the code does not settle a decision, do not guess.
   Make it an ack for the user, or a research step that runs first.
6. **Write mechanical todos.** Each names the file and the exact symbol or
   line, says when it is finished, does one action, and says what to leave
   alone. "In `src/invoice.ts`, rename all 6 calls of `fmtDate` to
   `formatDate`, and leave the export in `src/legacy.ts`" is a todo. "Tidy up
   the date helpers" is not.
7. **Gate on what exists.** A gate may name only what the repository already
   has or what some todo in an earlier or the same step creates: a script, a
   generated file, an installed dependency, a fixture. The executor's way out
   (RUN-5) is for the step that breaks this rule anyway.
8. **Gate at three levels.** Tests or lint, then a build, then a smoke command
   that starts the program and checks it came up. A plan for a project with no
   smoke command writes one in its first step.
9. **List every file the step's commands rewrite.** A package install that
   updates the lockfile, a snapshot update and a formatter all change tracked
   files, and a run fails a step that changed a file outside `files` (LOC-3). A
   file the step must leave alone stays off the list, which is what protects
   the files the gates trust. A file only a command rewrites does not count
   toward rule 2's three, since the executor does not edit it. LOC-1's warning
   counts the whole list, so such a step may warn.
10. **Assert only measured values.** A gate that expects a number checks one
    the author measured. A guessed value fails correct work. Unmeasured, a gate
    checks structure instead, such as a result present for a hit and absent for
    a miss.
11. **Put standing context in the preamble.** What every step needs to know
    about the project goes above the first step, which the brief includes
    (RUN-6). The brief does not include the repository's agent instructions.
12. **Show an audit with the plan.** For each step, one line: its files, its
    action count, its kind of work, and a short phrase naming its main
    decision. The audit goes to the user beside the plan, not in it, since the
    executor has no use for it and pays for every line in its context.
13. **Leave the local model's steps to the local model.** After showing the
    plan and the audit, the agent waits for the user, and starts a run only
    when asked. It does not do the work of a step meant for the local model.
    Research steps worked in a session (LOC-1) are the exception. An agent
    that does a step's work itself has tested nothing about whether the local
    model can.

**Reason.** These are rules for the agent writing the plan, and a tool cannot
count most of them. `ratchet doc` prints them because that agent already reads
it.

Rule 2's limits come from the cost of each call (LOC-2) and from measured steps.
Rule 4 is the one most often cut, and cutting it costs the most. One existing
step was replayed once in each of three forms:

| Form | Result | Time | Tool calls |
| --- | --- | --- | --- |
| As written | passed, first attempt | 349 s | 67 |
| Files named, design prose removed | failed | 2,773 s | 309 |
| No files, no design | failed | 570 s | 220 |

The second form was within every size limit: three files, three todos, one kind
of work. Without the design paragraph, the model built the design that the
paragraph had ruled out. It exported mutable bindings from a new module, which
importers cannot assign to. Each form ran once, so the numbers show the size of
the effect, not its spread. Identical steps were seen to vary five times in
time.

Rule 7 comes from a gate that named a script no todo created. The model wrote a
one-kilobyte script, outside the step's scope, whose loose text match let its
own work through. Its reasoning was that the step's requirements referred to the
script.

Rule 8 comes from two cases. In one, a model got lint to pass with a syntax
error that the linter skipped over. In the other, a change passed both lint and
a complete production build, but it reversed the order modules loaded in, and
the server crashed as it started.

Rule 11 differs from a session, where standing context is in the repository's
agent instructions. A local model's window is small, and the brief already
includes the preamble.

**Acceptance.**
- `ratchet doc` has the section, found by its heading, and the section holds
    each of the thirteen rules.
- The section's example step has `files` including a lockfile its install
  command rewrites, `reads`, and design prose that names a rejected
  alternative.

**Rejected.**
- **Treating tests as their own kind of work.** Applied to a real plan, the rule
  flagged 7 of 10 steps. A step's gate can check its change only when the change
  comes with its tests.
- **A commit as the step's last todo.** A local model follows checkboxes and
  passes over prose, so a tool built that way needed the commit as a todo. Here
  the executor never commits, because Ratchet makes the commit (RUN-12).
- **Standing context in the repository's agent instructions.** Giving that file
  to every attempt would spend the window on text most steps do not need.
- **Labels for the user, such as how a decision was checked, in the plan body.**
  The executor has no use for a label, and it takes up context.
- **Rules in the plan's prose telling the executor to stop and report.** They
  were measured and not followed. The retry feedback offers the way out instead
  (RUN-5).
- **A size estimate for each step, computed by Ratchet, with a warning when it
  nears the window.** The plan's text and the files in `files` and `reads` can
  be measured when the plan is written. The output of commands, a file read
  twice, and a part read of a large file cannot, and how much of a step's input
  they make up is not measured. An estimate would count only the known part.
  Rule 2's countable limits are used in its place.

## What this leaves out

- **Dependencies.** A step that adds a dependency needs the repository's
  `network` setting, or the dependency installed by `setup` (RUN-11).
- **The context window.** A local run checks the window the host gave the
  model against the `context` setting (RUN-10).
- **Choosing or measuring a model.** Out of scope for Ratchet.
- **How hard to check a design while writing the plan.** Settling a design by
  running a prototype costs the writer more than reading the code does. That is
  the writer's choice. Rule 5 holds either way: what was not settled is an ack
  or a research step, not a guess.
