# Agent contract

An agent runs Ratchet from its command line and reads the output to decide what
to do next. This document specifies the commands and their names, the hint
printed after each one, what a refusal says, the shape of the output, and the
doc text that teaches an agent to use it. The other documents use the names
defined here.

The contract covers a user and an agent in a session, and a Claude Code executor
in a run, which has a shell. A local model in a run never sees the command line.
It uses the tools that [runs-and-executors.md](runs-and-executors.md) defines
(RUN-10).

## The commands

### AGC-1. The command set is fixed, and each command has one job

**Requirement.** Ratchet has these commands, and no others. An argument
written `<plan>` takes any plan name DIS-3 accepts. `<step>` and `<todo>` take
an ID (ID-3). `<id>` takes either.

Plans:

| Command | What it does | Defined in |
| --- | --- | --- |
| `ratchet plan init <path>` | Makes the file a plan by adding the `ratchet` and `plan` keys. A file that does not exist is created, with the title from `--title`, which a file that exists refuses | ID-1 |
| `ratchet plan append <event> <target>` | Appends one row of the kind named to the plan's record (table below) | STA-2 |
| `ratchet plan run <plan> --executor <name>` | Works the plan with an executor until it finishes, pauses or stops. Run again, it resumes. `--input <file>` gives the executor prose for its next turn. `--model` and `--effort` choose the model (RUN-1). `--host` names a local model's host. `--max-cost` limits what a Claude Code run may cost (RUN-17). `--after-landing` works the after-landing steps. `--review <id>` names the plan's approving review when `approval` is `eyeball`. `--check` prints what the run would use and starts nothing | RUN-1, RUN-4, RUN-11, EYE-4 |
| `ratchet plan verify <plan>` | Runs the gates of closed steps again and reports, for each, which commands ran and which reused a pass. Reopens nothing. `--sweep` also reverts each closed step's change and checks that a gate notices, for at most `--budget <minutes>` | GATE-13, GATE-14 |

The events `plan append` takes:

| Event | Target | Row | Reason | Defined in |
| --- | --- | --- | --- | --- |
| `ready` | `<plan>` | `ready`, with the plan's two hashes | none | STA-9 |
| `unready` | `<plan>` | `unready` | optional | STA-6 |
| `park` | `<plan>` | `park` | required | STA-7 |
| `unpark` | `<plan>` | `unpark` | optional | STA-7 |
| `ack` | `<step> <name>...` | one `ack` row for each name | none | STA-2, GATE-5 |
| `block` | `<step>` | `block` | required | STA-2 |
| `unblock` | `<step>` | `unblock` | optional | STA-2 |
| `reopen` | `<step>` | `reopen` | required | STA-4 |

Work:

| Command | What it does | Defined in |
| --- | --- | --- |
| `ratchet start <id>...` | Starts each todo named, and every open todo of each step named. `--out-of-order` overrides the order rules | FMT-8, ORD-1, ORD-4, ORD-9 |
| `ratchet done <id>...` | Finishes each todo named. Given one step, finishes its todos in progress and asks for the step to close (AGC-3) | FMT-8, GATE-5 |
| `ratchet skip <todo>... -m <reason>` | Closes each todo without doing it, and appends a `skip` row with the reason | FMT-7 |
| `ratchet reset <todo>...` | Moves each todo back to open | FMT-8 |

Gates:

| Command | What it does | Defined in |
| --- | --- | --- |
| `ratchet gate <step>` | Runs the step's gate now and closes nothing | GATE-6 |
| `ratchet prove <file> --paths <paths> -- <command>` | Runs a slow command and writes a proof file when it passes | GATE-12 |
| `ratchet verify-proof <file> --paths <paths>` | Exits 0 only if the proof file still matches the paths | GATE-12 |

Views and checks:

| Command | What it does | Defined in |
| --- | --- | --- |
| `ratchet list` | The overview of every plan in the scope | STA-10 |
| `ratchet list <plan>` | The detail view of one plan | STA-11 |
| `ratchet log <plan>` | Every row of a plan's record, in order | STA-11 |
| `ratchet check [<path>...]` | Reports every problem, and fails on any | AGC-22, STA-15 |
| `ratchet fmt [<path>...]` | Formats plans. `--check` prints those that are not formatted, and fails on any | FMT-14 |

Setup:

| Command | What it does | Defined in |
| --- | --- | --- |
| `ratchet workspace init` | Creates a workspace file | DIS-7 |
| `ratchet workspace map <repo> <dir>` | Adds or changes a repository mapping | DIS-7 |
| `ratchet workspace plans <folder>` | Adds a plans folder | DIS-7 |
| `ratchet workspace commits <user\|agent>` | Sets who commits the work (AGC-8). `--global` sets the default for every workspace | DIS-4, DIS-7 |
| `ratchet workspace approval <eyeball\|none>` | Sets whether a run confirms the plan's approval in Eyeball. `--global` sets the default for every workspace | DIS-4, EYE-4 |
| `ratchet doc` | Prints the doc text: how to use Ratchet, then its commands. `ratchet doc json` prints the JSON shapes and the codes | AGC-17 |
| `ratchet install` | Installs the skill and the `ask` rules for acks and for the settings that loosen a control. `--project` writes the skill into the current repository | AGC-18, AGC-21 |

The file that describes a workspace or a repository is named `ratchet.json`
(DIS-4). A user's defaults live in a file of the same name under
`$XDG_CONFIG_HOME/ratchet/`, or `~/.config/ratchet/` when that variable is
unset.

A command is removed only after at least one release in which it still works
and prints, on standard error, that it is retired and the command that
replaces it. Its JSON is unchanged during that release. A flag is retired the
same way.

**Reason.** Every row that a user or an agent writes to the record has the same
shape: a kind, a plan or step, and sometimes a reason or names. One command for
all of them keeps the command set small.

It also keeps the event in a position that a permission rule can match. An `ask`
rule for `ratchet plan append ack` covers every ack and nothing else, because no
flag may come before the event (AGC-4).

Checkbox changes are not rows, so they have their own short commands, which are
the ones agents run most often. A skip is both, because it changes the checkbox
and records the reason.

The names are plain verbs that agents already know. An agent that has to guess
an unusual synonym does so by trying commands.

**Acceptance.**
- `ratchet --help` lists exactly the commands above, and `ratchet plan append
  --help` lists exactly the events.
- An unknown command or event is refused, naming `--help` (AGC-5).
- A Claude Code permission rule for `Bash(ratchet plan append ack:*)` matches
  an ack given as the command alone, and no other command. Whether it matches
  an ack inside a compound command, or run by its full path, is not measured,
  which is why AGC-19 tells agents to run it alone.
- With a command marked retired, running it prints the replacing command on
  standard error and does what it did before.

**Rejected.**
- **A command for each kind of row**, such as `ratchet ack` and `ratchet park`.
  This made eight commands that differ only in the row they write, and a
  permission rule works as well on the event word.
- **A separate command to close a step.** Only Ratchet closes a step, so a
  command named for closing would promise what the caller cannot do.
- **Acks as a flag on `done`.** The permission rule would have to match the
  flag, and ORD-4 records why that is unreliable.
- **The sweep as its own command.** It answers the same question as verify,
  whether the gates of closed steps still prove them, and differs only in cost.

### AGC-2. A command takes several IDs, and checks every one before it writes

**Requirement.** `start`, `done`, `skip` and `reset` take any number of IDs.
Ratchet resolves every ID first. If any is unknown, of the wrong kind, or
ambiguous, the command refuses and writes nothing. It then applies the
transitions plan by plan. A refusal that applies to one todo, such as starting
a done todo, refuses that todo, applies the rest, and the command exits 1.
The changes to one plan are made in one write (see
[concurrency.md](concurrency.md)), so a failure partway through never leaves a
plan with only some of its accepted changes.

Several IDs may be given in one argument, separated by spaces or commas. An ID
given twice counts once.

Each ID has its own result. A plan whose write fails gives each todo it would
have changed the code `io`, with a message that begins with the ID, and the
other plans are still written. A write can fail after the file was replaced, when
its folder cannot be flushed, and the message then says that the file was
changed. A refusal of the whole command, `{"error": ...}` in JSON, means that
nothing was written. In text, standard output has a line for each ID that
succeeded and none for any other, and standard error has each refusal.

`done` with a step ID takes that one ID and no other. A step given beside
other IDs is refused.

**Reason.** Agents batch IDs, and a typo halfway through a list should not leave
half of it applied. Once every ID is known to be valid, a refusal for one todo
is about that todo's state, so the others can proceed and the exit code reports
that not everything did.

One argument may contain several IDs because agents build ID lists in shell
variables. In a survey of 52 transcripts, the shell failed to split a variable 6
times.

A step is closed on its own because a close runs gates and may wait for acks, so
its output and exit code should be about the close alone.

**Acceptance.**
- `ratchet done t-aaaaaa t-bbbbbb` where the second does not exist writes
  nothing, and names the list command (ID-6).
- `ratchet start "t-aaaaaa t-bbbbbb"` starts both.
- `ratchet start` on one open todo and one done todo starts the first,
  refuses the second naming `ratchet reset`, and exits 1.
- `ratchet done s-aaaaaa t-bbbbbb` is refused, saying a step is closed on its
  own.

### AGC-3. `done` on a step finishes what was started, and asks for the close

**Requirement.** `ratchet done <step>`, in order:
1. if the step is closed, says so and exits 0, unless a run's hold or a park
   refuses the command first (FMT-8). Otherwise refuses if any todo in the step
   is open, listing each with its ID and naming `ratchet start <step>`. Where
   step order or a dependency would refuse that start, it says so, and names
   what ends the hold in its place: for an earlier step, `ratchet start` on the
   first one that is not closed, or `ratchet done` on it when it has no open
   todo, and the list command when it waits for acks or the plan waits on a
   dependency. Nothing runs and nothing is written.
2. finishes every todo in progress. One that another command starts while the
   gate runs stays in progress (CON-6).
3. runs the gate (GATE-5), reusing passes that still hold (GATE-7).
4. if the gate fails, or files changed while it ran (GATE-2): writes the gate
   rows, does not close the step, prints the failing command's output or the
   changed paths, and exits 1.
5. if the gate passes and the step needs no ack, or every ack is given:
   closes the step and exits 0.
6. if the gate passes and an ack is missing: appends a `checked` row, which
   leaves the step waiting for acks, says which acks are missing, and exits 0. A
   step already waiting, whose passes all still hold, gets no second row.

Ratchet writes the todo changes and the gate rows even when the step does not
close.

**Reason.** Todos in progress are finished automatically because agents finish
every todo in one call just before asking for a close, so requiring a separate
call protects nothing. An open todo stops the command because finishing it would
record work that nobody claimed to have done.

A failing gate leaves the todos finished. Undoing the finish would return the
step to its earlier state with nothing to show why, while a working step's
status shows the failure.

A step waiting for acks exits 0 because the command did everything it could: the
work is finished and proved. A harness would treat a non-zero exit as an error,
when this is a normal hand-off.

**Acceptance.**
- A step with one open todo refuses, lists it, and runs no command.
- A step with two todos in progress and a passing gate with no acks closes,
  and both todos are done.
- A step with a failing gate leaves its todos done, the step working, and
  exits 1.
- A step with a passing gate and one missing ack exits 0, and `ratchet list`
  shows it waiting for acks.

### AGC-4. Global flags and variables

**Requirement.** Every command accepts these flags anywhere after its command
words: `ratchet`, the command, any subcommand, and the event of
`plan append`. A flag before the last of those words is refused (AGC-5).

| Flag | Meaning | Defined in |
| --- | --- | --- |
| `--plan <file>` | The scope is one plan file | DIS-1 |
| `--dir <folder>` | The scope is a folder of plans | DIS-1 |
| `--workspace <file>` | The scope is the workspace file named | DIS-1 |
| `--json` | Print JSON in place of text (AGC-13) | |
| `--by user` or `--by agent` | Who ran the command, overriding the environment | STA-3 |
| `--via <name>` | The tool that ran the command on someone's behalf | STA-3 |
| `-m <text>`, `--message <text>` | The reason or note a row carries | STA-2 |

`ratchet list` also takes `--all`, which shows finished and parked plans,
`--group <name>` and `--priority <level>` (ORD-14, ORD-16). `--priority P1`
shows P1 and the levels above it. Both filter the overview, and either one
given with a named plan is refused as `usage`, since the detail view of one
plan has nothing to filter.

These variables are read:

| Variable | Meaning | Defined in |
| --- | --- | --- |
| `RATCHET_BY` | `agent` marks the caller as an agent | STA-3 |
| `RATCHET_GATE_SLOTS` | The number of machine-wide gate slots | GATE-10 |
| `RATCHET_GATE_SLOT` | Set by Ratchet for a gate's commands: the slot already held | GATE-10 |
| `NO_COLOR` | Turns off color at a terminal | AGC-12 |
| `RATCHET_DEBUG` | `1` adds the stack to an error's message | [engineering.md](engineering.md), ENG-6 |

A reason is required on `skip` and on the `park`, `block` and `reopen`
events, and refused as empty.

**Reason.** Flags come after the command words because a permission rule matches
the start of a command. If a flag were allowed earlier,
`ratchet --by user plan append ack` would not match a rule written for
`ratchet plan append ack`. This order also lets an agent append a flag to a
command it copied. The scope flags are the same on every command so that a hint
can include them (AGC-7).

**Acceptance.**
- `ratchet list --json` prints JSON. `ratchet --json list` and
  `ratchet plan append --by user ack s-3a9f1c reviewed` exit 2.
- `ratchet plan append park p-7c41e09a` with no reason is refused, naming
  `-m`.

### AGC-5. Unknown commands, flags and extra arguments are refused

**Requirement.** An unknown command, an unknown flag, a missing argument and
an extra argument are each refused with exit code 2, naming what was wrong and
`ratchet --help`. So are a flag given an empty value, a value for a flag that
takes none, a value that is not one of those a flag allows, and a flag given
twice, since taking one of the two values would ignore the other silently. Ratchet never
guesses a near command. `--help` after a command word prints that command's
flags, all but `--out-of-order` (ORD-4), whose name no message about the command
line holds either.

**Reason.** Running a command close to what was typed would change a plan the
caller did not mean to change. Exit code 2 separates a mistake in the command
line from a refusal about the plan, which is exit code 1 (AGC-14).

**Acceptance.** `ratchet lst`, `ratchet list --bogus`, `ratchet plan append
approve <plan>` and `ratchet log` with no plan each exit 2 and name `--help`.

## Hints

### AGC-6. After every command that changes a plan, and after `list`, one line says what to do next

**Requirement.** In text output, each command that changes a plan, and every
`list`, ends with one line that begins `next:` and names the next action for
each plan it changed. One function computes it, from the plan as the command
left it. It uses which command ran only where a row or the text below says so.
`ratchet fmt` prints no hint, since it changes no state. In order:

| State of the plan | The hint |
| --- | --- |
| The plan cannot be read, or another file has its ID | fix the file, with the error and its line |
| The plan is parked | stop. The park's reason, and `ratchet plan append unpark <plan>` for after the user agrees |
| The plan has no steps | write its steps in the file, then `ratchet list <plan>` |
| The command was `ratchet done` on a step, which is now waiting for acks | the hint for a step waiting for acks, below, for that step |
| The first step that is not closed is blocked, or a step with a todo in progress is | stop and tell the user the reason. `ratchet plan append unblock <step>` for after it is resolved |
| A todo is in progress in a step that is not closed | finish it, with its ID and text, then `ratchet done` on it |
| Every todo is done or skipped in a working step, or in the first step that is not closed, the step is not waiting for acks, and its gate is unknown (FMT-10, DIS-6) | fix what makes it unknown, a block that cannot be read or a repository that is not mapped, then close |
| The same, with a gate that is known or none, and the step is reopened (STA-4) | make the change the reopen asks for, with its reason, then `ratchet done <step>` |
| The same, not reopened, and the step needs acks | `ratchet done <step>`, which runs the gate, if the step has one, before it waits for the acks (GATE-5) |
| The same, with a gate and no acks | `ratchet done <step>` to close it, which runs the gate. `ratchet gate <step>` runs it first without closing |
| The same, with no gate and no acks | `ratchet done <step>` to close it |
| The first step that is not closed is waiting for acks | stop and hand back to the user, naming each missing ack with its `claim` (FMT-9). After the user approves: `ratchet plan append ack <step> <name>...`, with every missing name written out |
| Every step is closed | stop. The plan is finished, unless a finding keeps it from that (STA-6, ORD-9), and then the hint names the finding. After the command that closed the last step, ask the user if the work should be committed. Then `ratchet list` |
| The plan is waiting on a dependency | the dependency, by title and ID, and that the plan can start once the dependency is met. For a parked dependency, the park's reason too |
| Every step before landing is closed, and no todo in an after-landing step has been started | stop. The plan is ready to land, unless a finding keeps it from that (STA-6, ORD-9), and then the hint names the finding. After the command that closed the last step before landing, ask the user if the work should be committed. `ratchet start <step>` on the first after-landing step is for after the work has landed |
| The first step that is not closed is working | `ratchet start <todo>` for its first open todo, with its text |
| The first step that is not closed is open | `ratchet start <step>` to begin it, with its title |

The first row that applies gives the hint. When several steps match one row, the
hint is for the first of them in the plan.

Where agents commit (AGC-8), the hint after a step closes says to commit what is
not yet committed of that step's work now, the plan file included, and the rows
for a plan that is finished or ready to land say so with no question about
committing. While a run holds the plan, no hint mentions committing or names an
ack, one written in a reopen's reason included, and those rows say only that the
plan is finished or ready to land. In every row that would name
`ratchet done <step>`, it says that the run closes the step when the executor
ends its turn as done (RUN-3).

After a start, the hint also says that a todo must not be left in progress: it
is finished or reset. When the started step needs acks and no run holds the
plan, it says that `ratchet done` on the step will hand back to a user.

The overview's hint never names a particular plan. With todos in progress in the
plans shown, it names `ratchet done` and `ratchet reset` for them. Otherwise it
prints `ratchet list <plan>` for a plan's detail, the one placeholder a hint
holds (AGC-7).

**Reason.** The hint is where an agent looks for its next command, so it must
always agree with what Ratchet will allow. When each command wrote its own hint,
the hints drifted. In one tool built that way, the hint after the final todo of
a step that needed an ack said to close the step, and an agent that followed it
claimed the review itself. One function that reads the plan after the write
gives the same answer whether the agent finished the todos one at a time or all
at once.

The agent always asks for the close with `ratchet done <step>`. If the step has
acks, it then waits for the user, and the hint after that close says to hand
back. Every ack is a user's claim by definition, so the step's acks alone decide
whether the agent stops there. The gate runs first (GATE-5), so the user is
asked only about work whose gate passed.

The overview does not suggest a plan because it has no information about which
plan a user wants next. Suggesting a todo from whichever plan sorts first would
make that choice arbitrarily.

**Acceptance.**
- After `ratchet done` on the final todo of a step with ack `tearout-matched`,
  the hint is `ratchet done <step>`. After that close, the hint says to stop,
  and names `ratchet plan append ack <step> tearout-matched` as the command
  for after approval.
- Finishing a step's three todos in one call and in three calls leaves the
  same final hint.
- After the final step closes, the hint asks for the user's word on
  committing, and names no git command.
- Where agents commit, the hint after a step closes says to commit its work,
  and names no git command.
- With nothing in progress, the overview's hint names no particular plan.
- After one of a step's three todos is done, the hint names `ratchet start` with
  the next open todo.
- After one of two todos in Step 2 of a plan not yet started is skipped, the
  hint is `ratchet start` on Step 1.
- A waiting plan's hint names the dependency and no `ratchet start`.
- After a step waiting for acks is reopened with a reason, the hint gives that
  reason before it names `ratchet done`.
- After the last step before landing closes, the hint says that the plan is
  ready to land.

### AGC-7. A command printed in a hint or refusal runs as shown

**Requirement.** A command in a hint or refusal carries the scope flag the
caller used (`--plan`, `--dir` or `--workspace`), and none when the scope came
from the workspace file found by walking up. In the brief of a run every command
carries `--workspace` as well, and the paths are absolute (RUN-6). A plan in a
printed command is named the way plan arguments take it. Every ID and ack name
is written out, with no placeholders. An argument that a terminal would not show
as it is, because it holds a control character, a bidirectional control, a line
separator or bytes that are not UTF-8, is written in the `$'...'` form with
those bytes escaped, which bash, zsh and ksh turn back into the argument. A
POSIX `sh` such as dash does not read that form. The exceptions are `<plan>` in the
overview's hint (AGC-6), `<dir>` where a repository is not mapped and `<folder>`
where a workspace file lists no folder of plans, since Ratchet cannot know
them. Free text the caller must supply, such as a reason, is
shown as `-m <reason>`. A command printed for a missing reason, by `done` on a
step or by `plan append ack` carries any `--by` and `--via` the caller gave,
since an agent that runs it from a terminal without `--by` could be recorded as
a user (STA-3).

**Reason.** Agents copy printed commands exactly. A printed command that fails
in the agent's shell is worse than no hint, because the agent then improvises.
Hints once omitted the scope flag, and every printed command failed under that
flag until a test caught it.

**Acceptance.** A test follows the hints. Starting from `ratchet list <plan>` on
a two-step plan, one with a gate and one with an ack, it runs the first command
each `next:` line or refusal names, answers the hand-back as a user would, and
repeats until the hint says to stop. It runs once under `--plan`, once under
`--dir`, and once from inside a workspace, and fails if any printed command
fails or any output has no hint.

### AGC-8. Who commits is a setting, and no hint names an override

**Requirement.** The `commits` setting says who commits the plan's work: `user`
or `agent`. The workspace file's value wins, then the user's default, then
`user` (DIS-4).
- With `user`, the hint asks when the plan is finished: after the command that
  closes its last step, or its last step before landing. It then tells the agent
  to stop and get the user's answer. In a plan with after-landing steps it asks
  a second time after the last of them, since that work comes after the first
  commit. After any other close the hint names the next step and does not
  mention committing, and `list` never asks.
- With `agent`, the hint after each step closes tells the agent to commit that
  step's work before starting the next.

An executor never commits. In a run, Ratchet itself commits each step's work at
its close, or before pausing for its acks, when the setting is `agent`, and
commits nothing when it is `user` (RUN-12). While a run holds a plan, no hint
about it mentions committing.

No output names a git command that changes a repository, except the warning
about a scratch worktree that Ratchet could not remove (ENG-6). The hint says to
commit, and the agent chooses how.

No refusal, hint or other output names `--out-of-order` (ORD-4).

While a run holds a plan (see [runs-and-executors.md](runs-and-executors.md)),
no output about that plan names the `plan append` events `ack`, `ready`,
`unready`, `park`, `unpark` or `reopen`. The two exceptions are `ratchet log`,
which prints the rows as they are, and `ratchet plan run` itself, whose output
the executor does not see. The hand-back hint says to stop, and that the run
will pause for the user.

**Reason.** An agent follows the hint every time, so the hint has to match the
setting, which depends on how the user works. A user who reviews the work before
it is committed wants the agent to stop when it is all there. An agent working
alone, as in a cloud session, is better off committing at each step's close,
where the work is proved, because asking there would stall it.

In a run Ratchet commits, because only Ratchet knows when a step's gate passed.

The hint names no git command because some projects commit plans and code in
different repositories. The agent commits where its harness says.

With `user`, asking after every close would stop the agent at each step for an
answer the user gives once. The work of all the steps is then in the working
tree together. What each step changed can still be found, because its `start`
and `close` rows hold the fingerprints of the files (STA-2). A fingerprint is a
git tree written without a commit, a branch or a change to the index (GATE-8),
so nothing has to be undone. Git may remove an old tree that no commit refers
to.

No output in a run names the ack command because a local model once ran a close
with an ack flag right after a refusal that ended with that command
([overview.md](overview.md#who-may-do-what)). A Claude Code executor in a run
has a shell, so Ratchet removes the ack command and the other events above from
its output, as well as from what its permission settings allow.

**Acceptance.**
- A test collects the output of every refusal and hint in this document, and
  finds no `--out-of-order` and no `git commit`.
- With a run holding a plan, the hint after the final todo of a step with an
  ack does not contain `append ack`.
- With `commits` set to `agent` in the user's defaults and `user` in the
  workspace file, the hint after the last close asks for the user's word, and
  the hint after an earlier close names the next step and no commit.
  `ratchet list` on the finished plan does not ask.
- With `commits` set to `agent` and a run holding the plan, no hint mentions
  committing.

### AGC-9. Hints are text only, and change nothing

**Requirement.** `--json` output has no hints. A hint never changes what a
command does, its exit code, or its JSON.

**Reason.** A program that reads JSON decides from the state itself, and a hint
is advice for a reader of text. If a hint could change behavior, the same
command could have different results in the two output modes.

**Acceptance.** Every command's JSON output, compared with and without the
code that writes hints, is the same.

## Refusals

### AGC-10. A refusal says what went wrong and the exact command to fix it

**Requirement.** Every refusal says what stopped the command and, where a
command fixes it, prints that command in full (AGC-7). These are the refusals
other documents define, with what each prints:

| Refusal | Code | Prints | Defined in |
| --- | --- | --- | --- |
| An ID no item has | `unknown-id` | that IDs change when text is edited, and the list command | ID-6 |
| A step ID where a todo ID belongs, or the reverse | `wrong-kind` | both kinds | ID-6 |
| An ambiguous ID or plan name | `ambiguous` | every match | ID-7, DIS-3 |
| A plan name with no match | `no-match` | up to five plans whose path contains it, and the list command | DIS-3 |
| A file that is not a plan | `not-a-plan` | `ratchet plan init <file>` | ID-1 |
| No scope | `no-scope` | the three ways to name one | DIS-1 |
| A start ahead of an open step | `out-of-order` | the open step and what it needs: `ratchet done <step>`, or the missing acks | ORD-1, ORD-3 |
| A start or a run in a waiting plan | `waiting` | each dependency not met, by title, ID and count | ORD-9 |
| In a plan a run holds, a start with the override, `ratchet done` on a step, or `ratchet fmt` | `held-by-run` | the run, and for `done`, that the run closes the step when the attempt ends | ORD-4, RUN-2 |
| `--after-landing` with a step before landing not closed, or with no after-landing step | `before-landing` | the open step, or that the plan has no after-landing step | RUN-1 |
| Starting a done or skipped todo, or finishing a skipped one | `todo-finished` | `ratchet reset <todo>` | FMT-7, FMT-8 |
| Finishing an open todo | `todo-not-started` | `ratchet start <todo>` | FMT-8 |
| A step given to `done` beside other IDs | `step-alone` | `ratchet done` with the todos, then `ratchet done <step>` | AGC-2 |
| A reopen of a step that is not closed and has no `checked` row that counts | `not-reopenable` | the step's status | STA-4 |
| A change to a plan whose ID another file has, other than a ready mark or a run, which are refused as `plan-has-findings`. Under `--plan`, another file with the named plan's ID is left out and refuses nothing (DIS-3) | `duplicate-plan-id` | both files, and how to give the copy a new ID | ID-2 |
| Skipping a done todo | `skip-done` | `ratchet reset <todo>`, then the skip | FMT-7 |
| A skip, park, block or reopen with no reason | `reason-required` | the same command with `-m <reason>` | FMT-7, STA-2 |
| A todo change, an ack or a block in a closed step | `step-closed` | for a todo or a block, `ratchet plan append reopen <step> -m <reason>`. For an ack the close did not count, that the step is closed and needs none | STA-4, GATE-5 |
| `done` on a step with open todos | `open-todos` | each open todo, and `ratchet start <step>`, or what ends the hold where that start would be refused | AGC-3 |
| A close of a step with a line that looks like a checkbox and is not one | `unknown-mark` | each line, and `ratchet check` | FMT-6 |
| A close with an unreadable step block | `unreadable-block` | the block's line, and `ratchet check` | FMT-10 |
| `ratchet gate` on a todo | `gate-on-todo` | the step's `ratchet gate` command | GATE-6 |
| A run on a plan that is not approved | `not-approved` | the plan's approval, and that a run needs a plan that is marked ready and that the user has approved | ORD-7 |
| A ready mark or a run on a plan with one of the findings STA-9 lists | `plan-has-findings` | each finding, and `ratchet check <file>` | STA-9, RUN-1 |
| A change to the work of a parked plan: a todo mark, a close, an ack, a block or unblock, a reopen, `ratchet gate` or a run | `parked` | the park's reason, and `ratchet plan append unpark <plan>` | STA-7, RUN-1 |
| An ack on a step that is not closed and not yet waiting for acks | `ack-too-early` | `ratchet done <step>` | GATE-5 |
| An ack the step does not declare | `undeclared-ack` | the ack names the step declares, or that it needs none | GATE-5 |
| An event whose `by` the table in STA-2 does not allow, an event a run's hold refuses, or a settings change only a user may make | `not-allowed` | who may make the change, and that a user must | STA-2, RUN-2, AGC-21 |
| A second run on a plan a run holds | `run-active` | the process that holds it | RUN-2 |
| A run in a workspace that sets no `logs` folder | `no-logs` | the workspace file, and the `logs` key to add | RUN-13 |
| `claude` not on the `PATH`, for `ratchet install` or a run with `claude-code` | `missing-program` | the program | AGC-18, RUN-1 |
| A `--plan` that is not a file, a `--dir` that is not a folder, a missing folder given to `workspace map` or `workspace plans` or listed in the workspace's `plans`, a missing `--workspace` or `--input` file, or a `plan init` path that is a folder, a link to nothing, in a folder that is not there, or of a file that goes while the command waits | `no-such-path` | the path, and what was expected there | DIS-1, DIS-2, DIS-7, RUN-4 |
| A local run with no container engine, no image, or images that differ | `container` | what is missing, by name | RUN-11 |
| A settings file, a folder or file of the scope, or a working directory that cannot be read, a plan file that is missing or cannot be written, a change that cannot be made by lines, a folder that cannot be flushed after a write, a lock that cannot be taken, a machine state folder that cannot be made, a run log line that cannot be written, or a run log in a newer format | `io` | the path, and the system's error or both format versions | CON-1, CON-5, GATE-10, RUN-13 |
| A target ID gone or changed while the command ran | `id-changed` | the ID, and the list command | CON-3 |
| A close whose gate, acks or todos changed, or whose step was reopened, while the gate ran | `gate-edited` | the step, and `ratchet done <step>` | CON-6 |
| A gate, or for a run a `files` or `reads` path, whose repository is not mapped or is mapped to a missing directory; or a gate whose directory leaves its repository, or whose plan has no workspace file | `unmapped-repo` | the repository, the workspace file, and `ratchet workspace map <repo> <dir>`, after `ratchet workspace init` when there is no file. For a directory that leaves its repository, the directory and the reason, with no command | DIS-6 |
| A run on a plan that names a repository outside git, or one with no commit | `not-in-git` | the repository and its directory, and that it needs to be a git repository with a first commit | RUN-1, DIS-6 |
| A settings file with an unknown key, a wrong type, a newer version or a repository mapped to a subfolder of a git work tree, or a bad value in `RATCHET_GATE_SLOTS` | `bad-settings` | the file or variable, the key, and for an unknown key the nearest known one | DIS-4, GATE-10 |
| A settings change to a tracked `ratchet.json` | `settings-tracked` | the change for the user to commit | DIS-7 |
| A plan that cannot be read: front matter, two items with one ID, or a newer format version | `unreadable-plan` | the file and line, and `ratchet check`. `plan init` gives no command and says to correct the file, because check reports nothing about a file that is not a plan | FMT-2, ID-7, FMT-13 |
| `plan init` on a file that already has an ID, or any `plan` key | `has-id` | the ID, where the key holds one | ID-1 |
| A step's gate that failed, or files that changed while it ran | `gate-failed` | each failing command and its log, or the changed paths, and the command that runs the gate again: `ratchet done <step>` after a close, `ratchet gate <step>` after that command | GATE-2 |
| A run whose approval Eyeball does not confirm | `approval-unconfirmed` | what Eyeball answered, and what to do | EYE-4 |
| `ratchet install` over a skill it did not install, or with a marketplace named `ratchet` from another source | `skill-conflict` | the path or the source, and for a marketplace, `claude plugin marketplace remove ratchet` then `ratchet install` | AGC-18 |
| `prove` or `verify-proof` outside a git repository, or with paths that contain the proof file | `bad-proof-paths` | the directory, or the proof file and the path that contains it | GATE-12 |
| A command-line mistake: an unknown command, event or flag, a flag in the wrong place, a flag the executor does not take, or for `plan init` a new file whose name does not end in `.md`, `--title` for a file that exists, or a title that is not the text of a one-line heading, a reason or a `--via` that is not UTF-8, or a `plan init` of a settings file | `usage` | `--help` | AGC-5, RUN-1 |

A refusal writes nothing, except where AGC-2, AGC-3, GATE-5, CON-6 or CON-8 says
what is written first, and where CON-1 says that a file was changed and its
folder was not flushed.

Every refusal has one code from this table. A code names the kind of
refusal, not its wording: the message and the printed command may change, and
a code is never renamed or reused for another kind. A new kind of refusal
gets a new row and a new code. In JSON a refusal is an error object (AGC-13)
whose `code` is the code and whose `fix` holds the printed commands. The
engine returns refusals as one Go type holding the code, the message, the fix
and the items, and callers such as Boss branch on the code (ENG-2). A
command-line mistake exits 2, and every other refusal exits 1.

A refusal that a local executor's tool returns to the model in a run, such as a
`read` outside the step's lists (RUN-10), is a tool result in the run's
conversation. It is not a command's refusal and has no code.

**Reason.** An agent cannot skip a refusal, because the command did not happen.
If the refusal ends with the command to run, the agent runs it. If it only
describes the problem, the agent guesses, and guessing is how agents come to use
overrides.

ORD-4 and AGC-8 are deliberate exceptions. Where the fix is an override, or in a
run one of the events AGC-8 withholds, the refusal instead names the step to
finish or the user to ask.

The code never changes, which lets the wording improve. Without a code, a
program that wraps Ratchet, or a test, would have to match the message text, and
every rewording would break it.

**Acceptance.** One test per row above triggers the refusal, checks the
printed command is present and complete, runs it where it is a fix, and checks
that it succeeds or moves to the next refusal in the chain. The same test
checks the code in the JSON. A test in the sense of ENG-16 fails when the
engine can return a code that is not in the table.

### AGC-11. Ratchet refuses where it cannot be sure

**Requirement.** Where Ratchet cannot tell what a plan or a command means, it
refuses instead of choosing the likeliest meaning. The cases are defined where
they arise:
- no scope (DIS-1), an ambiguous name (DIS-3, ID-7)
- an unknown front matter key or a bad step block (FMT-2, FMT-10)
- an unresolved dependency (ORD-9)
- a fingerprint that cannot be taken, which means no reuse (GATE-7)
- a gate edited while it ran (CON-6 in [concurrency.md](concurrency.md))
- a change to a file Ratchet did not expect, found before writing, where the
  target can no longer be found (FMT-12)
- a missing plan file, which is never created by a write (CON-5).

**Reason.** A tool that reads leniently turns a typo into a step with no gate.
One such tool, given a misspelled gate key and a misindented step block, closed
the step and the plan with exit 0, ran nothing, and then deleted the misspelled
key when it wrote the status. A refusal costs the caller one fix. A wrong guess
can close a step that proves nothing, and the output does not say so.

**Acceptance.** Each requirement cited carries its own test. This one adds a
fixture with a misspelled gate key and a misindented block, and checks that
no command can close its step.

## Output

### AGC-12. Text output is shaped for an agent reading the first screen

**Requirement.** Text output leads with what matters most. `ratchet list`
starts with one line giving the number of open plans, and how many finished
and parked plans are not shown with the flag that shows them. The todos in
progress come next, and then the plans (STA-10).

Whenever output leaves something out, it says how much, and which flag brings it
back. These are never left out: a plan Ratchet cannot read, a plan with a step
block it cannot read, a plan with a todo in progress, and a plan named on the
command line. A parked or finished plan is still left out when it has a todo in
progress or a step block that cannot be read, since the first line counts it.

A wrapped todo's later lines are indented under its text, so that a search
for a checkbox mark finds only todos.

Text that comes from a plan, a settings file or a file name is not trusted in a
terminal. In text output, a control character, a bidirectional control and a
line or paragraph separator are written as escapes such as `\x1b` and
`\u202e`, so no such text moves the cursor, changes a color, reorders a line or
starts one. JSON output writes them as `\u` escapes, which leaves each string's
value as it was.

Output contains no list of fields or flags. `--help` holds those. Nor does it
explain how IDs are made. `ratchet doc` holds that (AGC-17).

At a terminal, output may add alignment, color and symbols, unless `NO_COLOR`
is set. When standard output is not a terminal, it prints plain text. The
two carry the same facts, and only standard output being a terminal decides
which is printed.

**Reason.** The header line and the todos in progress come first because a
harness keeps only the beginning when it shortens long output. In one measured
workspace, a bare listing printed 377 KB over 5,337 lines, and 88 of its 106
plans were finished or set aside. The harness kept 2 KB, enough for two plans.

Field lists and explanations are left out because a sentence repeated in every
listing is read on every call and is only useful the first time. Wrapped todo
text is indented because, when it was printed from the first column, a search
for in-progress marks found 18 lines of prose.

Presentation depends only on whether standard output is a terminal. An agent's
shell is not one, so the same command prints the same text for an agent every
time.

**Acceptance.**
- A scope of 100 finished plans and 2 open ones prints a listing whose first
  line names the 100 not shown and `--all`.
- A plan with an unreadable front matter appears in the overview with its
  error, even when every other plan is finished.
- A todo wrapped over three lines prints its second and third lines indented.
- The same listing, piped and at a pseudo-terminal, carries the same plans,
  words, flags and counts.

### AGC-13. Every command can print JSON, and JSON is a contract

**Requirement.** Every command accepts `--json`. JSON output carries both
status values and every fact the text shows, and never the word or flags
(STA-6, STA-13). IDs, states and hashes are strings. The JSON field names are
defined by types kept apart from Ratchet's internal types, so a change to an
internal name never reaches the output.

A command that changes plans prints one result per ID given, in the order
given. Each result has the ID, its kind, the state before and after, whether
it succeeded, and an error when it did not. A step's close adds its gate runs,
whether each was reused, the acks counted, and the step's status after.

`ratchet gate` also prints its document when it did not succeed, with an `error`
that says why, unless the gate was canceled, which has no error code. `passed`
says what the commands gave, whether or not they could be recorded (GATE-6).

A failed close still prints its result document, with the gate runs, so a caller
can read what failed. A refusal that stops the whole command prints
`{"error": ...}` with an error object, and exits 1. That covers finding the
scope, reading a plan, resolving an ID (AGC-2), a rule about the arguments as a
whole, such as `step-alone` or `reason-required`, and every refusal of a command
whose document has neither `results` nor `plans` with an `error`. A refusal of
one plan by `ratchet fmt` is that plan's `error`. In a document with `results`,
a refusal of one ID is the `error` of that ID's result, even when the command
was given one ID. For `plan init`, what the file itself is refused for,
`has-id`, `duplicate-plan-id`, `unreadable-plan`, `no-such-path` for a file
that went while the command waited, or `io`, is the `error` of its
result, and a mistake in the path, the flags or the scope is `{"error": ...}`.

JSON goes to standard output, and a gate's live output goes to standard error
(AGC-15), so the document can be read whole. A command-line mistake with
`--json` given prints an error object with the code `usage` and exits 2.

An error that is not a refusal (ENG-6), such as a failed system call that no row
of AGC-10 covers, has no code and prints no document, with or without `--json`.
Its message goes to standard error, standard output stays empty, and the command
exits 1. A caller treats empty standard output with exit 1 as a failure it cannot
branch on. `ratchet check` is the exception: it prints its findings and then
each failure to check something, which can be a refusal or not, as text on
standard error (AGC-22). Standard output holds the one document, and the command
exits 1.

The documents and their fields are below. Field names are in `snake_case`. A
field marked optional is left out when it has no value, and never written as
`null`. The one place `null` appears is a row of `ratchet log`, which holds what
the record holds (STA-2). Times are strings in RFC 3339 with a UTC offset. Every
field not marked optional is present, and later versions only add fields. Every
document except an error also holds `workspace`, optional, the path of the
workspace file the command used (DIS-5).

An error object:

| Field | Type | Holds |
| --- | --- | --- |
| `code` | string | the refusal's code (AGC-10) |
| `message` | string | what stopped the command, as the text output says it |
| `fix` | list of strings, optional | the commands that fix it, each in full (AGC-7), to run in order. Left out where the text prints none, and it never holds a command the text would withhold (RUN-2, AGC-8) |
| `items` | list, optional | what the message names, each an object with optional `id`, `title`, `path` and `count`: the matches of an ambiguous name, the dependencies not met, the open todos, or the acks a step declares |
| `path`, `line` | string, integer, optional | the file and line a problem is at, for an unreadable plan or block |
| `change` | string, optional | for `settings-tracked`, the text for the user to commit (DIS-7) |

The result document of a command that changes plans (`start`, `done`, `skip`,
`reset`, `plan append`, `plan init`) is `{"results": [...]}`, one result per ID:

| Field | Type | Holds |
| --- | --- | --- |
| `id` | string | the ID or plan name as given |
| `ok` | boolean | whether this ID did what was asked. A step left waiting for an ack is `true` (AGC-14) |
| `kind` | string | `todo`, `step` or `plan` |
| `plan` | string | the plan's path |
| `before`, `after` | object, optional | the item's state: `state` for a todo (FMT-6), `status` for a step (STA-4), `approval` and `work` for a plan (STA-6). `before` is left out by `plan init`, whose file was no plan with an ID. Both are left out of a refused `plan init`, and `after` of every refused result |
| `plan_id` | string, optional | the ID that `plan init` wrote |
| `error` | error object, optional | why it did not succeed. A failed gate has the code `gate-failed` |
| `notes` | list of strings, optional | what the text output adds about a change that succeeded, such as the steps a ready mark found with no gate and no ack (STA-9) |
| `close` | object, optional | for a step that `done` or the last ack asked to close (AGC-3, GATE-5): `gates`, a list of gate runs; `acks`, with `declared` and `given`, lists of names; and `status`, the step's status after |

A gate run:

| Field | Type | Holds |
| --- | --- | --- |
| `command` | string | the command as declared |
| `repo`, `dir` | string | where it ran (GATE-1) |
| `outcome` | string | `passed`, `failed`, `timed-out`, `canceled`, `reused`, or `not-run` when an earlier command in its directory failed (GATE-3) |
| `exit` | integer, optional | its exit status, when it exited on its own. Left out for a reused pass, as is `log` |
| `signal` | string, optional | the signal that ended the shell that leads its group, such as `SIGKILL`. A signal that ends the command shows in `exit` (GATE-2) |
| `error` | string, optional | why it could not start, such as a missing directory (DIS-6). Its outcome is `failed` |
| `seconds` | number | how long it ran. 0 when reused or not run |
| `at` | string, optional | left out when it was not run. Otherwise when it ran, or for a reused pass, when the original run was recorded |
| `log` | string, optional | the path of its log (GATE-16), left out when there is none or it has been removed |
| `log_error` | string, optional | why the log is incomplete (GATE-16) |

The overview, `ratchet list`:

| Field | Type | Holds |
| --- | --- | --- |
| `open` | integer | the number of open plans, those that cannot be read included |
| `hidden` | object | `finished` and `parked`, integers, the counts not shown, and `filtered`, optional, the count of plans, finished and parked ones among them, that `--group` or `--priority` leaves out. `finished` and `parked` count only plans that `--all` would show |
| `in_progress` | list | each todo in progress in the plans shown: `plan`, `step`, `step_title`, `todo` and `text`, all strings |
| `plans` | list | a plan summary for each plan, in the text view's order |

A plan summary:

| Field | Type | Holds |
| --- | --- | --- |
| `id`, `path`, `title` | string | the plan |
| `priority`, `group` | string, optional | ORD-14, ORD-16 |
| `approval`, `work` | string | the two values, as the words in STA-6's tables |
| `step_counts` | object | `closed` and `total`, integers |
| `waiting_on` | list | each dependency not met, as in `dependencies` below |
| `ready_to_land` | boolean | ORD-6 |
| `warnings` | list | each problem a listing reports about the plan without failing: `code`, `message` and `line` (optional). The code is the finding's (AGC-22), or `title-missing` (FMT-3) |
| `blocked`, `started_ahead`, `detached` | integer | the counts (STA-6) |
| `run` | object, optional | when a run on this machine holds the plan: `pid`, an integer, and `started`, a time, each optional, since a run that has just taken the lock may not have written them (RUN-2) |

A plan that cannot be read is a summary holding only `path` and `error`, an
error object with the code `unreadable-plan` and its `line` (STA-13), or with
the code `duplicate-plan-id` when another file has its ID.

The detail view, `ratchet list <plan>`, is one plan summary with these added:

| Field | Type | Holds |
| --- | --- | --- |
| `ready_at` | string, optional | the time of the latest `ready` row |
| `parked_reason` | string, optional | the reason of the park row, for a parked plan |
| `dependencies` | list | every dependency: `entry`, the text in `depends_on`, `met` (boolean), `parked_reason` (optional), `reason` (optional), why a dependency that is not parked is not met where counts would not show it, and `id`, `title`, `closed` and `before_landing`. An entry that names no one plan has only a `reason` beside `entry` and `met`, and one whose plan cannot be read, or has a finding that holds it back, has no `closed` or `before_landing` |
| `waited_on_by` | list | each plan that names this one and is not finished (ORD-11): `id` and `title` |
| `steps` | list | each step: `id`, `title`, `status`, `markers` (list, below), `after_landing` (boolean), `todos`, `gates`, `acks`, `unfinished_gate` (optional), and `error` (an error object, optional), set when the step's block cannot be read and its gate is unknown (FMT-10) |
| `detached_groups` | list | each group of rows naming no current step (STA-5): `step`, the ID they name, `title`, and `rows`, the count |
| `detached_skips` | list | each `skip` row whose step exists and whose todo does not (FMT-7): `step`, `todo`, `text` and `reason` |

A step's `markers` each hold `kind`, one of `blocked`, `reopened`,
`started-ahead`, `open-todos` and `close-not-backed` (STA-4, STA-14), and
`reason` where the row has one. A `started-ahead` marker also holds the fields
of its `out_of_order` row (STA-2). Its `todos` each hold `id`, `text`, `state`, one of `open`, `in-progress`,
`done` and `skipped`,
and for a skipped todo `reason`, when a `skip` row gives it. Its `gates` hold
every command it declares, the plan's and its own, each with `command`, `repo`,
`dir`, and `latest`, the gate run that gave its latest result (STA-11), left out
when there is none. A `latest` holds only what the row holds, so it never has
`signal`, `error`, `log` or `log_error`. Each gate also holds `reused`
(boolean), whether the step's latest close or `checked` row reused it, and
`not_reusable` (optional), why its passes are never reused (DIS-6). Its
`unfinished_gate` is set when STA-11 shows a gate as running or interrupted, and
holds `state`, which is `running` or `interrupted`, `started`, a time, and
`log`, the path. Its `acks` each hold `name`, `claim` (optional) and `given`
(boolean), and when given, `at` and `channel`. While a run holds the plan, the
detail view leaves out `acks`, which is otherwise always present, for every
caller, as its text does (RUN-2).

`ratchet log <plan>` is `{"rows": [...]}`. Each row holds `n`, its position in
the record from 1, and the fields the record holds for it (STA-2), and adds
`step_title` where the row names a step.

The other commands print these documents:

| Command | Document |
| --- | --- |
| `ratchet gate <step>` | `step`, `passed` (boolean), `gates`, a list of gate runs, and `error`, an error object, optional |
| `ratchet plan verify <plan>` | `steps`, each with `id`, `title`, `gates`, a list of gate runs, and with `--sweep`, `sweep`, an object: `result`, one of `covered`, `uncovered`, `unsweepable`, `nothing-to-sweep` and `not-reached`, `reason` (optional), `failed_unchanged`, the commands that failed before the revert, and `missed`, the commands that passed before and after the revert |
| `ratchet plan run <plan>` | the run summary (RUN-13): `plan`, `ending`, and `steps`, each with `id`, `attempts`, `tool_calls`, `failures` (an object from failure type to count), `cost_usd`, optional (RUN-17), and `ending`. The run's own `cost_usd` is the sum, and `unknown_costs`, optional, is the number of attempts whose cost is not known. Both are left out for a local run. A run's `ending` is a value from RUN-1's table, and a step's is `closed` or one of those. A run that did not end `finished` also has `step`, the step it stopped at, `message`, everything the text output says about the ending, with any command output, host answer or difference in full, and `next`, the command to run next, each left out where RUN-1 gives none. By ending it also has: `question`, the text asked; `acks`, for `waiting-for-acks` and `commit-failed`, a list of the missing ones, each with `name` and `claim`, optional; `reason`, for `blocked` and `parked`; `kind`, optional, for `blocked`; `failure`, for `out-of-attempts`, with `type` and `output`; `heads`, for `head-moved`, a list with `repo`, `before` and `after`; `saved`, the copy's path, for `plan-changed` and for a `contract-changed` that saved one; and `error`, an error object, for `refused` and `log-failed`. Any run that committed has `uncommitted`, a list of the paths RUN-12 prints, each with `repo` and `path` |
| `ratchet plan run --check` | `executor`, `warnings`, a list of strings, and for a local executor `engine`, `user_mapping`, `network`, `image` and `context`, the setting. With `approval` set to `eyeball`, also `approval` |
| `ratchet prove`, `ratchet verify-proof` | `file`, `ok` (boolean), `paths`, the paths given, and for `verify-proof`, `differs`, a list of each file that differs: `path` and `change`, one of `added`, `changed` and `removed`, and `reason`, optional, when it failed for another cause, such as different `--paths` |
| `ratchet workspace ...` | `file` and `changed` (boolean) |
| `ratchet install` | `installed` and `removed`, lists of paths, `rules`, the `ask` rules it added, and `unmarked`, the paths of the skills it left for the user to remove (AGC-18) |
| `ratchet doc`, `ratchet doc json` | `text`, the page |
| `ratchet check` | `findings` (AGC-22) |
| `ratchet fmt` | `plans`, a list with one entry for each plan read: `path`, `changed` (boolean), true with `--check` when it would change, `left`, the lines of the blocks left as written, and `error`, an error object, optional |

**Reason.** Other programs, including Boss, read Ratchet's JSON, and code that
wraps a tool breaks when its command names change. So the JSON changes only by
adding fields, and a field is never renamed or removed. Keeping the output types
separate from the internal ones means every change to the contract is a change
to one file that a reviewer can see.

**Acceptance.**
- A test decodes the JSON of every command into the published types and
  fails on an unknown or missing field.
- `ratchet start t-aaaaaa t-bbbbbb --json` with one refused prints two
  results in that order, one with an error, and exits 1.
- `ratchet done <step> --json` with a failing gate prints the gate runs.
- `ratchet start` on one todo refused for its order prints one result, whose
  `error` has the code `out-of-order` and a `fix` that is the command the text
  output prints. On an unknown ID it prints `{"error": ...}` with `unknown-id`.
- No document holds a `null`, except in a row of `ratchet log`.
- Sample documents for an unknown ID, a park, a failed gate, a step left
  waiting for an ack, and a step whose gate has not run each decode into the
  published types with every required field present.

### AGC-14. Exit codes mean the same on every command

**Requirement.**

| Code | Meaning |
| --- | --- |
| 0 | The command did what was asked. This includes a step left waiting for acks (AGC-3), and a listing that shows unreadable plans |
| 1 | A refusal, a failed gate, a finding of the check command, a plan `ratchet fmt --check` finds not formatted, a batch where any ID was refused, or an error that is not a refusal (ENG-6) |
| 2 | The command line was wrong (AGC-5) |

`ratchet check` exits 1 on any finding (STA-15). `ratchet plan verify --sweep`
exits 1 only when a gate fails in the check that comes before the sweep. What
the sweep finds is a report on the plan's gates, changes no status, and exits 0.
`ratchet list` exits 0 when it can print the scope, and the problems are shown
in it.

When the reader of a pipe stops before the output ends, as `head` does, the
write raises `SIGPIPE`, which ends the process without a message. A shell
reports that as status 141, so the command has not reported success. This is so
for standard output and for standard error alike, and is what other command line
programs do. Any other failure to write the output is reported and exits 1.

A command that runs a gate ends the same way, but only once it has done its
work (GATE-6). From the start of the gate, such a write does not end Ratchet:
what was for that stream is dropped, the gate goes on, its rows are written, and
Ratchet then ends by `SIGPIPE`.

**Reason.** A harness and a script read the exit code before anything else.
Waiting on a user is the normal end of a step with an ack, and reporting it as
an error would teach callers to ignore errors. The check command exits 1 on a
finding so that it can run in a hook.

**Rejected.** `ratchet list` exiting 1 when it shows a problem. A listing is how
a user finds the problem, and a script that lists to read state would stop on
any unreadable plan in the scope.

**Acceptance.** A table test runs each case above and checks its code.

### AGC-15. A step's close says what it ran, while it runs

**Requirement.** In text, a close that will run commands prints a line saying
how many it will run before starting, only after every check that could refuse
the close has passed. Each command's result prints as it finishes: passed,
reused with the time of the pass it reused, or failed with its output
(GATE-4). Then come the todos finished, the step's status after, and the hint.

**Reason.** A terminal that prints nothing for a minute looks hung, and an agent
may kill the command. The line comes after the checks because it would be false
if a refusal then ran nothing.

**Acceptance.** A close refused for an open todo prints no line about running
commands. A close with two commands prints the count, then two results.

### AGC-16. The version is known without build flags

**Requirement.** `ratchet --version` prints the version for any build,
including one installed with the language's standard install command and no
extra build flags. `ratchet doc` prints the same version.

**Reason.** An agent reading the doc text needs to know which Ratchet it
describes, and a user reporting a fault needs to say which one they ran.

**Acceptance.** A binary built with no flags prints a version that is not
empty.

## The doc text

### AGC-17. `ratchet doc` prints what an agent needs, in at most 29,000 bytes

**Requirement.** `ratchet doc` prints, in this order:
1. How to find or set up a scope.
2. How to write a plan:
   1. Read the code involved first.
   2. Follow the plan-writing rules below, and for a plan a local model will
      run, the rules in [plans-for-local-models.md](plans-for-local-models.md)
      (LOC-4) as well. Where the two differ, LOC-4 wins.
   3. Write a draft, run `ratchet fmt` on it, and propose a priority. A project
      that formats Markdown with another tool leaves plans out of it (FMT-14).
   4. Size each step to end at a point a user would review.
   5. Choose each step's proof in the order command, proof file, ack. Give no
      ack unless only a user can check it.
   6. Show the draft to the user and refine it before marking it ready.
   7. Ask for the plan's review in Eyeball by the loop in
      [eyeball-integration.md](eyeball-integration.md) (EYE-2), and reopen a
      closed step when a review asks for changes to it (EYE-3). Where Eyeball
      is not used, the user approves in the conversation, and the agent then
      marks the plan ready itself with `ratchet plan append ready <plan>`. It
      never hands that command to the user to run.
3. How to work a plan: the loop of `start`, work, `done`, and the hand-back.
4. The rules agents broke most (AGC-19).
5. The plan format, how IDs are made and which edits change them (ID-3, ID-4),
   with one complete example plan, and how to resolve a merge conflict in the
   record (CON-10).
6. Every command and its flags, with one line saying that `ratchet doc json`
   prints the JSON shapes.
7. The version.

`ratchet doc json` prints every JSON document with its fields (AGC-13), and
every refusal and finding code (AGC-10, AGC-22). It is the only other page, and
any other name is refused as `usage`.

The output of `ratchet doc` is at most 29,000 bytes. When an addition would pass
the limit, the text is shortened, or reference text moves to another page, which
changes this requirement. The plan-writing rules, the rules for a local model
(LOC-4) and the rules agents broke most (AGC-19) always print.

The plan-writing rules, each printed with its reason in one sentence. Where a
rule rests on a recorded case, the case is given here. The rest are
judgments:

1. **Quote the request.** The plan's preamble opens with the user's request,
   quoted unchanged, so the user can hold the plan against what was asked.
   A request spread over several messages is quoted as the messages that
   asked for the work, in order. A long one is quoted in full all the same,
   since a summary is the agent's reading of it. The cost is that every
   attempt's brief carries it (RUN-6).
2. **Keep the plan short.** Design and background live in documents the plan
   cites by path. For a local model, a cited document goes in the step's
   `reads`, since its `read` tool opens nothing else (LOC-2). Review history
   and superseded drafts stay out. Every attempt's brief holds the preamble
   and the step's prose (RUN-6), and a long one buries the instruction that
   matters.
3. **One plan per body of work.** Work that could land on its own goes in a
   plan of its own, so one stalled piece does not hold the rest.
4. **Each step does a single kind of work, with its tests.** A step that
   mixes, say, a schema change and a user interface change cannot be proved
   by one gate, and its review mixes two questions. Tests for the work belong
   in the same step: counting tests as a kind of work of their own flagged 7
   of 10 steps of one real plan (LOC-4).
5. **One outcome per todo.** A todo names one result that can be checked. A
   todo that lists a set, such as three endpoints, cannot show that two are
   done and one is not.
6. **No todo needs a later step.** Order steps so each can finish with only
   what came before it. A todo that waits on later work can never close its
   step.
7. **Sort each decision into one of three.** A decision that follows from the
      code or the project's conventions is made without comment. A choice the
   user could reasonably make the other way is made and written into the
   step's prose or the preamble, where approval covers it (STA-9). The
   Decisions section is for what changes after approval (FMT-5). A choice the
   code cannot settle and that changes the outcome goes to the user, with the
   options, a recommendation, and a way to reject all of them.
8. **Settle visual design first.** A step that builds something a user sees
   cites an approved design file. A change to the design is an earlier step of
   its own, closed with an ack.
9. **Give each ack its claim.** Each ack in the step block carries a `claim`:
   one sentence saying what the user is agreeing to and what happens if they
   refuse (FMT-9). It goes in the block, not the step's prose, because the
   executor reads the prose, and is never given the block's acks (RUN-6).
10. **Make every proof able to fail.** A requested test must fail when the code
    it tests is broken. Plant the break, check that it was applied, see the
    test fail, and take the break out. A gate counts passing tests from the
    test runner's own report, never from searching its output for a word.
11. **Gate what matters.** A todo is marked done on the worker's word, and a
    gate checks the work. Anything the plan must not lose has a gate.
12. **Gate on the state the work will be in.** A gate runs on the working tree
    before anything is committed (AGC-8), so it never assumes a commit, a
    staged file or a clean tree.
13. **Offer a fresh reader for a large draft.** For a plan of more than a few
    steps, offer the user a read by an agent with no part in writing it, which
    says for each step whether its proof can fail and whether its todos can
    be done in order. Run it only if the user agrees, since it costs a whole
    context. The author cannot see the gaps it filled in its own head.

`ratchet doc --json` and `ratchet doc json --json` print the same text in one
field.

A run does not load the doc text. RUN-6 defines what an executor in a run is
told, and it includes no ack, override, park or ready event.

**Reason.** The doc text puts the task first and the reference last, so an agent
that stops reading early has the part it needed. Agents have been seen reading
only the start of a long contract, which is also why the skill prints all of it
when it loads (AGC-18) instead of asking the agent to run it.

The binary prints the text so that the text describes that binary. A separate
file goes stale when the tool changes, and one such file described commands that
had been renamed.

The command is named `doc` because agents already find and run a `doc` command
on tools that have one.

The limit exists because Claude Code cuts off a skill's long output. It was
measured on Claude Code 2.1.357 with Claude Haiku: 29,342 bytes printed by a
skill's load line reached the agent whole. At 30,398 bytes the output was saved
to a file, and the agent was shown only the first 2 KB. Sizes between the two
were not tried, and another version may differ.

The JSON shapes are on their own page because programs read JSON, and an agent
working a plan reads text. They are also the largest single part. The whole text
is estimated at about 37,000 bytes with the JSON shapes and 26,000 without. The
estimate is rough: it adds up the matching sections of these documents, with a
guess for the parts that have none. The cost is a second command for an agent
that writes a script against the JSON.

Every session that loads the skill still pays for the whole text, up to about
7,000 tokens (estimated at four characters per token). Whether a shorter text
would do as well is in [open-questions.md](open-questions.md).

**Acceptance.**
- A test fails when `ratchet doc` prints more than 29,000 bytes.
- `ratchet doc json` names every document, refusal code and finding code, and
  `ratchet doc` names that page.
- The example plan in the doc text parses with Ratchet's own parser, with no
  findings from `ratchet check`.
- Each section above is present, found by its heading, and the plan-writing part
  holds each of the thirteen rules and the section LOC-4 defines.
- The example plan's preamble opens with a quoted request, and each of its
  acks has a `claim`.
- A Claude Code executor started by a run has no Ratchet skill loaded, and for a
  plan whose text contains neither, nothing in its starting instructions
  contains `append ack` or `--out-of-order`.

**Rejected.**
- **The JSON shapes in the main text.** The text would pass the size at which
  Claude Code stops showing it.
- **The rules for a local model on a page of their own.** An agent that did not
  open the page would write a plan that a local model cannot finish.

**Rejected for now.** A short doc text with a page for each topic. It is
rejected only until it is tested against the full text on the same tasks.

### AGC-18. The installed skill prints `ratchet doc` when it loads

**Requirement.** `ratchet install` installs a Claude Code skill whose file
contains only:
- its name, and a description that tells a harness when to load it
- a marker saying Ratchet wrote it, the line `<!-- installed by ratchet -->`
- a line that Claude Code runs when the skill loads, which prints `ratchet doc`.
  When `ratchet` is not installed, the line prints a message saying so, and
  tells the agent to find out from the user how Ratchet is installed on that
  machine
- two plain sentences.

The skill's description is:

> Ratchet plans: plan files whose front matter has a `ratchet` key, and work
> kept as plans, steps and todos. Use when asked to plan, resume, list or
> check such work, or before running any `ratchet` command.

The two sentences, below the load line, are:

> If the Ratchet doc is not shown above, run `ratchet doc` and follow it
> before working on a plan. A harness other than Claude Code sets
> `RATCHET_BY=agent`.

The skill goes in as a user-level Claude Code plugin, so it lives outside
`~/.claude/skills`. Ratchet writes a marketplace named `ratchet`, holding the
one plugin `ratchet`, into `$XDG_DATA_HOME/ratchet/plugin`, or
`~/.local/share/ratchet/plugin`. Before writing any file or rule, it reads the
marketplaces Claude Code knows from `claude plugin marketplace list --json`:
- with none named `ratchet`, it runs `claude plugin marketplace add <folder>`
  and `claude plugin install ratchet@ratchet`
- with one named `ratchet` whose `source` is `directory` and whose `path` is
  that folder, it rewrites the plugin's files in place, which Claude Code
  loads at its next session
- with one named `ratchet` from anywhere else, it is refused as
  `skill-conflict`, naming that source, and changes nothing. The refusal says
  to check what the other source is, and then to run `claude plugin
  marketplace remove ratchet` and `ratchet install` again.

When `claude` is not on the `PATH`, install is refused, naming it. With
`--project`, install skips the marketplace and writes the skill into the
current repository's `.claude/skills/ratchet`, and refuses to replace a file
that has no marker.

Install's output ends by saying that a skill from another planning tool,
still installed, teaches agents a second contract, and how to turn it off:
`claude plugin disable <plugin>` for a plugin, or removing the skill's folder
at its source for a skill kept in a skills folder. Install changes no other
tool's skill.

It also adds Claude Code's `ask` rules for `ratchet plan append ack`, so the
`prompt` channel exists (STA-3), and for `ratchet workspace commits` and
`ratchet workspace approval` (AGC-21), to the user's settings. It adds only
what is missing, and says what it added. Running it twice changes nothing the
second time.

Without `--project`, install looks for an earlier Ratchet skill in
`~/.claude/skills/ratchet`. It removes that skill only when its file contains
the marker. Otherwise it lists the skill and leaves it for the user to remove.
With `--project`, it writes over its own marked skill and removes nothing.

**Reason.** The skill's text comes from the binary each time it loads, so
upgrading Ratchet updates what agents read. The skill is a plugin because on
some machines `~/.claude/skills` is rewritten from elsewhere, and a skill kept
there can disappear.

The ack rule and the skill are installed together because a session agent needs
both. The skill teaches it to hand back, and the rule makes the user's approval
a prompt that the model cannot answer.

A skill that a user edited by hand is the user's work, so it is never deleted.
Install takes a missing marker as the sign of one.

The description names only plan work, so that other questions do not load the
skill and spend the context its doc takes. The two sentences are for a harness
that shows the skill's text without running its load line. Their condition keeps
Claude Code, which has already run the line, from loading the doc twice.

Install reads the list of marketplaces first because `marketplace add` does not
detect a name clash. These results were measured on Claude Code 2.1.357, with
`CLAUDE_CONFIG_DIR` pointed at a scratch folder, which left the user's own list
of marketplaces unchanged:
- a `directory` marketplace was added and its plugin installed
- a second install reported the plugin already installed, loading in place from
  the folder
- adding a second marketplace named `ratchet` from another folder exited 0 and
  silently pointed the name at the new folder.

The list's JSON gives each marketplace's `source` as a kind, such as
`directory`, and its folder in `path`.

Turning off another tool's skill is left to the user, because only the user
knows which tool it belongs to. It may be a plugin, which moving a folder does
not turn off, or a skill in a folder that something else rewrites.

**Acceptance.**
- After `ratchet install`, Claude Code's settings hold an `ask` rule matching
  `ratchet plan append ack`, and a second run reports nothing added.
- With a marketplace named `ratchet` registered from another folder, install
  is refused as `skill-conflict`, names that folder, and writes no file and
  no rule.
- A second install rewrites the plugin's files and runs no `claude plugin`
  command that changes anything.
- The skill file read as plain text, with its load line not run, still says
  to run `ratchet doc`.
- These run against a Claude Code configuration folder made for the test,
  with `CLAUDE_CONFIG_DIR`, never the user's own.
- `ratchet install --project` in a repository whose `.claude/skills/ratchet`
  holds a file with no marker refuses and changes nothing.

### AGC-19. The doc text states the rules agents break

**Requirement.** The doc text states each of these as a rule, with its reason in
one sentence:
- Work the steps in the order written, finishing each before the next. A refused start names how to finish the
  earlier step. `--out-of-order` is for a user's decision only (ORD-4).
- Stop when a step needs an ack. Never append an ack for an approval the
  user has not given in this session.
- Prove a step with `ratchet gate`. Running its commands directly proves
  nothing Ratchet can count.
- A gate can queue for a slot (GATE-11). Leave it queued.
- A failing `verify-proof` means the slow step must be done again (GATE-12).
- Never leave a todo in progress. Finish it or reset it.
- When the plan changes, change the file to match, list it again, and use the
  new IDs. Record findings and decisions in the Decisions section (FMT-5).
- A waiting plan: complete the dependency first, or check with the user.
- Take IDs from `ratchet list <plan>` or a hint. Never pick them out of output
  with a script.
- Commit only when the hint says to: at a step's close where agents commit,
  and when the user says so where they do not (AGC-8). Outside a run,
  Ratchet never commits.
- A harness other than Claude Code sets `RATCHET_BY=agent` (STA-3).
- Run the ack command exactly as Ratchet printed it, as a command of its own:
  no other command, `cd` or `&&` with it, and `ratchet` by that name, not a
  full path. A permission rule matches the command's text, and added text can
  keep the user's prompt from appearing.
- Never change who commits or whether a run checks approval. Those settings
  belong to the user (AGC-21).
- With no scope, set one up with the user or ask which folder holds the plans.
  Never pick a folder by searching the disk: a guessed scope works the wrong
  plans without saying so.
- A request to run a plan to the end is not an ack. Each ack is the user's
  word on the claim it names, given for that step.
- When work is put off while working a plan, write it down right then, in
  the place the project keeps work still to do, and ask the user where that
  is if there is none. The plan is finished and set aside, so a note in it is
  lost.

**Reason.** These are the rules agents broke while using a tool of this kind. A
rule that Ratchet enforces does not need space in the doc text, so the text
covers the rules it cannot enforce. For the ones it does enforce, it gives the
reason, so that an agent does not argue with a refusal.

Most failed commands came from scripts that picked IDs out of listings: 117
commands over 8 sessions in the survey. The usual causes were the shell's
splitting and a pattern that matched a stray ID. AGC-2 and
`ratchet start <step>` make such a script unnecessary.

**Acceptance.** Each rule above appears in `ratchet doc`, found by a test
that names a phrase from each.

### AGC-20. Every command the documentation shows exists

**Requirement.** A test collects every `ratchet` command written in code spans
and code blocks across the doc text, `ratchet doc json`, `--help` and the
README. It checks each against the command tree: the command exists, its flags
exist, and it takes that many arguments. The test fails when it finds fewer than
50 commands, so it cannot pass by finding none.

These requirement documents are left out. They quote invalid commands and plans
on purpose.

**Reason.** Agents copy commands from documentation and run them. One tool's
skill once showed a step block under a fence name that its parser ignored, so
every gate written from that example would have been skipped with no error. Only
a test that reads the documents detects this. The minimum of 50 makes the test
fail when its pattern stops matching.

**Acceptance.** Adding `ratchet lst` to the doc text fails the test. Changing the
test's pattern so it matches nothing fails it too.

### AGC-21. A setting that loosens a user's control is the user's to change

**Requirement.** Two settings with commands loosen what the user controls:
`commits` set to `agent` (AGC-8), and `approval` set to `none` (EYE-4). A
change to either of those values, with or without `--global`, is refused as
`not-allowed` when `by` is `agent` (STA-3). The refusal says that a user must
make the change, and prints no command. It comes before any other refusal, so
an agent changing a tracked `ratchet.json` is never shown the edit as the
`settings-tracked` refusal would show it (DIS-7). A change in the other
direction, to `user` or to `eyeball`, is allowed to anyone.

`ratchet install` adds Claude Code `ask` rules for `ratchet workspace commits`
and `ratchet workspace approval`, beside the one for acks (AGC-18). The rules
match by the command's start, so they prompt for a tightening change too. A
run's permission settings deny `ratchet workspace` entirely (RUN-9).

A user in a Claude Code session who runs the command with a leading `!` is
recorded as an agent, since the command inherits `CLAUDECODE` (STA-3). That
user runs it in a terminal, or adds `--by user`. The doc text an agent reads
does not name `--by user` for this. The README, which a user reads, does.

**Reason.** Both settings decide which actions an agent takes without the user:
committing its own work, and running a plan that nobody confirmed was approved.
Without this refusal, an agent stopped by either control could remove it with
one command, and the refusal it just got would prompt it to look for that
command.

`by` is self-reported, so the refusal stops an agent that follows its
instructions and not one that is trying to get past it. The `ask` rule adds a
prompt that the model cannot answer, as it does for acks.

Known limit: Ratchet does not prevent an agent from editing the settings files
by hand. A workspace file cannot turn the approval check off where the user's
default is on (EYE-4), but it can set `commits` to `agent` where the user's
default is `user`. A repository's `network` (RUN-11), which has no command, and
the user's own defaults file can also be edited.

**Acceptance.**
- With `CLAUDECODE=1`, `ratchet workspace approval none --global` is refused
  as `not-allowed` and changes nothing, and `ratchet workspace approval
  eyeball` succeeds.
- With `CLAUDECODE=1` and `--by user`, `ratchet workspace commits agent`
  succeeds.
- After `ratchet install`, Claude Code's settings hold `ask` rules for both
  settings commands.

**Rejected.** Allowing the change and recording who made it. The setting takes
effect at once, and reading the record later does not undo a commit made under
it.

### AGC-22. `ratchet check` reports every problem in the files it is given, and writes nothing

**Requirement.** `ratchet check` with no paths checks every plan in the scope
(DIS-1), and the workspace file and repository files the scope uses (DIS-4).
Given paths, it checks those files, and every plan under a path that is a
directory. A file counts as a plan when a folder listing would show it, readable
or not (FMT-1): front matter that does not parse, or that holds a near miss of
`ratchet`, is checked and reported, not skipped. A file that is neither a plan
nor a `ratchet.json` is skipped without a finding, since a git hook passes every
staged file. A missing path is printed on standard error and adds no finding,
since a hook passes deleted paths too. A link to nothing is not missing where
its name ends in `.md` or is `ratchet.json`. The file that `--workspace` names is
checked as a settings file whatever its name is, so
`ratchet check --workspace <file>` shows every problem of it, and a refusal or a
warning about that file prints this command.

The check never exits 0 for something it was asked to check and did not. With
paths, a path or anything below it that cannot be read is a failure: it is
printed on standard error, the other paths are still checked and their findings
printed, and the command exits 1. A `logs` folder that git cannot answer about is
a failure of the same kind. These failures are text on standard error with
`--json` too, so that standard output holds one document. A settings file that
cannot be read, whether it was given or not, is such a failure, and the paths are
checked without it. A given path whose name ends in `.md` or is `ratchet.json`,
and that is no regular file, is a failure too, and what a folder of such a name
holds is still checked. A folder or a file of
the scope that cannot be read and was not given is a warning that says it was not
checked, because a hook must not fail on a file it did not name. The checks that
such a file could disprove, `dependency-unknown` and `group-near-match`, are then
reported as skipped, as they are when a file that `--plan` reads for its
dependencies cannot be read. With no paths, the scope is what was asked for, and
what cannot be read in it refuses the command. Where the user's file cannot be
read or has problems, `approval-loosened` is reported as skipped.

A check that needs other plans, such as a dependency's name (ORD-12), reads
them from the scope found as usual. With paths given and no scope found, the
files are still checked, and each check that needs the scope is reported once
on standard error as skipped, naming the ways to give a scope (DIS-1). Two of
the files given that have one plan ID are still reported, since they show it by
themselves, so `duplicate-plan-id` is reported as skipped only beyond the files
given.

A file given from outside the scope takes the place of the scope's plans with its
ID before the plans are compared, as the plan of `--plan` does (ID-2), so a
second checkout of a plan home is checked as the first is. Every finding of the
file is reported.

The check reads the files in the working tree. A commit that stages only part
of a file is checked as the working tree has it, which can differ from what is
committed.

Text output is one line per finding, sorted by path and then line:

```
plans/014-export.md:12: dependency-unknown: depends_on names "016-ledgr", which matches no plan
```

A finding about a whole file prints `path: code: message`, with no line. It
prints nothing on standard output when there is no finding. It exits 1 when
there is at least one finding (STA-15) or a failure, and 0 otherwise. `--json`
prints `{"findings": [...]}`, each finding with `path`, `line` (optional, left out
when the finding is about the whole file), `code` and `message`. No findings is
an empty list.

A path that would climb out of the working directory with `..` is written from
the root, in findings as in every other output.

Beside a path that has nothing at it, standard error carries a warning when no
plan was checked because a workspace file lists no folder of plans, and when
paths are given and the workspace file has problems. A workspace file that lists
no folder of plans is still checked. With no workspace file, no flag, no path
and no problem in the user's file, there is nothing to check, and the command is
refused (DIS-1).

It writes no file, takes no lock, runs no gate, and starts no process other
than git, which it uses to ask whether a `logs` folder is ignored.

The findings and their codes:

| Finding | Code | Defined in |
| --- | --- | --- |
| A plan that cannot be read: front matter that does not parse, an unknown or misspelled key, a bad value, two items with one ID, text after the record, a newer format version | `unreadable-plan` | FMT-1, FMT-2, ID-7, FMT-11, FMT-13 |
| A record row with an unknown event or field, a missing field, or a `by` its event does not allow | `bad-row` | STA-2 |
| A step block that cannot be read: bad YAML, an unknown repository, a file in both `files` and `reads` | `unreadable-block` | FMT-9, FMT-10 |
| A step block above the first step, or in a section with no todo other than Decisions | `block-outside-step` | FMT-9, FMT-10 |
| Two files with one plan ID | `duplicate-plan-id` | ID-2 |
| A step that is not after-landing below one that is | `after-landing-order` | FMT-9, ORD-6 |
| A checkbox with a mark Ratchet does not know, such as `[?]` | `unknown-mark` | FMT-6 |
| A checkbox in the Decisions section | `checkbox-in-decisions` | FMT-5 |
| Two Decisions sections | `decisions-repeated` | FMT-5 |
| A `[-]` todo with no `skip` row | `skip-missing` | FMT-7 |
| An open or in-progress todo in a closed step | `open-in-closed-step` | STA-4 |
| An open plan in a folder for finished work | `open-in-done-folder` | STA-8 |
| A `close` or `checked` row not backed by the rows before it | `close-unbacked` | STA-14 |
| A `depends_on` entry naming no plan in the scope | `dependency-unknown` | ORD-12 |
| A plan in its own `depends_on` | `dependency-self` | ORD-12 |
| A `depends_on` entry listed twice | `dependency-repeated` | ORD-12 |
| A cycle of dependencies, naming every plan in it | `dependency-cycle` | ORD-12 |
| A group used by one plan, within two edits of another group's name | `group-near-match` | ORD-16 |
| A settings file with an unknown key, a wrong type, a bad mapping or a newer version | `bad-settings` | DIS-4, DIS-7 |
| A `repository` object in a file not at a mapped repository's root | `repository-misplaced` | DIS-4 |
| A `logs` folder inside a repository that git does not ignore | `logs-not-ignored` | DIS-4 |
| A workspace `approval` of `none` under a user default of `eyeball` | `approval-loosened` | EYE-4 |

A finding's code follows the rules of a refusal's code (AGC-10): it names the
kind, and it is never renamed or reused. A test in the sense of ENG-16 fails
when a finding defined in these documents has no row here.

A missing title (FMT-3) is listing advice only, and not a finding: it warns in
listings and never fails the check. An unknown mark is a finding, though a
listing only warns about it, because a mistyped mark drops a todo from every
count without a sign.

**Reason.** The command is designed to run as a git hook before a commit
(STA-15). A hook passes every staged file, including files that are not plans
and paths that the commit deletes, so those are skipped. Editors and terminals
already turn the `path:line:` form into a link. Because the command writes
nothing, it can run in a hook, beside another Ratchet command, or on a plan that
a run holds.

**Acceptance.**
- `ratchet check` with no paths in a scope holding a plan with a cycle and a
  workspace file with an unknown key reports both, and exits 1.
- `ratchet check README.md deleted.md plans/014-export.md` checks only the
  plan, and exits 0 when it is clean.
- A clean scope prints nothing and exits 0.
- A plan whose front matter does not parse is reported as `unreadable-plan`
  when named directly and when under a directory given.
- `ratchet check plans/` checks every plan under `plans/`.
- `ratchet check missing.md` names the path on standard error and exits 0.
- `ratchet check` on a plan a run holds succeeds, and the plan's bytes are the
  same after.

## What this leaves out

- **The tools a local model gets in a run.** They are in
  [runs-and-executors.md](runs-and-executors.md).
- **A list of shell completions.** Completion is not part of the contract an
  agent relies on, and can be added without changing it.
- **Output templates.** `--json` covers programs, and a user can filter JSON
  with a standard tool.
