# Out of scope

This document lists what Ratchet does not do, with the reason for each and where
to look instead. The reasons let a later reader tell a decision from an
omission. Questions still open are in [open-questions.md](open-questions.md).

Several documents that define an area end with their own "What this leaves
out" section. This list gathers those, and adds what belongs to no one area.

## Belongs to another tool

**A user interface.** Ratchet's interface is the command line, its output and
its JSON. Interfaces are designed separately, and read the same status a
command prints. A tool with a screen, such as Boss, imports Ratchet as a
library (ENG-2).

**Tasks, their checkouts, branches, merging and pushing.** A task, the
checkout it works in, and when its branch merges belong to Boss. Ratchet's
own workspace file names repositories and plan folders, and nothing about
which branch is checked out in them (DIS-4). Ratchet makes a scratch worktree
only for its own checks, such as the sweep (GATE-13).

**Several plans at once.** A run works one plan (RUN-1). Choosing which plan
runs next, and running several side by side, belongs to the tool that starts
runs.

**Reviewing work.** Review is Eyeball's. Ratchet reads one fact from it, at
the point named in [eyeball-integration.md](eyeball-integration.md) (EYE-4).
A step's code is reviewed however the project reviews code.

**Acks through Eyeball.** An ack is given in the session or through a tool
built on Ratchet, not by approving a review. A review covers content, and an
ack covers a claim about one step that only the user can make (see
[eyeball-integration.md](eyeball-integration.md), "What this leaves out").

**Notifying the user.** A run that pauses prints why and exits
(RUN-1). Telling the user on another device belongs to the tool that started
the run. Eyeball notifies the user of its own reviews.

**Choosing or measuring a model.** Ratchet runs the model it is told to run
(RUN-1). Which model, which settings and which edit form suit a kind of step
is measured outside Ratchet.

**What an agent is told while its gate runs.** In one case, the tool driving
an agent told it to continue while the agent's close was still running its
gate in the background. Whether to wait, and what to tell the agent, belongs
to that tool. Ratchet shows that a gate is running, through its log's lock
(GATE-16) and the slots it holds (GATE-11), and that a run holds a plan
(STA-11).

**How a project works.** How often the user reviews, when work is pushed, and
which tool asks for a review are the project's own practice. Ratchet records
the facts such a practice acts on: approval, closes, acks, and who commits
(AGC-8).

## Left out on purpose

**Commits outside a run.** In a session the agent or the user commits, in the
code and in the plan home, with the work. A run commits each step's work only
when the `commits` setting says agents commit (RUN-12).

**A server, a daemon or a database.** Ratchet runs when it is called and exits.
Everything it knows is in plan files and the proof files they name,
`ratchet.json` files, run logs and gate logs, and lock files in the machine
state folder (see [discovery.md](discovery.md) and
[concurrency.md](concurrency.md), CON-8). Status is computed from the plan on
every read. A database would hold state that the user does not review with the
plan. A daemon would be one more process to keep running and synchronized with
the files.

**A stored status, or a cache of it.** See [status.md](status.md), "What this
leaves out". A cache is also a stored status. How fast status is for a plan home
of hundreds of plans is not measured. If it is too slow, the parse has to be
made faster. A table of plans that a command writes into a README is a stored
status too, and it is wrong after the first change made without the command.

**Who the user is, and when a todo moved.** Rows record a role, not a name
(STA-3), and todo transitions record no time (STA-2). A plan is shared through
git, which already records who committed what and when.

**Estimates and time tracking.** A step is sized to end where a user would
review it (AGC-17), not by hours. Nothing in Ratchet would use an estimate.

**Order between steps of different plans, and conditional dependencies.** A
dependency is on a whole plan, through `depends_on` (see
[ordering.md](ordering.md), "What this leaves out"). A plan that needs only
part of another is split, or waits on all of it. A dependency that holds only
in some case stays in the plan's prose, where the user reads it.

**A command to set priority or group.** Both are front matter keys, edited as
text like the rest of the plan. Changing either changes nothing approved
(ORD-13), so no command is needed to keep the record right. The library has a
call for the priority, for tools with a screen (ORD-17).

**Resetting every todo of a step with one command.** `ratchet reset` takes
todos. Reopening a closed step is `ratchet plan append reopen` (STA-4), which
records a reason. A reset of a whole step was not asked for, and is added
when an agent or a user is seen needing it.

**Filters on `ratchet list` beyond scope, `--all`, `--group` and
`--priority`.** Filters such as "mine" or "by status" are added when an agent
or a user is seen needing one. Each filter is a flag an agent must learn.

**Shell completions and output templates.** See
[agent-contract.md](agent-contract.md), "What this leaves out". `--json` and a
standard tool cover what a template would.

**What a fingerprint cannot see.** Ignored files, the environment, installed
tool versions and repositories the gate's commands do not run in are not part
of a fingerprint (GATE-8). A pass reused across a change in any of them can be
wrong. That cost is accepted, and documented where the fingerprint is defined
(GATE-8).
`ratchet gate` runs a step's commands now, and records a fresh pass (GATE-6).

**Editors, network filesystems and systems with no `flock`.** See
[concurrency.md](concurrency.md), "What this leaves out". Ratchet's lock is
advisory, and targets local filesystems on Linux and macOS.

**A git merge driver for the record.** Two copies of a plan home that both
append rows are merged by hand, as CON-10 describes. A driver that joins the
two records is a future option, if merging by hand proves a burden.

**Checking text references inside a plan.** Ratchet does not detect a sentence
that names a missing step. It checks only the structure it reads: step blocks,
IDs, `depends_on` and the record (STA-15). Prose is checked by the user who
reviews the plan.

**Hooks that block an agent on a started todo.** One tool shipped a Claude Code
hook that kept an agent from ending its turn while any todo was started, and a
git hook that refused a commit leaving one started. Both were removed, with the
command that installed them, because neither had proved useful and both added
code to maintain. Ratchet checks where work changes state instead: a close runs
its gate (GATE-5), steps start in order (ORD-1), and an ack is recorded by the
user (STA-3). `ratchet check` can run in a git hook, and it reports problems in
files without blocking on started work (AGC-22).

**A model that drafts plans.** The agent in the user's session writes a plan
with the user (AGC-17). A model inside Ratchet would be a second author the
user cannot talk to, and Ratchet would have to judge when to ask it. Ratchet
runs gates and keeps the record, and leaves judgment to the agent and the
user.

**A check that reads gate commands for weak spots.** One tool designed such a
check with five rules, such as a command that runs a script that no todo writes,
and a guard whose only protection is `git diff --quiet`. Two of the rules were
removed once they flagged a plan known to be correct: one took a step's file
list to mean files its gate must not open, and one flagged a step that writes a
guard and then runs it, which is the right way to add one. How often the other
three would be wrong is not known. When users learn to ignore one check, they
also learn to ignore Ratchet's other findings. A gate edited during its close is
refused (CON-6), and a run whose plan changes under it stops (RUN-15).

**A model deciding whether a step is done.** A step is done when its gate
passes and its acks are given. In one study, a local model asked to judge
results agreed with answers settled by hand 16 times in 24, and a capable
model 23 times in 24. A wrong "not done" sends good work back for another
attempt, and a wrong "done" ends a run on bad work, so more attempts do not
make a poor judge safer. What a gate cannot check needs an ack.

**Telemetry.** Ratchet reports nothing about its own use to anyone.
