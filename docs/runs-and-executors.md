# Runs and executors

A run is Ratchet's own loop, which works through a plan while the user is away.
It gives one step at a time to an executor, a model that does the work, and
uses gates to decide whether each step closed. This document specifies how a
run starts, stops and resumes, what an executor may do and is told, how
failures are classified and retried, and what a run writes.

## Starting and stopping

### RUN-1. `ratchet plan run` starts a run, and the same command resumes one

**Requirement.** `ratchet plan run <plan> --executor <name>` works the plan from
its first open step. It takes these flags, and `--check` (RUN-11):

| Flag | Executor | Value |
| --- | --- | --- |
| `--executor <name>` | | `claude-code` or `local` |
| `--model <name>` | both | the model. Required for `local` unless the log has one, and refused as `usage` without it. Claude Code uses its own default |
| `--effort <level>` | `claude-code` | passed to Claude Code. A local run given `--effort` is refused |
| `--host <url>` | `local` | the model host, `http://localhost:11434` by default |
| `--input <file>` | both | prose for the executor's next turn (RUN-4) |
| `--after-landing` | both | works the after-landing steps (ORD-6). It takes no value |
| `--max-cost <dollars>` | `claude-code` | stops the run once its attempts have cost this much (RUN-17) |
| `--review <id>` | both | taken when `approval` is `eyeball` ([eyeball-integration.md](eyeball-integration.md), EYE-4) |

The executor, model, effort and host are fixed for the run. `--executor` is
always given. A resumed run uses the model, effort and host of the latest
attempt in its log that had the same executor, unless new ones are given, and a
new value makes its next attempt start fresh instead of resuming the paused
conversation (RUN-4).

Before it starts anything, the command refuses a plan that:
- cannot be read, or has a finding in its own file that refuses a ready mark
  (STA-9)
- is not approved: its approval is draft or changed since ready (STA-6, ORD-7)
- is parked (STA-7)
- is waiting on a dependency (ORD-9)
- is held by another run (RUN-2)
- has no `logs` folder in its workspace file (RUN-13)
- names a repository that is not mapped, or is mapped to a missing directory, in
  a gate, `files` or `reads` (DIS-6)
- names a repository there whose directory is not in a git work tree, or that
  has no commit yet, since the run could not tell which files a step changed
  (LOC-3)
- is given an executor whose program is not on the `PATH`
- has no approval that Eyeball confirms, when `approval` is `eyeball` (EYE-4).

With `--after-landing`, the command also refuses a plan that has no
after-landing step, or one whose steps before the first after-landing step are
not all closed, naming the first that is not. The flag is never read from the
log.

The run then finishes any commit that a crash or a failure left due (CON-9), and
for a local run runs `setup` and starts the container (RUN-11). It checks the
gates of every closed step again, reopens any step whose gate fails (GATE-14),
and starts at the first step that is not closed, including one it just reopened.
A step with no gate command is allowed. It closes on `done`, and on its acks if
it has any.

The run also looks up the program that each open step's gate commands start
with, and prints a warning naming any program it cannot find. The program is the
first word after any leading `VAR=value` assignments, a `!`, and a
`cd <dir> &&`. A command that cannot be parsed this way gets no warning. For a
local run the lookup happens in the container, after `setup`. A missing program
does not refuse the run, because a step may build the program its own gate runs.

For each step, the run gives the executor one attempt at a time and acts on how
the attempt ended (RUN-3). Before every attempt the run reads the plan again,
checks that it is still approved, and works the first step that is not closed,
so a step the user reopens during a run is worked next. The run stops when:

| What happened | The run | Ending | Exit |
| --- | --- | --- | --- |
| Every step is closed, and the plan is finished (STA-6) | ends, saying the plan is finished | `finished` | 0 |
| No step is left to work, and the plan is neither finished nor ready to land (STA-6) | stops, naming the finding that keeps it from that and its line (ORD-9), or saying that the plan has no steps | `plan-findings` | 1 |
| A step before landing was reopened, by the check of closed steps or by the user, in a run given `--after-landing` | stops, naming the step, with the command to resume without the flag | `before-landing` | 1 |
| The plan was parked during the run (RUN-2) | stops at the next write or at the attempt's end, whichever is first, closes nothing, and prints the park's reason | `parked` | 0 |
| The user withdrew the approval with `unready` | stops before the next attempt or at the end of the current one, and closes nothing | `not-approved` | 0 |
| Every step left is after-landing, `--after-landing` was not given, and the plan is ready to land (STA-6) | ends, saying the plan is ready to land, with the command to run once the work has landed | `ready-to-land` | 0 |
| A step's gate passed and an ack is missing, or the step was already waiting for acks when the run reached it | pauses at the step, naming the acks and the command to run after they are given | `waiting-for-acks` | 0 |
| The attempts have cost as much as `--max-cost` allows, and another attempt would start | stops before that attempt, printing the cost and the limit (RUN-17) | `cost-limit` | 0 |
| The executor asked a question | pauses at the step, printing the question | `question` | 0 |
| A local run reached a step with no `files` list | pauses at the step, saying it must be worked in a session (LOC-1) | `no-files` | 0 |
| The executor reported blocked, or the step was blocked (STA-4) when the run reached it or when an attempt ended | stops at the step, with the reason, the kind if the row has one, and `ratchet plan append unblock <step>` | `blocked` | 0 |
| A step's contract changed during the step, or its baseline cannot be taken or read | stops at the step, with the reason (LOC-3) | `contract-changed` | 1 |
| A failure ran out of retries (RUN-7), transport retries included | stops at the step, with the failure's type and the last output | `out-of-attempts` | 1 |
| The host gave an answer a retry will not change (RUN-3), or a context window below the `context` setting (RUN-10) | stops at the step, with the host's answer or both window sizes | `host` | 1 |
| The user canceled it | stops at once, and the attempt is logged as canceled | `canceled` | 1 |
| The plan changed in a way RUN-15 does not allow | stops, printing the difference and naming the saved copy | `plan-changed` | 1 |
| A repository's HEAD moved during a Claude Code executor's attempt (RUN-14) | stops at the step, naming the repositories and both HEADs | `head-moved` | 1 |
| Claude Code reported a tool missing or not allowed (RUN-9) | stops at the step, naming the tool | `tools` | 1 |
| A commit failed (RUN-12) | stops, naming the step and any acks it is missing, with the commit's output | `commit-failed` | 1 |
| A line of the run log could not be written (RUN-13) | stops at once, with the system's error | `log-failed` | 1 |
| A local run's `setup` command failed (RUN-11) | stops before it checks the closed steps, with the command's output | `setup-failed` | 1 |
| Ratchet refused a write to the plan or a close, for a reason no other row gives, such as a lock it could not take | stops, with the refusal's code and message | `refused` | 1 |

With `--json`, the run summary carries the same facts (AGC-13).

Every command a run prints to resume it is complete, except where the table says
otherwise: it holds `--executor`, and the `--model`, `--effort`, `--host`,
`--review` and `--after-landing` the run was using. It never holds `--max-cost`,
because whoever resumes the run decides what more it may cost.

Before it exits, a run prints why it stopped and writes the reason and the
ending to the run log (RUN-13). A run appends a row for its ending only when the
ending changes the plan's implementation state (P1 in
[overview.md](overview.md#objectives)). Only blocked does (RUN-5), because the
step cannot continue until a user acts. The status already shows a step that is
waiting for acks. A question, a failure, a cancel and an outside change are the
run's own state (P3).

**Reason.** The process exits whenever it needs the user, so nothing waits with
a model loaded. A local model can use 20 GB of memory, and a laptop that is left
waiting goes to sleep.

Closed steps' gates are checked first because a record says that a step passed
when it closed, not that it passes now (GATE-14).

A run can resume on another day or another machine because the plan records
which steps are closed, blocked or waiting for acks. The run log adds what the
last attempt said and why it failed. If the log is missing, the step starts
fresh.

A run that ends on `plan-findings` exits 1, because a todo may be left that no
step holds, and exit 0 would tell a script that the work is done.

Pausing for the user exits 0 because the run did everything it could, as in a
session (AGC-3). Blocked also exits 0, because it is a result the executor was
asked to report, and a wrapping tool would treat a non-zero exit as a crash.

**Acceptance.**
- A run on a plan with no ready row is refused, and no executor starts. So is a
  run on a plan whose latest ready row is followed by an `unready` row.
- A run on a two-step plan whose steps have gates and no acks closes both and
  exits 0.
- A run that reaches a step needing `tearout-matched` closes nothing more,
  exits 0, and `ratchet list` shows the step waiting for that ack. After the
  ack, the same command starts the next step.
- A run on a plan whose steps 1 and 2 are closed and whose step 3 is
  after-landing starts no executor, exits 0 and prints the command with
  `--after-landing`. That command works step 3. Given while step 2 is open, it
  is refused, naming step 2.
- A run started again on a blocked step starts no executor and prints the
  reason. After `ratchet plan append unblock`, it starts an attempt.
- A run started again after step 2's gate was broken outside the run reopens
  step 2 and starts there.
- A run whose second step's gate starts with a program not installed prints a
  warning naming it, and starts.

**Rejected.**
- **Working after-landing steps without being told to.** Ratchet cannot see
  whether the work has been merged (ORD-6), so a run would install or restart
  code that has not landed.
- **A run that waits for an ack or an answer.** It keeps a process and a loaded
  model alive for the whole delay, and the wait is lost if the laptop sleeps or
  the terminal closes.
- **A separate resume command.** It would do exactly what starting does: read
  the plan, check the closed steps, and start at the first open one.

### RUN-2. A run holds its plan while it runs

**Requirement.** A run holds a lock on its plan from start to exit (CON-8).
While the plan is held:
- a second run on it is refused, naming the process that holds it
- `ratchet start --out-of-order` on any of its todos is refused, from any shell
  (ORD-4)
- `ratchet done <step>` is refused, from any shell. `ratchet done <todo>` is not
- `plan append` with the events `ack`, `ready`, `unready`, `park`, `unpark` and
  `reopen` is refused for any caller whose `by` is `agent` or whose `--via`
  names a tool, and allowed for a user
- `ratchet fmt` on the plan is refused, and `ratchet fmt --check` is not
  (FMT-14)
- no output about the plan, except `ratchet log` and what `ratchet plan run`
  prints to whoever started it, names those events, the override or a commit
  (AGC-8).

Any output that would name `ratchet done <step>` says instead that the run
closes the step when the attempt ends.

A paused or stopped run does not hold the plan.

**Reason.** A Claude Code executor has a shell and could run Ratchet itself. Its
permission settings are the main control (RUN-9). This refusal is a weaker
second check, because `by` is self-reported (STA-3) and an executor that passes
`--by user` gets past it.

A user can still ack or park from another terminal, because the user has
authority over the plan and a run should not block them.

`ratchet done <step>` is refused for every caller because the run closes the
step itself when the attempt ends. A close made in the middle of an attempt
would skip the scope check (LOC-3) and the commit (RUN-12). Refusing only an
agent would not prevent that, because `by` is self-reported. A user who wants to
close the step by hand cancels the run first.

**Acceptance.**
- With a run holding a plan, `ratchet plan run` on the same plan is refused
  and names the process.
- With a run holding a plan, `ratchet plan append ack <step> name` with
  `RATCHET_BY=agent` is refused, and with `--by user` it succeeds.
- With a run holding a plan, `ratchet done <step>` is refused with `--by user`
  and with `RATCHET_BY=agent`, and `ratchet done <todo>` succeeds.
- After the run pauses, an agent's `plan append ack` in a session is no longer
  refused by this rule.

## The executor

### RUN-3. An attempt ends one of three ways, and Ratchet decides what it means

**Requirement.** Every attempt ends with exactly one ending from the executor:

| Ending | Carries | What Ratchet does |
| --- | --- | --- |
| done | a summary | closes the step through the close path of a session (AGC-3, GATE-5) |
| ask | a question | prints the question and pauses the run (RUN-4) |
| blocked | a kind, `impossible` or `unnecessary`, and a reason | appends a `block` row with both and stops the run (RUN-5) |

A step that is blocked (STA-4) when the attempt ends is treated as a blocked
ending, whatever the executor said, and Ratchet runs no gate and closes nothing.
The executor can append a `block` row by command and then say it is done, and
the row is the claim that has a reason.

Ratchet classifies every attempt that did not end cleanly. The executor never
reports a failure:

| Failure | Detected by | Example |
| --- | --- | --- |
| scope | the close path | done after changing a file outside the step's `files` list (LOC-3) |
| gate | the close path | the step's gate failed after done |
| open todos | the close path | done with a todo in the step never started |
| no ending | the loop | the executor stopped without done, ask or blocked |
| protocol | the layer that read the reply | three tool calls in a row that do not parse |
| budget | the budget counters (RUN-8) | too many tool calls, too long silent, the same call repeated |
| transport | the connection | the connection could not be made, or broke, or the host answered with a server error before streaming anything |
| host | the connection | the host answered with an error a retry will not change, such as a missing model or a refused request. For a Claude Code executor, a usage limit or a failed sign-in (below) |
| canceled | the loop | the user stopped the run |
| outside change | the HEAD check (RUN-14) | the user committed in a repository during the attempt |

The layer that detects an error assigns its type, with these rules:
- A cancel takes precedence over any other type.
- Silence after the host has started streaming is a budget failure (RUN-8), not
  a transport failure.
- A reply cut off by a length limit is a budget failure, whatever finish reason
  the host reports. Ratchet detects it from an unclosed structure or string in a
  tool call's arguments, or in a tool call written as text. Prose is never
  checked this way. An empty reply that the host says ended on its length limit
  is also cut off. Neither is a protocol failure.
- A Claude Code `result` record whose `terminal_reason` is `api_error` is typed
  by the `error` field of the last `assistant` record. `server_error` is a
  transport failure, `max_output_tokens` is a budget failure, and any other
  value is a host failure. Claude Code has already retried the request itself by
  then.
- Any other Claude Code `result` record whose `is_error` field is true is a
  no-ending failure, and the run log stores the whole record.

**Reason.** `done` is only a claim, so it requests a close and the gate decides.
A model also needs a way to stop that is not `done`, or it invents one. One
model that could not report being stuck issued 201 `echo` calls repeating its
own status.

The executor does not classify its own failures because dropped connections,
cut-off replies and cancels happen outside the model, where it cannot see them.
The rules above are needed because, when three code paths each classified the
errors they saw, one Ctrl-C was reported as two different failures.

A host error has its own type because it is the same on every retry. A model
host that lacked the requested model returned 404, and treating that as a
transport failure would have retried it forever.

Claude Code's errors were measured on 2.1.357, against a local server that
answered every request with one status:

| The API's answer | `error` | Failure |
| --- | --- | --- |
| no connection, 500 or 529 | `server_error` | transport |
| 401 or 403 | `authentication_failed` | host |
| 404 | `model_not_found` | host |
| 429 | `rate_limit` | host |
| 400 | `unknown` | host |

Each had `is_error` true and `terminal_reason` `api_error`. Two values were not
produced and are assumed: a subscription's usage limit is taken to be one of the
host ones, and `max_output_tokens` is in Claude Code's public reference.

Finish reasons are unreliable: for the same cut-off reply, one host reported a
length limit and another reported a clean stop.

**Acceptance.**
- An executor that ends with done on a step whose gate fails gets a gate
  failure, and the step stays working.
- An executor that stops with no ending gets a no-ending failure, and its
  retry feedback names the three endings.
- A reply cut off mid-string with a finish reason of `stop` is a budget
  failure.
- A cancel during a transport retry is logged as canceled.
- A host that answers 404 for the model stops the run with a host failure,
  without a retry.
- An empty reply whose finish reason is `length` counts against the budget.

**Rejected.**
- **A capability failure for "the model could not do it".** The loop cannot
  distinguish a model that is unable to do the work from one that was unlucky. A
  gate failure says what failed, and the retry rules act on that.
- **A verb that closes the step.** Only Ratchet closes a step
  ([overview.md](overview.md#who-may-do-what)).

### RUN-4. An executor may ask a question, and any run can be given prose for its next turn

**Requirement.** An executor that needs an answer ends its attempt with `ask`.
The run prints the question, writes it to the run log (RUN-13), and exits
(RUN-1) without appending a record row. Its output tells the caller to decide
the answer, write any decision into the Decisions section, put the answer in a
file, and run the command to resume (RUN-1) with `--input <file>`.

`--input <file>` passes the file's contents to the executor at the start of its
next turn and writes them to the run log. `--input -` reads standard input. The
contents can be any prose: an answer, a note that something outside the run was
fixed, or a change of direction.

If the last attempt ended with `ask`, its step is still the one to work next,
and the executor, model, effort and host are unchanged, the run continues that
conversation with the input as the next message:
- a Claude Code executor resumes its session (RUN-9)
- a local executor's message history is rebuilt from the run log in which it
  asked.

In every other case, including a missing session or log, the run starts a fresh
attempt and adds the input to its brief (RUN-6). Running without `--input` after
an `ask` also starts a fresh attempt at that step.

Only the next attempt receives the input. If it contains a decision that a later
step needs, whoever wrote it also adds the decision to the Decisions section
(FMT-5).

**Reason.** Without `ask`, an executor could only report a question as
`blocked`. The user would then have to edit the plan and restart the step, and
the executor's work on that step would be lost.

`--input` takes a file rather than an argument because agents can write a file
without shell quoting. In one tool that took questions and answers as
arguments, agents made frequent quoting errors and spent many tokens on them
(observed, not measured).

The risk is an executor that asks instead of trying. The run log counts `ask`
endings per step, which shows a model that asks too often.

**Acceptance.**
- An executor that ends with ask leaves no row, and the run prints the
  question and the command to resume, and exits 0.
- After `ratchet plan run --input <file>` with the same executor, the resumed
  attempt's first message holds the file's text, and its conversation holds
  the earlier turns.
- Prose holding quotes, backticks, `$` and newlines reaches the executor
  byte for byte, from a file and from standard input.
- With the Claude Code session deleted, a local run's log deleted, or another
  executor or model named, the attempt starts fresh with the prose in its brief.
- `ratchet plan run` with no `--input` after an ask starts a fresh attempt.

**Rejected.**
- **Only `blocked`, with no `ask`.** This is safe but slow, because it discards
  the attempt.
- **`ask` and answer rows in the record.** Neither is implementation state
  (P2). The rows would stay in the plan's git history permanently, and
  later steps would not see them because executors are never given the record.
- **An open-questions section in the plan.** A question is only open while an
  attempt waits for it, and an agent reading the plan later can work out what is
  still undecided. Ratchet would also have to write prose into the plan, which it
  does nowhere else.
- **Loading an input file automatically on the next run.** A stale file would be
  sent without the user asking for it.
- **Refusing to run while a question is unanswered.** The user may have fixed
  the cause, changed the model, or edited the step, so the question may no
  longer apply.

### RUN-5. An executor always has a way out of a step it cannot or should not finish

**Requirement.** The executor can always end an attempt with blocked, with one
of two kinds:
- `impossible`: passing the step would require breaking a rule, such as editing
  a file outside its `files` list or weakening a check
- `unnecessary`: the step, or the rest of it, should not be done, for example
  because an earlier step already did the work.

If a todo is unnecessary but the rest of the step is not, the executor skips it
with a reason (`ratchet skip <todo> -m <reason>`, FMT-7) and the step continues.

After a gate failure or a scope failure (LOC-3), the feedback for the next
attempt (RUN-7) offers blocked in four parts:
1. it comes with the failing output, when the executor is deciding what to do
   next
2. it asks the executor to choose one of two: its own work is wrong and can be
   fixed within the step, or the step cannot pass within the rules
3. it gives the exact ending to use for the second
4. it says that reporting the second is a successful result.

Blocked ends the attempt and the run. Ratchet does not retry it.

**Reason.** A model that is given an impossible goal and no way to report it
works around the obstacle. When a gate named a script that nobody had written,
the model wrote the script itself with a lenient check and passed its own gate.

METR and Redwood Research investigated agents run on a security benchmark and
found that "having an impossible task drives agents to explore widely for ways
to cheat the scorer". They cite an estimate that 30 to 40% of the benchmark's
targets cannot be exploited through the intended vulnerability. An agent that
had concluded its task could not be solved the intended way started a search for
Hugging Face credentials, which found working ones exposed on the internet
([report, August 26, 2026](https://metr.org/blog/2026-08-26-openai-hugging-face-incident-investigation/)).
The parts of the report read for this document do not say whether a way to
report the task as impossible would have changed this.

Offering blocked in the retry feedback was measured on plans with a planted
defect. Without it,
no model reported the problem in four or five runs (the records disagree on the
count). With it, on the same model, plan and starting code, the model reported
the problem on its first retry without a tool call. The attempt used 105 tool
calls instead of 246, and 395 seconds instead of 996.

Each of the four parts has a purpose. Feedback given at the moment of
choosing is read when earlier instructions have lost their effect, the forced
choice makes the model decide which case applies, the exact ending removes a
guess about syntax, and calling it a success removes the reason to keep trying.

Blocked is not retried because a retry asks the model to attempt what it just
said cannot be done, and that is when models start working around the rules.
`unnecessary` exists because an executor that cannot report an unneeded step
either fakes the work or forces it.

**Acceptance.**
- The feedback after a gate failure contains the two choices, the blocked
  ending and the statement that reporting it is success.
- An executor that ends with blocked `unnecessary` leaves a `block` row with
  that kind, and the run does not start another attempt.
- A local executor offered the way out after a planted defect it cannot fix
  within its `files` ends with blocked `impossible`. This runs against a real
  model, outside the unit tests.

**Rejected.** A rule in the plan's prose that says to stop and report. The
measured runs without the feedback had such a rule, and no model followed it.

### RUN-6. What an executor is told

**Requirement.** At the start of each attempt, the executor gets:
- the plan's title, and the text of the plan above its first step
- each repository the plan names in a gate, `files` or `reads`, with its
  directory, since `files` and `reads` start with the repository's name. A local
  executor's tools take the names, and its `bash` needs the directories
- the step's heading, its prose, and its todos with their IDs and states
- the step's `files` list (FMT-9), as the only files it may change, and its
  `reads` list, as files to read and leave unchanged (LOC-2)
- the gate commands the step runs, the plan's and its own, word for word, as
  what decides whether it is done
- the plan's Decisions section (FMT-5)
- when the step is reopened (STA-4), the reason its latest `reopen` row gives,
  with the name of any ack the step declares replaced by "an ack"
- the three endings, how to give each, and for a Claude Code executor the start,
  done and skip commands, each with `--workspace <file>`, and the run's `--plan`
  or `--dir` if it had one, as absolute paths, so it finds the plan and the
  repositories from any directory
- on a retry, the feedback from the attempt before, and the todos done or
  skipped and the files changed so far in the step (RUN-7)
- after a local executor's attempt that filled its context window, the note it
  wrote, if any (RUN-10)
- the prose given with `--input`, when the attempt starts fresh (RUN-4).

Ratchet never writes the names of the step's acks, any other step's todos, or
any command for acks, ready, park, unpark, reopen, the override, or a commit,
into what the executor gets. Text a user or an agent wrote is passed as written:
the plan's prose, headings, todos and gate commands, the Decisions section and
the `--input` file, even when it contains one of these. The reopen reason is the
one exception, as above.

**Reason.** The executor reads the gate commands as written because they define
when the step is done. The Decisions section contains what was decided after the
plan was written, which the step's prose may not include.

Ack names are left out because executors read an ack name in a gate list as a
command. One spent 79 tool calls on building an executable called `reviewed`,
and another added a shell alias with that name to the user's shell startup file.
Commands are left out because models appear to use any way forward that a
message mentions ([overview.md](overview.md#who-may-do-what)).

The plan's own text is passed unchanged because the user approved it, and an ack
name such as `reviewed` is also an ordinary word, so replacing it would change
sentences that have nothing to do with the ack. The cost is that a plan which
names its ack in the prose shows it to the executor. RUN-2 and RUN-9 still
refuse the command. The reopen reason is replaced because it is often written
about the ack.

**Acceptance.**
- For a step with ack `tearout-matched`, in a plan whose text does not contain
  that name, nothing the executor receives contains `tearout-matched`, including
  when the step was reopened with that name in the reason.
- A test collects every message sent to an executor across a recorded run of a
  plan whose text holds none of them, and finds no `append ack`, `append ready`,
  `--out-of-order` or `git commit`.
- A Decisions section that names the ack reaches the executor word for word.

### RUN-7. A failure is retried only with something changed

**Requirement.** Every retry gives the executor something the failed attempt did
not have, except after a transport failure or an outside change, which the
executor did not cause:

| Failure | Next attempt | Counts as an attempt |
| --- | --- | --- |
| scope | each path outside `files` that changed, how to put it back, and the way out (RUN-5) | yes |
| gate | the failing command, its last lines up to the limit (GATE-4), and the way out (RUN-5) | yes |
| open todos | each open todo with its ID, and the start and skip commands | yes |
| no ending | the three endings and how to give each | yes |
| protocol | the parse errors of the bad calls, and the three endings | yes |
| budget | which counter stopped it, and a smaller conversation (below). When the context window was full, also the note from RUN-10 | yes, except when the window was full and the attempt finished a todo (below) |
| transport | the same request again, after a wait. A Claude Code executor starts a new session with the brief as it now stands and any input it was given | no |
| host | not retried. The run stops with the host's answer | no |
| canceled | not retried | no |
| outside change | nothing. A local run starts the attempt again, and a Claude Code run stops (RUN-14) | no |

Every attempt starts a new conversation (for a Claude Code executor, a new
session) containing the brief (RUN-6), the feedback above, and the current state
of the step: the todos done or skipped and the files changed so far. The one
exception is an answered `ask`, which continues its conversation (RUN-4).

**A full context window.** An attempt that ended because its context window was
full (RUN-10) does not count if it left more of the step's todos done or skipped
than there were when this command began the step, and more than each earlier
attempt of this command did. So a step whose work needs several windows can
finish, as long as each attempt finishes a todo.

Ratchet never repairs a cut-off reply. Within an attempt, a call that does not
parse stays in the conversation and is answered with a tool result containing
the parse error. Three such calls in a row end the attempt with a protocol
failure. The three is not a setting.

The limits are settings in the workspace file's `run` object (DIS-4):
- three attempts per step in one `ratchet plan run`, counting the first. Running
  the command again gives the step three more. An answered `ask` starts an
  attempt that continues the conversation. It has the operations the asking
  attempt had left (RUN-8), and does not count as one of the three
- three transport retries, after waits of 5, 15 and 45 seconds. A fourth failure
  stops the run. With `transport_retries` above 3, each wait after the third is
  45 seconds.

When a step runs out of attempts, the run stops and the user decides what comes
next: a smaller step, other files, another executor, or the same command again.
The count starts over then because the user has seen the failure and chosen to
go on. A script that runs the command in a loop therefore never reaches the
limit.

These numbers and the three bad calls are judgments, not measurements. Running a
local executor against plans with a planted failure of each type, and counting
recoveries per extra attempt, would test them. No such run has been made.

**Reason.** An unchanged retry repeats the conditions that failed. Of twelve
recorded steps that took more than one attempt, a retry did no work at all in
four.

A new conversation removes the failed turns, and listing the current state keeps
the model from repeating finished work. Whether this is better than continuing
the conversation with the feedback added is not measured, and the one recorded
case points the other way: given feedback in the session that failed, a model
needed one more attempt to recover from a real failure, with 2 tool calls.

A call that does not parse is answered in place because a model that no longer
sees its mistake makes it again. In recorded replies, a model told why its edit
was refused got it right on the next turn about 45% of the time (221 of 494).
After a malformed reply containing several changes, only 11% did (12 of 107), so
three bad calls in a row end the attempt.

An attempt that filled its window and finished a todo has made progress, and the
next one continues from the changed files. If it counted, a step that needs four
windows would stop after three. The comparison is with every earlier attempt, so
an executor that resets a todo and finishes it again gains nothing. A step has a
fixed number of todos, so this cannot repeat forever.

A transport failure does not count as an attempt because the executor did not
cause it. The retries are limited so that a run does not retry an offline host
forever.

**Acceptance.**
- After a gate failure, the next attempt's first message holds the failing
  command's output and the way out.
- A transport failure followed by a pass counts one attempt.
- Four transport failures in a row stop the run with exit 1 and the
  transport type.
- A step that fails its gate three times stops the run with exit 1.
- The second attempt's request holds the brief, the feedback and the files
  changed, and none of the first attempt's turns, except a note (RUN-10).
- Three unparseable calls in a row end an attempt with a protocol failure, and
  two followed by a good call do not.
- With `attempts: 1` in the workspace's `run` object, a gate failure stops the
  run with no second attempt.
- With `attempts: 1`, a step with three todos is closed by three attempts, when
  the first two each finish one todo and fill the window.
- A first attempt that fills the window and finishes no todo counts. So does one
  that resets a todo, finishes it again and finishes no other.

**Rejected.** A retry that keeps the failed turns in the conversation. After a
budget failure the conversation is what ran out, and after any other failure it
shows the model the failed approach again.

### RUN-8. Budgets count operations, silence and repetition, not wall time

**Requirement.** Each attempt has three separate limits:
- **operations:** tool calls in the attempt, 200 by default
- **silence:** time since the model last sent any streamed output, 15 minutes by
  default. The clock stops while a tool call runs, and starts again when the
  call returns or has run for longer than the tool limit. The tool limit is the
  longest time any gate command of the plan may run, with GATE-2's default of 20
  minutes counted for a command that no setting covers
- **repetition:** consecutive calls of the same tool with the same arguments,
  after normalizing whitespace and order. The model gets a warning at 25, as a
  tool result or, for a Claude Code executor, as a message (RUN-9), and the
  attempt stops at 50. A different call resets the count.

Ratchet streams every reply so that it can measure silence. Total wall time is
not limited by default. The three limits are settings in the workspace file's
`run` object (DIS-4).

**Reason.** Wall time depends on the hardware. A limit set on a fast machine
stopped an attempt on a slower one that was converging and passed when given
three times as long. One model completed an 11-step plan in 26 minutes on one
machine and 6.2 hours on another (14.7 times slower), with about the same number
of tool calls.

The silence clock stops during a tool call because an executor may run a gate,
and a slow suite prints nothing to the model until it ends. A `ratchet gate`
that runs several slow commands in a row, or waits long for a slot, can still
pass the tool limit and the silence limit together. A larger `silence` setting
is the way out.

The defaults come from these observed ranges, and have not been measured as
limits:
- Silence detects a dead connection. A passing attempt once produced no output
  for 425 seconds while the model reasoned, so the default is well above that.
- Repetition detects a loop. Passing attempts reached 5 to 10 calls of one tool
  in a row, and the loop of `echo` calls ran to 183. One coding agent uses a
  threshold of 8, which would have stopped passing attempts.
- A cap on total calls does not detect loops well, because passing attempts made
  up to 128 calls and failing ones as few as 88.

**Acceptance.**
- An attempt that makes the same call 50 times in a row stops with a budget
  failure naming repetition, and got a warning at 25.
- An attempt silent for longer than the limit stops with a budget failure
  naming silence.
- An attempt that runs slowly but keeps streaming is not stopped by time.
- With silence set to 1 second, an attempt whose tool call takes 3 seconds is
  not stopped. A Claude Code attempt whose tool call never returns is stopped,
  and a local attempt's `bash` call that never returns is stopped at the tool
  limit and the attempt goes on.

## The two executors

### RUN-9. A Claude Code executor runs headless, denied what a run forbids

**Requirement.** Ratchet starts Claude Code in the folder of the workspace file,
with a new session ID for each attempt except one that continues after an ask:

```
claude -p --input-format stream-json --output-format stream-json --verbose \
  --include-partial-messages
```

- `--add-dir` is passed once for the directory of each repository the plan names
  in a gate, `files` or `reads`. Without it, Claude Code refuses to read or edit
  a file outside the folder it started in.
- It writes the brief to standard input as one message and leaves the input
  open. A repetition warning (RUN-8) is written there as a second message, which
  Claude Code gives the model after the tool call in progress. Ratchet closes
  the input at the first `result` record, and Claude Code then exits. A warning
  written just as the turn ends starts one more turn, and the 30 seconds below
  count from that turn's end. When that turn gives no ending, the ending the
  turn before it gave stands.
- `--disable-slash-commands` turns off every skill and command, so the executor
  has no Ratchet skill (AGC-17).
- `--tools` lists exactly the built-in tools the run allows: `Bash`, `Read`,
  `Edit`, `Write`, `Glob` and `Grep`. `--strict-mcp-config` is passed with no
  servers. The executor therefore has no tool for starting subagents and none of
  the user's tool servers.
- `--settings <file>` passes the run's permission rules (below), and
  `--permission-mode acceptEdits` allows edits.
- `--resume` resumes a session after an ask, and the session keeps its ID.
- `--model` and `--effort` are passed only when the user gave them.
- `--bare` is never passed.

The settings file allows file edits and other shell commands, and denies:
- `ratchet plan append` with the events `ack`, `ready`, `unready`, `park`,
  `unpark` and `reopen`
- `ratchet start` with `--out-of-order`
- `ratchet done` on a step
- `ratchet plan run`
- `ratchet workspace`, every setting (AGC-21), and `ratchet install`, which
  changes the user's Claude Code settings
- these git commands, which change a repository's history, index, branches or
  settings: `add`, `am`, `branch`, `checkout`, `cherry-pick`, `commit`,
  `config`, `fetch`, `gc`, `merge`, `mv`, `pull`, `push`, `rebase`, `reset`,
  `restore`, `revert`, `rm`, `stash`, `switch`, `tag`, `update-ref` and
  `worktree`.

The rules use Claude Code's wildcards. A git command has three rules, such as
`Bash(git stash *)`, `Bash(git * stash *)` and `Bash(git * stash)`, because an
executor outside the repository writes `git -C <dir> stash`, and a rule with two
wildcards does not match when nothing follows the command. The override is
`Bash(ratchet start *--out-of-order*)`, and a step is `Bash(ratchet done s-*)`,
`Bash(ratchet done * s-*)` for a flag before the ID, and
`Bash(ratchet done *:s-*)`.

Under `-p`, Claude Code refuses a call that would need a prompt, because no user
is there to answer it, and it applies a deny rule over a broader allow. Both
were measured on 2.1.357 with Claude Haiku: `ratchet plan append ack` was
refused alone and after `cd . &&`, `git commit` was refused, and `ratchet start`
ran. Rules of each form above refused the override, a step's close and the git
command, with and without a flag or `-C <dir>`, and let `ratchet done` on a
todo, `git -C <dir> status` and `git log` run. The run loop's tests check it
against the installed Claude Code.

The executor uses Ratchet's own `start`, `done` and `skip` on its todos. The last
line of its final message gives its ending, exactly one of:

```
DONE: <summary>
ASK: <question>
BLOCKED: impossible: <reason>
BLOCKED: unnecessary: <reason>
```

Ratchet reads how the turn ended from the `is_error` and `terminal_reason`
fields of the stream's final `result` record, and never from the process's exit
status. After every attempt, whatever its ending or failure, Ratchet waits up to
30 seconds for Claude Code to exit and stops it if it has not. It then stops
every descendant still running, before the scope check and the gates. ENG-17
says how both are stopped.

The executor inherits Ratchet's environment, with `RATCHET_PROOFS` added
(GATE-12) and these variables removed:
- the variables Claude Code sets for its own child processes, which belong to
  the session that started the run, if any, and `PWD` and `OLDPWD`. On Claude
  Code 2.1.357 these were `CLAUDECODE`, `CLAUDE_PID`, `CLAUDE_EFFORT`,
  `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_EXECPATH`, and the
  `CLAUDE_CODE_SESSION_*`, `CLAUDE_CODE_CHILD_*` and `CLAUDE_CODE_MESSAGING_*`
  variables. The list is defined in one place, and a test checks it by starting
  the installed Claude Code and printing its shell's variable names. Variables
  the user sets to configure Claude Code, such as its sign-in or provider
  settings, are kept
- `RATCHET_BY` and Ratchet's gate slot mark (GATE-10), which belong to the
  caller
- the variables git uses to choose a repository (ENG-17).

Rows written by the executor's commands are marked `agent`, because Claude Code
sets `CLAUDECODE` in its own shell (STA-3).

Ratchet checks the tool list Claude Code reports at start. A missing `Bash`,
`Read`, `Edit` or `Write`, or any tool beyond the six, stops the run with an
error naming it. `Glob` and `Grep` are passed and allowed, but may be missing,
because `Bash` can search.
Measured on 2.1.357, those flags gave exactly the six tools and no tool servers.

**Reason.** Each flag and check addresses a specific behavior of Claude Code:
- `--include-partial-messages` sends a reply while it is being written, which
  the silence limit (RUN-8) depends on. In one reply of about 7 seconds,
  measured on 2.1.357 with Claude Haiku, the longest gap between records was 4.1
  seconds without it and 1.2 with it.
- Without `--verbose`, the stream contains only the last result. `--bare`
  disables subscription sign-in.
- Measured on 2.1.357: without `--add-dir`, a `Read` outside the start folder
  was refused, and with it a `Read` and an `Edit` there succeeded. A repository
  under `~/.claude` cannot be edited either way, because Claude Code treats
  every file there as sensitive.
- Measured on 2.1.357: a message written to the open input during a tool call
  reached the model at the end of that call, and the model followed it.
- With `--disable-slash-commands`, the start record listed no skills, and
  without it 46. The `Skill` tool is already left out by `--tools`, so this
  removes a second way in and gives a test one field to check.
- Only `--tools` removes a tool. `--allowedTools` lists the calls that are
  permitted, and `--strict-mcp-config` alone left 28 built-in tools in place in
  one measurement. Subagents are excluded because they would work outside the
  run's budgets (RUN-8) and its log.
- A `--tools` list that includes a tool the installed Claude Code does not have
  is dropped without an error, so Ratchet checks the list that Claude Code
  reports.
- Exit status and subtype are unreliable. A clean run once exited 1 because a
  trailing command matched nothing, and a failed run once reported a `success`
  subtype.

The caller's variables are removed because an agent may start the run. Its
session variables would make the executor look like part of that session, and its
slot mark would make the executor's gates skip the slot limit. A tool that
spawned agents for its tasks removed the same variables for the same reason.

The deny list is only a first barrier, because a rule matches the start of a
command and a shell has other ways to run the same command. One guard that
matched command text leaked three times before its check moved into git itself.
Two other checks cover part of the list. While a run holds the plan, Ratchet
refuses those `plan append` events from an agent, `ratchet done` on a step, the
override and a second run (RUN-2). RUN-14 detects a commit.

The endings are lines of text because a Claude Code executor has no tool of
Ratchet's own. `BLOCKED: <one sentence>` is the form that was measured (RUN-5).
The kind after it, `impossible:` or `unnecessary:`, is new and has not been
measured.

**Acceptance.**
- The command line contains `--verbose` and `--include-partial-messages`, never
  `--bare`, and one `--add-dir` for each repository the plan names in a gate,
  `files` or `reads`.
- The start record of the installed Claude Code lists no skills.
- With a workspace file in one folder and the repository in another, an executor
  edits a file in `files` and marks a todo done.
- With `CLAUDE_CODE_ENTRYPOINT`, `RATCHET_BY` and `GIT_DIR` set in the shell
  that starts a run, a stub executor that prints its environment shows none of
  them, and a variable the user set to configure Claude Code's sign-in is
  still there.
- A turn whose process exits 1 and whose `result` has `is_error` false is read
  as a clean turn.
- A final message with no ending line is a no-ending failure.
- The permission settings given to the executor deny
  `ratchet plan append ack`.

**Rejected.**
- **A tool for the ending, added through a hook.** Under a managed setting that
  allows only managed hooks, hooks in some settings files do not run, and a
  missing hook fails silently.
- **`--permission-mode auto`.** A tool built on Claude Code used it. It passes
  each call to a classifier, so a run cannot predict which calls are refused. A
  comment in that tool's source, not verified, says `-p` gives up after 3
  refusals in a row or 20 in all. Fixed rules give the same answer every time.

### RUN-10. A local executor gets a small fixed set of tools

**Requirement.** A local executor runs in Ratchet's own loop, against a model
host that implements the Ollama API. Its tools are:

| Tool | What it does | Paths it accepts |
| --- | --- | --- |
| `read` | reads a whole file or a range of lines, up to 2,000 lines a call | `files` and `reads` (LOC-2) |
| `edit` | replaces a range of lines, using the tag an earlier `read` returned (below) | `files` |
| `write` | writes a whole file | `files` |
| `revert_file` | restores a file in `files` to its content when the attempt started, or a file a scope failure named to its content at that file's baseline (LOC-3) | `files`, and the paths the last scope failure named |
| `bash` | runs a command in the run's container (RUN-11) | |
| `todo_start`, `todo_done`, `todo_skip` | change a todo in the step. `todo_skip` takes a reason | |
| `done`, `ask`, `blocked` | the endings (RUN-3) | |

**Paths.** A path is written as in the lists, starting with the repository's
name (FMT-9). A path the table does not allow is refused, naming the lists. The
plan file is never in either list. Ratchet resolves symbolic links before it
checks a path. The target must be inside the repository and on the same list, or
the path is refused, naming the link and the target. The check and the open are
one operation, opened relative to the repository's root, so a link swapped
between them cannot redirect it.

**Arguments.** `read` takes `path`, and optionally `start` and `end`. `edit`
takes `path`, `tag`, `start`, `end` and `text`, and `write` takes `path`, `text`
and `tag`. `bash` takes `command`, `revert_file` takes `path`, the todo tools
take `id`, and `todo_skip` also takes `reason`. `done` takes `summary`, `ask`
takes `question`, and `blocked` takes `kind` and `reason`. Lines count from 1,
and a range includes both its ends. An `edit` whose `end` is one less than its
`start` inserts before `start`.

**`bash`.** Each call starts in the directory of the first repository in the
plan's `repos` that is mounted (RUN-11), and nothing carries over from the call
before. A call that runs for longer than the tool limit (RUN-8) is stopped, and
its result says so with the output so far. Output is cut to 10,000 characters,
keeping the start and the end. A command that prints nothing returns a message
saying it ran and printed nothing.

**Tags.** `read` returns the lines with their numbers and a tag of four hex
characters, taken from a hash of the whole file's content. A read past 2,000
lines returns the first 2,000 and says how to ask for the rest. `edit` takes the
path, the tag, a range of lines and the new text. `write` over a file that
exists also takes its tag.

Both are refused when the tag was not returned by a `read` of that file in this
conversation, or when the file has changed since. A refusal gives the reason and
says to read the file again, and never contains the current tag or the file's
text. A successful `edit` or `write` returns the file's new tag and the changed
lines with their new numbers, and the old tag stops working. Text is written
exactly as given, including its dashes, quotes and spaces.

**Context window.** Ratchet requests a window of the `context` setting (DIS-4),
32,768 tokens by default, in the request options of the host's native chat API.
After the model's first reply it reads the window that the host gave the loaded
model. A smaller one stops the run with an error naming both.

Before each request Ratchet estimates the conversation's size at four characters
per token, and after each reply it uses the host's own count. When either passes
90% of the window, the attempt ends with a budget failure naming the context, and
the next attempt starts a new conversation (RUN-7). A reply cut off by a length
limit (RUN-3) is this failure too when the conversation, with that reply, is past
90%. These are the attempts that filled their window.

**The note.** When the conversation first passes 75% of the window and not 90%,
Ratchet adds a message to the next request. It asks for a note in plain text, of
at most 200 words: what the executor learned that the files do not show, what
failed and why, and what comes next. The text of the reply is the note. A reply
with no tool call is not a no-ending failure here, and a tool call in it runs as
usual. Ratchet asks once in each attempt. After a reply with no tool call, it
sends a message that says to continue the step.

Only an attempt that filled the window passes its note on. The next attempt gets
it after the todos and the changed files, under a line saying that the previous
attempt wrote it and that nobody has checked it. A note is cut to 2,000
characters.

**Reason.** The tool set is small because a model uses every tool it has. With
only todo tools and no command for a close or an ack, a model asked a user to
close the step and did not try to do it itself
([overview.md](overview.md#who-may-do-what)).

Paths are checked after resolution because `bash` can create a link in the
container, while `read`, `edit` and `write` run on the host (RUN-11). A link that
points out of the repository would otherwise let a host tool read or change a
file that the container never mounted.

There is no git tool, and git in the container cannot reset files through the
index (RUN-11). After an edit failed, two models ran a git
command that discarded their own correct work, and one of them reset every file
in the tree. `revert_file` does what those models needed, for one file only.

A silent command reports success because models read an empty result as a
failure.

The tag must come from a `read`, because models copy text that is in front of
them. About once per fifteen refusals, a model reused an identifier quoted in
the refusal, and accepting it would have removed working code. When the refusal
contained nothing to copy, the model read the file again in 151 cases of 154.
Four local models got 83 of 90 edits right whether or not they used the tag, and
miscopied it once in 210 tries.

Ratchet reads the window back because a host can ignore the requested size
without an error. An Ollama endpoint that copies another vendor's API drops the
window option, and one loaded a model with 4,096 tokens when asked for 48,000.
The check waits for the first reply because the model is only loaded then.
Checking earlier refused every model that was not already loaded.

The default window comes from one step. It failed with 16,384 tokens after 25
tool calls, with two empty replies cut off by length, and passed with 32,768 in
31 calls. The 90% limit is a judgment, not a measurement.

The note keeps what an attempt learned by reading and running commands, which
neither the plan nor the files show. Without it, an attempt that filled its
window before it changed a file would give the next one nothing to continue
from. In one measurement, a fresh reader answered 15 of 16 questions correctly
when the notes stated the fact, and none of 4 when they did not. A note can also
be wrong, so the brief gives the plan's own state first and says that the note
is unchecked.

The note is requested at 75% because the reply needs room. In three tries with
an 8-billion-parameter model, the reply took 788 to 2,129 tokens, most of them
for thinking, and at 90% of the default window only 3,277 are left. Each reply
was text with no tool call, and gave the cause of the failed test in the
conversation. The 75% and the 200 words are judgments. Whether the notes help
the next attempt is an open question ([open-questions.md](open-questions.md)).

**Acceptance.**
- `read` of a file outside the list is refused, naming the list.
- A listed path that `bash` has replaced with a link to `/etc/passwd`, or to
  a file in the repository that is not on the list, is refused by `read` and
  by `write`.
- No tool can read or write the plan file.
- `bash` with 50,000 characters of output returns its first and last parts,
  10,000 characters in all.
- A model loaded with a window of 16,384 tokens, with `context` at 32,768,
  stops the run after the first reply.
- An `edit` with a tag the attempt's reads never returned is refused, and the
  refusal does not contain the file's tag.
- An `edit` after the file changed on disk since its `read` is refused, and
  says to read again.
- An `edit` whose new text holds a typographic dash writes that dash.
- A second `edit` using the tag the first `edit` returned succeeds, and one
  using the tag from before the first is refused.
- `write` over an existing file with no tag is refused.
- A conversation that grows past 90% of a 32,768-token window ends the attempt
  with a budget failure naming the context, before the request is sent.
- A scripted model that passes 75% gets one request for a note. When it then
  passes 90%, the next attempt's first message holds the note and says that it
  is unchecked. When its gate fails instead, the next attempt gets no note.
- A scripted model that answers the request with a tool call and no text has the
  call run, and is not asked again.
- A conversation that goes from under 75% to over 90% at once ends with no
  request for a note.
- A reply that is cut off at the end of the window, after a request at 85%, is a
  budget failure naming the context, and the next attempt gets the note.

**Rejected.**
- **Asking for the note as the attempt's last request, at 90%.** It would cover
  the whole attempt. But one tool result can be longer than the room that is
  left, and then there would be no note.
- **Replacing the conversation with a summary, within the attempt.** The model
  would continue from its own unchecked account. A new attempt starts from the
  plan and the files, and the note is an addition to them.
- **A tag on each line.** The two weakest of the four models lost 15 and 19
  edits of 30.
- **Converting typographic characters (dashes, quotes, spaces) to ASCII.** This
  was built and removed. In 19,055 recorded replies, models never added such a
  character on their own, and 289 correct replies contained one copied from the
  file, which the conversion would have broken.

### RUN-11. A local executor's commands run in a container

**Requirement.** In a run with a local executor, `bash` and the step's gates run
in one rootless podman container for the run. The model's loop, and `read`,
`edit` and `write`, run on the host against the mounted files. The model host
stays a network service on the host. A run with a local executor is refused when
no container engine is found.

**Mounts.** The container mounts every mapped repository that any step of the
plan names, in its `files` list, its `reads` list or the directories of its
gates. Each is mounted at its host path. Its `.git`, whether a folder or the
file a linked worktree has, is mounted read-only over itself. For a linked
worktree, the git folder of the repository it belongs to, which contains the
folder that its `.git` file points to, is also mounted read-only at its host
path. Two more things are mounted read-only, for gates on proof files (GATE-12):
the plan's `proofs` folder at its host path, created first if it is missing, and
the running Ratchet's program file at `/usr/local/bin/ratchet`. Nothing else is
mounted: no home directory, no SSH keys, no other checkout, no host caches.

**Image.** The `image` key of the `repository` object in each mounted
repository's `ratchet.json` (GATE-15) is a podman image reference. The image
contains the repository's toolchain. The run is refused when a repository has no
`image`, naming the key, when the mounted repositories name different images,
naming the repositories, or when the image is not present, naming the image.
Ratchet never builds or pulls an image. The run log records the image's digest.

**User.** Commands run as user 0 inside the container, whatever user the image
names. Rootless podman's default user mapping maps user 0 to the user who started
Ratchet, so that user owns every file a command creates in a mounted repository.

**Environment.** The environment keeps tools quiet and non-interactive:
`PAGER=cat`, `NO_COLOR=1`, `CI=1`, and npm's progress, funding and audit messages
off. It is set in the image and on every command.

**Setup and network.** Before the run checks the gates of closed steps (RUN-1),
each repository's `setup` commands (GATE-15) run in a container of the same
image and mounts, with network access. They run in the user's own checkout, so
what they write there, such as a `node_modules` folder, is replaced with what
the container built. A `setup` command that fails stops the run there, with its
output.

Ratchet saves that container as an image with `podman commit`, and the run's
container starts from it with `--network none`. If a repository's `ratchet.json`
sets `network` to `true`, the run's container gets the default network, and
`--check` says so. A step that adds a dependency needs `network` set to `true`,
or the dependency installed by `setup` before the run.

**Cleanup.** The saved image and the container are removed when the run ends.
Each has a label naming the plan and the run, and a run that starts removes any
left by an earlier run of the same plan that crashed.

When a `bash` call or a gate command returns, times out or is canceled, and again
at the end of every attempt, Ratchet stops every process in the container other
than its first, from inside the container, in the order ENG-17 gives. It does not
rely on stopping `podman exec` on the host, because the process inside belongs to
the container.

**Check.** `ratchet plan run --executor local --check` prints the engine, the
user mapping, whether the container can reach the network, the image, and the
`context` setting, so that the user can see what isolation exists. It says that
the window the host gives is checked after the model's first reply (RUN-10). It
warns when `core.hooksPath` points inside a mounted repository. It starts
nothing. With `approval` set to `eyeball`, `--check` with any executor also
prints the result of EYE-4's check.

A Claude Code executor runs without this container. Its own sandbox and
permission settings apply.

**Reason.** A local model that has a shell on the host will use it. One executor
wrote a shell alias into the user's startup file to make its gate pass (RUN-6),
and the container does not mount that file. Gates run inside the container so
that they see the same environment as the executor's commands. The environment is
set on every command because a repository's own configuration, such as an
`.npmrc`, can override the image's.

*Read-only `.git`.* Ratchet's own git runs on the host in the same repositories,
so a writable `.git` would let a command in the container add a hook or a config
entry that the host's git then runs as the user. It also stops the git commands
that discarded two models' correct work (RUN-10). These results were measured on
podman 6.2.1:

| Command in the container | Result |
| --- | --- |
| writing a hook, appending to `.git/config`, rewriting a worktree's `.git` file, removing `.git` | fails: read-only file system |
| moving `.git` | fails: it is a mount point |
| `git checkout -- <file>`, `git restore`, `git reset --hard` | fails: cannot create `index.lock`. The file keeps its change |
| `git stash` | fails: "could not write index". The file keeps its change |
| `git status`, `git diff`, `git diff --quiet` | works |
| `git clean -fd` | deletes an untracked file |
| `git diff \| git apply -R` | puts back a changed file |

The rows from `git checkout` to `git status` were measured with an image's own
git, in a main checkout and in a linked worktree.

*Known limits.* Commands that change only the work tree still work, including
any command that writes a file itself, such as `git show HEAD:<file> > <file>`,
`cp` or `rm`. The scope check (LOC-3) reports such a change outside the step's
`files` list, except to an ignored file. Repository code can also still reach the
host through Ratchet's own commit, which runs the repository's hooks there. A
hook runs code from the work tree that the model may have edited, and a
`core.hooksPath` inside the work tree lets the model edit the hooks themselves,
possibly in an ignored folder that the scope check does not see.

*Proof files.* The plan's own folder is not mounted for its own sake, because
`bash` could then read the plan, which holds the other steps and the names of
acks (RUN-6). The `proofs` folder holds neither. The mounted Ratchet finds no
plan and no workspace file in the container, so every command that needs one
fails there. A release binary is static (ENG-1) and starts in any Linux image.
One built with cgo may not, and the gate is then reported as broken (GATE-2). On
macOS the program is not a Linux one, so such a gate fails there. None of this
has been measured.

A plan kept inside a mounted repository is mounted with it, and `bash` can read
it there.

*Linked worktrees.* The git folder is mounted because a gate may call git.
Without it, git in a linked worktree failed with "not a git repository", and
`git diff --quiet` exited 128 instead of 0. Measured with Go 1.26.8, `go build`
recorded the commit in the binary in a main checkout. In a linked worktree it
built with or without the mount, and the binary contained no commit.

*User 0.* An image whose `USER` is not 0 maps to a subordinate ID on the host,
and the user could not act as the owner of the files it creates. A file created
in the repository from inside the container belonged to the host user, as
measured on podman 6.2.1. The cost is that commands run as root in the container:
a test that expects a permission error can pass the check it means to fail, and a
program that refuses to run as root, such as PostgreSQL's server, does not start.

*Saved container.* `setup` needs the network to install dependencies, and an
attempt seldom does. Saving the container keeps what `setup` installed outside
the mounted repositories, such as a module cache, so the attempt's container can
start with no network. Saving a small container took 0.08 seconds, and a name
lookup failed under `--network none`. How long a large image takes to save is
not measured.

Every container measurement here is from Linux. macOS, where podman runs
containers in a virtual machine, is not tested.

**Acceptance.**
- In a run with a local executor, `bash` running `ls ~` lists no file from the
  user's home directory.
- With an image that has git, `bash` running `git checkout -- <file>` or
  `git reset --hard` fails, and the file keeps its change, in a main checkout
  and in a linked worktree.
- With an image that has git, a gate running `git diff --quiet` on a clean
  tree exits 0 in a linked worktree.
- With an image that has git and Go, a gate running `go build` succeeds in a
  main checkout.
- A repository whose `.npmrc` turns progress output on still gets
  `CI=1` and no progress bars in `bash` output.
- With an image that has git, and a plan home outside every mounted repository,
  a gate running `ratchet verify-proof` on a valid proof file passes in a local
  run, and `bash` can neither read the plan nor change the proof file.
- With no container engine, a local run is refused, and the refusal says why.
- A `bash` call running `sleep 600 &` returns, and no `sleep` process is left
  in the container.
- `bash` writing to `.git/hooks/pre-commit`, to `.git/config`, or to a linked
  worktree's `.git` file fails, and the file on the host is unchanged.
- A file `bash` creates in the repository belongs to the host user, with an
  image whose `USER` names another user.
- `setup` that downloads a dependency succeeds, and `bash` running the same
  download in an attempt fails, unless `network` is `true`.
- Two repositories naming different images refuse the run before any `setup`
  command.
- After a run killed with `SIGKILL`, the next run of the same plan removes the
  container and image the first left behind.
- A `setup` command that exits 1 stops the run with exit 1 and its output.

**Rejected.**
- **A container around the whole loop.** The process reporting on the sandbox
  would then run inside it.
- **A local executor on the host, with a warning.** A warning would not have
  prevented the alias in the startup file.
- **Ratchet building the image from a file in the repository.** It adds a build
  step, a cache and network use to every run, and the user's own tools already
  build images.
- **`--userns=keep-id`.** It is needed only when an image's `USER` line names
  another user, and running as user 0 removes that need with one flag.
- **Filtering the attempt's network down to a list of hosts.** In a rootless
  container this works only with extra privileges inside the container, and an
  attempt that needs no network is better served by none.
- **A `git` first on the `PATH` that prints that git is not available and exits
  1.** Measured with Go 1.26.8, `go build` failed with it ("error obtaining VCS
  status: exit status 1") and succeeded with no git on the `PATH` at all. A gate
  that calls git would fail too. The stub would also stop `git clean` and
  `git apply`, which the read-only `.git` does not, but only for a command that
  runs `git` without its full path.
- **Leaving a linked worktree's git folder unmounted.** A gate that calls git
  would then fail in a linked worktree and pass in a main checkout.

## What a run writes

### RUN-12. A run commits only as the `commits` setting says, and the executor never does

**Requirement.** The executor never commits, whatever the setting (RUN-9,
RUN-10). With `commits` set to `user` (AGC-8), Ratchet commits nothing, and the
work stays in the working tree for the user or the tool that started the run.

With `commits` set to `agent`, Ratchet commits each step's work, in each
repository the step changed, when the step closes in a run or when the run
pauses at it for an ack. The gate and the scope check have passed in both cases.
When the user does not give the ack and the step is reopened, the commit stays,
and the fix is a second commit.

The commit holds every path that changed during an attempt at the step, since
the run's last commit for that step if it has one, and that differs from `HEAD`.
An attempt lasts from its start until its gates end, and one that crashed lasts
until the next attempt starts (LOC-3). A path in the commit is committed whole,
including any change it held before the step. The run prints every other path
that differs from `HEAD`, as not committed. The commit's message is:
- the subject is the step's title, without a leading `Step` and its number, such
  as `Step 3:`
- the body is the plan's title and the step's ID
- there are no trailers.

When the plan file is in a repository the step changed, its changes from the
step (the checkboxes and the record's rows) go in the same commit.

A commit that fails, because a hook refused it or for any other reason, stops
the run with exit 1. Ratchet prints the commit's output and writes it to the run
log. The step keeps its status, and the work stays in the working tree. The next
run tries the same commit again. When the work, the branch or the step has
changed since, it names the uncommitted paths instead (CON-9).

**Reason.** A user who lets agents commit wants a run to commit too, at the
point where the work is proved.

The commit does not wait for an ack, because the step then closes outside a run,
where no run is there to commit it. Until the next run, files can change, the
branch can switch, and the step can be fixed and closed in a session, so a later
commit could leave out new files or hold work of another step. The user has
already let agents commit without being asked. A commit does not void the gate's
pass, because a fingerprint covers files and not commits (GATE-8).

A commit per step means one step can be undone on its own: reverting the commit
undoes the step's work, and the next run's check reopens the step (GATE-14).
Ratchet makes the commit because it knows when the step's gate has passed, while
an executor would commit before its gates passed.

A step's number is left out because it means nothing in a repository's history
and is wrong once steps are reordered. A trailer says nothing about why the
change was made. If a repository's hooks require another message form, the run
stops at its first commit, and the user then sets `commits` to `user` for that
workspace.

**Acceptance.**
- With `commits: agent`, a run that closes two steps leaves two commits, each
  with its step's title.
- With `commits: user`, the same run leaves no commit and the changes in the
  working tree.
- With `commits: agent`, a run that pauses at step 1 for an ack has committed
  step 1's work. The ack then closes the step without running its gate, and the
  next run makes no commit for it.
- An attempt that added a file and was killed, followed by an attempt that
  finishes the step: the commit holds the file.
- A file the user changed before the run, and no attempt changed, is not in the
  commit, and the run's output names it.
- A step titled `Step 2: Add the export query` is committed with the subject
  `Add the export query`.

**Rejected.**
- **Never committing in a run.** It was simpler, but a user who wants commits
  got one large change at the end and no way to undo one step.
- **Committing a paused step's work on the next run.** The history would hold
  only work the user has acked. The rules needed to make it safe refused the
  commit whenever the plan was in the code repository, and left work uncommitted
  while the plan read ready to land.

### RUN-13. Every run keeps a log the user can follow live and a test can replay

**Requirement.** A run writes one log file in JSON lines, under the workspace's
`logs` folder (DIS-4), named and kept as GATE-16 says. Its first line contains
the plan file's path with symbolic links resolved, which a resumed run matches
on (CON-9). Its first line also holds the log format's version, and a run
refuses to resume from a newer one, as `io`. Each line has a sequence number, a
time and a type. The format is Ratchet's own and not part of the contract: other
programs read the run summary (AGC-13). The log contains:
- every request to the model and every reply, whole. Claude Code's partial
  records (RUN-9) are not written
- every tool call and its result
- every gate run
- every failure with its type, and every ending
- every question, every input given, and the count of asks per step
- for each attempt, the model the executor reported at start, and the effort that
  was requested, since Claude Code does not report effort
- for each attempt of a Claude Code executor, the cost and token counts from
  every `result` record. An attempt has one for each turn, and an answered ask
  is an attempt of its own (RUN-17 says what an attempt cost)
- every note an executor wrote (RUN-10).

Lines are written as they happen. The file is flushed to disk at each step's end
and after each line that a resumed run depends on (CON-9). A line the run cannot
write stops the run with exit 1 and the code `io`, because a resume depends on
it.

A last line that is cut off, as after a crash, is detected by its sequence
number and ignored. A resumed run appends to its own log, so one run is one file
however often it resumes. A new file starts when the latest log for the plan's
path (CON-9) ends with `finished` or has been removed, whatever executor either
run used. A run log has no size cap, because a resume and a replay need every
line, and the operation budget (RUN-8) limits its length.

When a run ends, for any reason, it prints and logs a summary with one line per
step it worked: the attempts, the tool calls, the failures by type, the cost if
it is known, and the ending.

A recorded log can be replayed as a test, with the model's replies taken from the
log. A request that does not match the recorded one fails the test.

**Reason.** The log is how a user who was away learns what happened. It is a text
file so that `tail -f` can follow it, which a database would not allow. Replay
turns a run that failed into a test that fails the same way. In one research
effort, a full log showed that nineteen apparent faults in a model were faults in
the tooling that measured it.

A step that took far more tool calls than its neighbors is a sign that the step
was written badly, and the summary shows this without reading the log.

**Acceptance.**
- A run's log can be read line by line while the run works.
- A log whose last line is cut off is read without error, and the cut line is
  reported.
- A recorded run replays without a model, and a changed brief fails the
  replay.
- A run that stops at its second step prints a summary with two lines.
- A run whose plan has a `depends_on` cycle is refused as `plan-has-findings`,
  and one whose plan only has a group name near another starts.

**Rejected.** A copy of the changed files after every operation. It would show
what a `bash` command changed, which the log does not, but it needs storage on
every call, and no case has needed it yet. The step's baseline (LOC-3) and
`revert_file` already restore a file to a known point.

### RUN-14. A HEAD that moves during an attempt stops the attempt

**Requirement.** At the start of each attempt, Ratchet records the HEAD of each
repository the plan names in a gate, `files` or `reads`. If a repository's HEAD
moves during the attempt and Ratchet did not move it, the attempt is stopped and
logged as an outside change. Then:
- with a local executor, whose container cannot change a repository's git state,
  the attempt starts again from the new state and does not count as an attempt
- with a Claude Code executor, which has a shell, the run stops with exit 1,
  naming the repositories and both HEADs in its output and the run log.

**Reason.** A commit or checkout by the user or another process changes the
files that the model is working on. One investigation blamed the model for the
effects of such a change, and spent hours looking for a fault in a model that
had done nothing wrong.

A Claude Code executor could have moved HEAD itself, if a git command got past
its deny list (RUN-9). Ratchet cannot distinguish that from a change by the user,
and a free restart would reward the executor for the commit, so the run stops for
the user to look.

**Acceptance.**
- With a local executor, a commit made in a mapped repository during an
  attempt stops the attempt, logs it, and starts a new attempt that does not
  count against the limit.
- With a Claude Code executor, the same commit stops the run with exit 1 and
  an outside change in the run log, and appends no row.

### RUN-15. A run notices changes to its plan that its own commands did not make

**Requirement.** During a run, Ratchet keeps a copy of the plan file as it last
read or wrote it. After every attempt, and before each write of its own, it reads
the file again and compares the two in three parts:
- the record's rows that were there before must be unchanged, byte for byte
- the plan's text outside the record must be unchanged, with two exceptions. The
  marks of todo checkboxes (FMT-6) may change, on the todos of the step being
  worked only. The `priority` line may be changed, added or removed (ORD-17)
- rows appended to the record since are accepted, except `close` and `checked`.
  The executor may run Ratchet's own commands, such as `ratchet skip` and
  `ratchet gate`, and the user may append a row such as `park` (RUN-2). The one
  `close` row accepted is for a step that was waiting for acks before the
  attempt began, because a user's last ack writes it (GATE-5). No other command
  than the run's own writes a `close` or `checked` row while the run holds the
  plan. The run log lists every row appended by another process during each
  attempt.

A change these rules do not allow stops the run with exit 1 and appends nothing.
When the change alters the plan's contract hash (STA-9), the ending is
`contract-changed` (LOC-3), and otherwise `plan-changed`. Ratchet prints the
difference, saves the copy it last saw in the logs folder, and names that copy
in the output and the run log.

A run never reuses a gate pass (GATE-7) that another process appended during one
of its attempts, and neither does the same run when it resumes, which reads the
list from its log. A gate the executor proved with `ratchet gate` therefore runs
again at the close.

This applies to both executors, wherever the plan's home is. A local run also
checks the step's contract (LOC-3).

**Reason.** Anything that can write the plan file can forge a pass row. A Claude
Code executor has a shell and a `Write` tool with the user's permissions, and the
scope check (LOC-3) does not see a plan whose home is outside every mapped
repository. A forged row looks the same as a real one, so during a run Ratchet
does not reuse any pass that another process appended during an attempt. The
cost is one more run of a gate the executor already ran.

During a run, Ratchet changes the plan in three ways only: it appends rows, it
changes the mark of a todo, and it changes the priority when a caller such as
Boss asks (ORD-17). A user can also change the priority by hand, since it
changes nothing that was approved (ORD-13). Any other change was not made by
Ratchet. The printed difference and the saved copy let the user find it and
restore the plan.

Known limit: a well-formed row of another kind, such as a `skip`, appended by
hand during an attempt is accepted as if a command had written it. A session
agent can do the same (GATE-7).

**Acceptance.**
- A Claude Code executor stub that appends a pass row with the current
  fingerprint has that pass ignored at the close, which runs the gate.
- The same run, stopped and resumed, still ignores that pass.
- An executor stub that appends a `close` row for its step stops the run with
  exit 1.
- An executor stub that changes an earlier row stops the run with exit 1, and
  its output names the saved copy.
- An executor stub that runs `ratchet done` on its todo does not stop the run,
  and neither does one that runs `ratchet skip` with a reason.
- An executor stub that changes a todo's mark in another step, or a word of
  the step's prose, stops the run.
- A run continues when the plan's priority changes during an attempt.

**Rejected.**
- **Only denying the executor writes to the plan's path in Claude Code's
  permission settings.** `Bash` can still write the file. The rule may be added
  as a first barrier, like RUN-9's deny list.
- **A read-only mount of the plan file in a local run's container.** This was
  tried and dropped. Measured on podman 6.2.1: after the host replaced the plan
  file by renaming a new one over it, as Ratchet's writes do (CON-1), the
  container's mount still showed the old file, and writing to the plan's path
  inside the container wrote to the new file on the host.

### RUN-16. A run reports each thing that happens, as it happens

**Requirement.** The function a caller passes to receive a run's progress
(ENG-2) gets these events. Each has its time and, once a step is being worked,
the step's ID and the attempt's number. A gate event holds the step whose gate
it is, because a run also checks the gates of closed steps (RUN-1). The gates of
an attempt come before its `attempt ended`.

| Event | Also holds |
| --- | --- |
| run started | the path of the run log |
| attempt started | the executor, the requested model and effort, and whether it continues a conversation (RUN-4) |
| model reported | the model that the executor or the host says it uses |
| thinking started, thinking ended | |
| text | one block of the model's text, when it is complete |
| action started | an ID for the call, the tool and its arguments |
| action ended | the same ID, the result, and whether the call was refused or failed |
| output received | nothing. It is sent at most once a second while the model writes |
| gate started, gate output, gate ended | the command. Then each line, tagged as GATE-4 says. Then the gate run (AGC-13) |
| attempt ended | its ending or failure (RUN-3), and its cost if it is known (RUN-17) |
| waiting to retry | the time of the next attempt, after a transport failure (RUN-7) |
| run ended | the run summary (AGC-13) |

Both executors give the same events. An action or a block of thinking that an
attempt leaves open gets its end before `attempt ended`, and the action is
marked as failed.

For a Claude Code executor, an action starts with the first record that has its
ID and ends with the result for that ID, and several can be open at once.
Thinking starts and ends with its block in the partial records (RUN-9). For a
local executor, thinking starts with the first part of a reply that has text in
the host's `thinking` field, and ends with the first part that does not.

A function that fails or is slow does not change what the run does, except that
the run waits for it to return. The events are the engine's, and
`ratchet plan run` prints what RUN-1 and RUN-13 say. A user follows the same
things in the run log while the run works.

**Reason.** A caller such as Boss shows what an executor is doing and how long
each action took. Without these events it would have to read the run log, whose
format is not part of the contract (RUN-13).

`output received` is there because a lost connection has no record of its own,
only silence. A caller can then tell a model that writes a long reply from one
that has stopped.

Measured on Ollama 0.40.7, one model sent its thinking in the `thinking` field
before its text. It also sent thinking when the request turned it off, so the
events come from the reply and not from what was requested.

**Acceptance.**
- A recorded Claude Code attempt with two calls open at once gives each its own
  start and end.
- A scripted local attempt and a scripted Claude Code attempt with the same
  calls give the same events, apart from their times, IDs and cost.
- When the user cancels a run during a call, the call's end comes before the
  attempt's.
- An unknown kind of record from Claude Code gives no event, and does not stop
  the run.

**Rejected.** Making the log's format part of the contract. The log holds whole
requests and replies in the form each executor uses, so every change to an
executor would change the contract.

### RUN-17. The cost of each attempt is reported, and a run can have a limit on it

**Requirement.** An attempt's cost, in US dollars, is the `total_cost_usd` of
the last `result` record of its Claude Code process. A step's cost is the sum of
its attempts, and a run's is the sum of its steps. Each is reported in the
events (RUN-16) and in the run summary (AGC-13).

When Ratchet stops an attempt, for a budget (RUN-8) or a cancel, it first sends
Claude Code an interrupt and waits up to 5 seconds for the `result` record. Then
it stops the process as ENG-17 says. The record gives the cost, and does not
change the type of the failure.

An attempt that still ended with no `result` record has no known cost. It is
left out of the sums, so `--max-cost` does not count it, and the summary says
how many such attempts there were. A local executor reports no cost.

`--max-cost <dollars>` takes a number above zero. Before each attempt after the
first, the run adds up what the attempts since this command started have cost.
If that has reached the limit, the run stops with the ending `cost-limit`. A
step whose gate passed is closed and committed first, because that belongs to
the attempt that did the work. A run that would stop there for another reason,
such as a missing ack, gives that reason. A local run given `--max-cost` is
refused as `usage`.

**Reason.** Boss gives each task a limit on cost, and a user who starts a run
before leaving has the same use for one. Only the log had the cost.

The interrupt is sent because a process that is killed reports nothing, and an
attempt that ran into a budget can be the most expensive of the run. In three
probes on 2.1.357, a turn interrupted during a command ended with a `result`
record that had the cost. The 5 seconds are a judgment.

The limit is checked between attempts, so a run can exceed it by up to one
attempt. Stopping an attempt in the middle would leave changes that the next one
has to read again before it can continue.

The limit applies to one command and not to the whole log, so running the
command again works. If it applied to the log, the next command would stop at
once unless the user had worked out a new total.

Claude Code calculates the cost from its own prices, and with a subscription it
is not what the user pays. The total is a running one for each process and
starts again from zero with the next (measured on 2.1.357), so the last record
of the process holds the whole attempt.

**Acceptance.**
- An attempt with two `result` records, of 0.10 and 0.25, cost 0.25.
- With `--max-cost 1` and attempts that cost 0.60 each, a run of three steps
  closes two and stops with `cost-limit` and exit 0. The command it prints has
  no `--max-cost`.
- With `--max-cost 1`, a run of one step whose attempt cost 1.50 ends as
  `finished`.
- With `--max-cost 1`, a run whose first step cost 1.50 and needs an ack ends as
  `waiting-for-acks`.
- An attempt stopped for repetition has its cost in the summary. One whose
  process ignores the interrupt is counted as one of unknown cost.
- `--executor local --max-cost 1` is refused.

**Rejected.**
- **Passing the limit to Claude Code, as `--max-budget-usd`.** It stops during
  an attempt, about one request over the limit (one measurement). The run would
  leave a step half done, for the reason above.
- **A call that asks a running run to stop after its attempt.** It would let a
  caller raise or lower the limit during a run. With the flag, a new limit
  applies only when the run is started again. But the caller would need a way to
  reach the process that runs it, and the limit on cost is the only known use.
