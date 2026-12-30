# Gates

A step can close only after its gate commands exit 0. Ratchet runs them, records
each result, and reuses a pass while the files it covered are unchanged. This
document defines how gates run, when a pass is reused, how gates share a
machine, how a slow proof is recorded, and how a gate is checked for whether it
can fail at all.

## Running a gate

### GATE-1. A step's gate is the plan's commands, then the step's, resolved in one place

**Requirement.** A step's gate is the plan's gate commands followed by the
step's own, with a repeat of the same command in the same repository and
directory dropped. A command with no `repo` runs in the plan's one repository.
Its directory is compared and recorded as a cleaned path from that repository's
root, `.` for the root, so `./app` and `app` are one directory. The first of two
repeats is kept, with its timeout. One function resolves a step's gate. Closing,
the `gate` command, listing and JSON output all call it, and it returns an error
when the gate cannot be read, which every caller must handle.

**Reason.** When two parts of a tool each work out which commands a step needs,
they eventually disagree, and a listing then shows a gate that the close does
not run. The function returns an error so that every caller has to decide how to
treat an unreadable gate, and does not take it for a gate with no commands. When
one resolver like this was changed to return an error, the code stopped
compiling at all nine places that called it.

**Acceptance.**
- For each fixture plan, the gate shown by listing, the gate in JSON, and the
  commands a close runs are the same list in the same order.
- A step whose block does not parse shows the error in listing and JSON, and
  its close is refused (FMT-10).

### GATE-2. The shell runs each command, with a timeout and a separate process group

**Requirement.** Each command runs as `sh -c <command>` in its directory, in a
new process group. Its timeout is the first of: the `timeout` given with the
command, the `timeout` in its repository's `ratchet.json` (GATE-15), and 20
minutes. When the timeout passes or the caller cancels, Ratchet stops the
process group in the order ENG-17 gives, `SIGTERM` and then `SIGKILL`, and
reports the command as timed out or canceled. A timeout is a failure. A cancel
fails the close and is not recorded (STA-2). Ratchet writes `--` between `-c`
and the command, so that the shell does not read a command that starts with a
dash as its own option.

The shell that leads the process group does not run the command itself. It runs
a second `sh`, the same program, which does, and then exits with its status. So
a command that a signal ends is reported with exit 128 and the signal's number,
and Ratchet's narration names the signal. A command that ends itself with
`kill 0` gives 143. The first shell catches `HUP`, `INT`, `QUIT`, `TERM`,
`USR1`, `USR2`, `PIPE` and `ALRM`, so a command that traps or ignores one of
them and sends it to its group does what it does under `sh` alone.

One thing differs from `sh` alone: `$$` is not the process group's ID. `kill --
-$$` finds no group, so `(false || kill -- -$$); echo ok` passes where it would
be killed. A command signals its group with `kill 0`.

A command that leaves processes running when it exits has them stopped, and the
result and the narration give their process IDs. A command that exits 0 still
passes. This finds them by the mark ENG-17 describes, so it has that rule's
limits.

A command that the shell cannot find (exit 127) or cannot execute (exit 126)
is reported as a broken gate, apart from an ordinary failure. It still fails
the close. A command that could not start, such as one whose folder is missing
(DIS-6) or one with no `sh` on the `PATH`, is reported as a broken gate too, and
so is a command of only blank lines, comments and line continuations, which the
shell exits 0 for.

A command gets the environment of the process that runs the gate, so settings
there can change what it checks: `MAKEFILES` adds rules to every `make`,
`SHELLOPTS=noexec` makes `bash` run nothing, and a variable given on an outer
`make`'s command line can override one in a Makefile. Ratchet removes only the
`make` variables ENG-17 names. Removing the rest would also remove settings
that a project's commands need.

A command that exits 0 while a repository its gate runs in changes, so that the
fingerprints before and after differ, has failed too (STA-2). The close also
fails, with no failed command, when a repository's fingerprint after the last
command differs from that of a pass the close would rely on. No row records a
failure then, so the step keeps the status it had. In both cases the output
names the repository and the changed paths, says to run `ratchet done` again,
and says that a file the gate writes on every run belongs in `.gitignore`. When
a fingerprint could not be taken instead, the output names the repository and
why, and says nothing of `.gitignore`.

Each repository of a gate is fingerprinted once before the first command starts
and once after the last one ends, and every command that runs records those two.
So a change that is still there at the second fingerprint fails each command of
the run that exited 0, also one in another repository or directory, and its
outcome is `failed` with `exit` 0. The second fingerprint is the last check of
the files. A close records it and relies only on passes that match it, and a
later change shows as a difference from the record.

The second fingerprint is taken only when a command ran to its end. When every
pass was reused, or a cancel ended each command that ran, the first is the only
one. After a cancel, git has 10 seconds for the second fingerprints, taken side
by side, and for the list of changed paths. A fingerprint that it has not taken
by then is `null` in the rows. A command that exited 0 then has no row, as a
canceled one has none, and its outcome is `canceled`, unless a repository that
was fingerprinted has changed, which fails it as above. Whether it passed cannot
be told, and a row with a `null` would be a failure that ends the acks already
given (STA-4). A command that failed keeps its row, with the `null`. The 10
seconds are a judgment. Waiting for the repository's gate timeout was not chosen,
because the caller has asked for the command to end.

**Reason.** Ratchet stops the whole process group because a gate command is
often a pipeline with children, such as a test run piped through `tee`. If only
the shell is killed, the children keep the output pipe open, so the caller never
returns. The shell on Linux forks for a single command too. An earlier runner
that killed only the shell therefore hung whenever a gate was canceled on Linux,
while its tests passed on macOS.

A shell replaces itself with the last program of its command. `setsid` run by
the leader of a process group forks, and its parent exits 0 at once, so
`setsid false` passed while `false` ran on until the cleanup stopped it. With a
shell of Ratchet's as the leader, `setsid` does not fork, and the command's
status is its program's. The cost is that a signal that ends the command shows
as an exit code. Reading the signal from the second shell would take a second
channel between the two, which a command could write to.

A shell that leads a group and does not catch a signal that the command handles
ends by it, and the command fails though it passes under `sh`. The signals
caught are those that end a shell and that a script sends on purpose. `KILL`
cannot be caught. Making the second shell the group's leader would keep `$$` as
the group's ID and bring back the failure with `setsid`, which forks exactly
when its caller leads the group.

A command that asks to detach still exits 0, as under `sh` alone: `&`,
`setsid --fork`, and a `setsid` run by another one, as in `setsid setsid false`
or `setsid sh -c 'setsid false'`. No shell around the command can change that.
The result says what was still running and was stopped, which leaves out work
that had already ended. Failing such a command was not chosen, because a test
suite that leaves a helper process behind has still passed.

The timeout is set per command and per repository because a fixed limit of 5
minutes was tried and did not fit. One project had a suite that needed between 5
and 7 minutes, so its gate had to be split into three commands, each running a
range of the tests. A slow suite belongs to its repository, so most projects set
the timeout once in the repository file instead of in every plan. The 20-minute
fallback is a judgment, not a measurement: long enough for a full suite on a
loaded machine, and short enough that a user notices a hung command in the same
sitting.

The fingerprints are shared because one for each command would start git's
processes again for every command (ENG-13), and because commands in different
directories run at once (GATE-3), so a change cannot be assigned to one of them.
Taking another fingerprint while the close writes was not chosen: it would hold
the lock for as long as git takes, and files can change just after it too.

A pass during which files changed proves nothing about the files as they are now
(GATE-7). A gate that formats code changes files on its first run and none on
the next, so running the close again succeeds.

A broken gate is reported separately because it never checked anything. A gate
that runs a program that does not exist fails on every tree, so it looks strict
while proving nothing. An ack name typed in place of a gate command also appears
this way.

**Acceptance.**
- `sh -c 'sleep 100 | cat'` canceled after one second returns within two
  seconds of the cancel, and no `sleep` process is left.
- A command with `timeout: 1s` running `sleep 5` is reported as timed out.
- A repository whose `ratchet.json` sets `timeout` to 2 seconds times out a
  `sleep 5` gate that sets no `timeout`, while a gate in that repository with
  `timeout: 10s` completes.
- `not-a-program --flag` is reported as a broken gate, with exit 127 named.
- The process-group tests run on Linux as well as macOS.

### GATE-3. Commands in one directory run in order, and directories run side by side

**Requirement.** A gate's commands are grouped by the directory they run in.
Each group runs its commands one after another, and a failure ends that group
only. The groups run concurrently, so a single gate run shows the failures of
every group. Ratchet reports results in the order the gate declares its
commands. Two paths that lead to one directory, as through a link, are one
group, also when part of the path does not exist yet. After a cancel, a command
that had not started is reported as canceled, and one that follows a failure in
its group as not run.

A command whose pass is reused (GATE-7) is reported as reused whatever happens
in its group, because that is decided before any command starts. It does not end
its group, and a failure or a cancel before it does not change its result. The
commands of the group that have to run keep their order.

**Reason.** A command may need an earlier one in the same directory, such as a
build that needs installed dependencies, so its result after a failure would
mean nothing. Commands in two repositories rarely depend on each other, and
running them in sequence added their times together.

A reused pass was recorded for these files, so an earlier failure in the group
says nothing about it. The cost is that a reused command, such as an install of
dependencies into an ignored folder, does not run again for a later command that
needs its output. `ratchet gate` runs all of them (GATE-6).

**Acceptance.**
- Two commands in two directories each wait until the other has created a file.
  Both finish within a timeout, which is impossible if they run in sequence.
- In a group of three commands where the second fails, the third does not run,
  and a group in another directory still runs to its end.

### GATE-4. Output is streamed by line, and the failing command's output goes back to the worker

**Requirement.** While a gate runs, each line of output is delivered as it
arrives, tagged as standard output, standard error, or Ratchet's own narration.
An unterminated last line is delivered. A line longer than 256 KiB is split,
never dropped. Ratchet reports a command's result as soon as the command exits.

When a gate fails, the worker receives the failing command's output, cut to its
last 200 lines or 16 KiB, whichever is less, with a line giving the number of
lines cut. The cut is made at the start of a line, except that a last line
longer than 16 KiB keeps its last 16 KiB. The limit is a judgment. When the
workspace sets `logs` (see [discovery.md](discovery.md), DIS-4), the output of
every gate run is written there, up to the caps, names and retention GATE-16
gives.

A line ends at a line feed, at a carriage return, or when its command ends, and a
split does not fall inside a UTF-8 character. Lines that are delivered, logged
or returned to the worker are escaped as AGC-12 says, and so is each byte that
is not UTF-8. A tab is kept. In delivered lines and in the log, a sequence that
sets colors or weight (`ESC [ ... m`) is kept too, and such a line ends by
resetting them. The output returned to the worker has no such sequences.

A command never waits for the reader of its output. Lines that the reader has
not taken are held, up to 8 MiB, counting 128 bytes for each line beside its
text, and past that, lines are left out and a narration line in their place
gives their number. When the gate has ended and its log has all of them, a
narration line says so. After a cancel or a timeout, Ratchet stops waiting for
a reader that has not taken a line for 2 seconds, and after a cancel it waits
no longer than 2 seconds in all. The result counts each command's undelivered
lines. The log has every line, up to its caps.

**Reason.** Output is streamed so that a user watching a slow gate can see it
working. An agent that gets a failure needs the lines that say why, and a
failing test runner prints its summary last. An unterminated last line is
delivered because panics and prompts often end that way. A very long line is
split because a line reader with a fixed buffer would fail the whole run. A
carriage return ends a line so that a progress bar, which writes no line feed
until it is done, is seen as it moves.

A gate's output is whatever the code under test prints, so it is not trusted in
a terminal. Colors are kept because test runners mark failures with them, and
they change nothing but how text looks. The worker reads the returned output as
text, where the sequences are noise and a cut could fall inside one.

A reader that stalls, such as a pipe nobody reads, would block the command that
is writing to it, hold up the other directories, and leave a cancel waiting.
Holding every line without a limit was not chosen, because a command that
prints in a loop would use all memory.

Standard output and standard error are read at the same time, so their order
relative to each other is not kept. The tag is kept because consoles color the
two differently.

**Acceptance.**
- A command that prints a line, sleeps, then prints another delivers the first
  line before it exits.
- A command whose output ends without a newline delivers that last line.
- A 1 MiB line arrives as several lines and the run succeeds.
- A failing command that prints 10,000 lines gives the worker only the last
  lines up to the limit, and the log file holds all of them.

### GATE-5. Gates run when a step is said to be done, before any ack

**Requirement.** When a worker says a step is done, Ratchet checks that every
todo in the step is done or skipped, then runs the gate. If the gate passes and
the step needs acks, the step waits for them, and its status says the gate
passed and which acks are missing. When the last ack arrives, the step closes
on the recorded pass without running the gate again, as long as the pass still
holds (GATE-7).

An ack is refused, and nothing is written for any name given, in the first of
these cases that applies to one of them:
- the step is closed, and its close did not count that name. The refusal says
  that the step is closed.
- the step does not declare that name (FMT-9), or declares no acks. The refusal
  lists the names the step declares, or says it needs none.
- the step is not waiting for acks (STA-4). The refusal names
  `ratchet done <step>`.

An ack that is not the last writes its row and runs nothing. When files changed
after the pass, the last ack runs the gate again. If the
close fails, Ratchet writes the gate rows and no `ack` row, prints the failure
as `ratchet done` does, and exits 1. When a command failed, the step is then
working, and the acks given before the failure no longer count (STA-4).

Known limit: an ack counts until a reopen or a failed gate. One given before a
change of the files, of the gate or of the wording of its claim still counts
when the gate then passes. An `ack` row holds the name alone, and voiding it by
fingerprint would make a status need git (STA-12).

**Reason.** A user asked for an ack should be judging work that already passes
its checks. A user who acks first and then finds the tests failing has wasted
time, and cannot be rerun the way a command can.

**Acceptance.**
- A step with an open todo is refused, naming the todo, and no
  command runs.
- A step needing one ack runs its gate when said to be done, shows "gate
  passed, waiting for tearout-matched", and closes when the ack is given,
  running nothing.
- If the step's files change between the pass and the ack, the ack's close runs
  the gate again. If it fails, no `ack` row is written, and after the fix
  `ratchet done` leaves the step waiting for every ack.
- An ack on a step nobody has said is done is refused, naming
  `ratchet done <step>`, and writes no row.
- An ack with a misspelled name is refused, lists the step's ack names, and
  writes no row.

**Rejected.**
- **Checking acks before running gates.** It made the user approve work whose
  checks had not run. Its reason, avoiding a wasted run, is answered by reuse.
- **Recording an ack the step does not declare.** A misspelled name would be
  written, count for nothing, and leave the step waiting with no error.

### GATE-6. A gate can be run without closing anything

**Requirement.** `ratchet gate <step>` runs the step's gate without checking its
todos or acks, and never closes the step. Ratchet records the results as it does
for any gate run, so a later `ratchet done` can reuse them. A todo ID is
refused, and the refusal prints the `ratchet gate` command for the todo's step.
When neither the plan nor the step has a gate command, it says that nothing was
run.

The gate of a parked plan is refused (STA-7), and that of a closed or blocked
step runs. The command exits 0 when every command passed on files that stayed as
they were, or when there is none, and `passed` is then true. It exits 1 when a
command failed, files changed, the gate was canceled or its results could not be
recorded. Each line of a command's output goes to standard error as it arrives,
written `<number>| <text>`, where the number is the command's place in the gate,
from 1, and a line of Ratchet's own is written `ratchet: <text>`. The result goes
to standard output when the gate has ended. `SIGTERM` cancels the gate (GATE-2),
and so do `SIGINT` and `SIGHUP`, unless Ratchet was started with that one
ignored, as `nohup` starts it with `SIGHUP`. An ignored `SIGTERM` cancels too,
because Go does not say that it was ignored.

A reader of standard output or standard error that goes away, as `head` does,
does not stop the gate, and `ratchet done` treats its gate the same way. The
commands are in process groups of their own, so ending at that write would leave
them running and their rows unwritten, and whether it did would depend on when a
command printed. Output for the closed stream is dropped, the other stream and
the log still get theirs, the rows are written, and Ratchet then ends by
`SIGPIPE`, which a shell reports as status 141 (AGC-14).

`passed` in the JSON document is what the commands gave. Its `error` says why
the command did not succeed: why the results are not in the record, or else
`gate-failed`. A canceled gate has `passed` false and no `error`, unless its
results could not be recorded.

No lock is held while the commands run (CON-6), so the rows are added to the plan
as it is when they end. They are written when the step was closed, its todos or
gate block were edited, or the plan was parked in the meantime, because the
commands did run. Nothing is written when the step was removed or retitled, the
plan's file was renamed or removed, another plan is at its path, or the plan
cannot be read. The command then says that the gate's commands ran and that
their results are not in the record, and exits 1. A moved plan is not searched
for by its ID.

**Reason.** Agents run the checks by hand before declaring a step done, and then
the close runs them again. In a survey of 52 transcripts, an agent had run the
same checks by hand at most three commands before the close in 78 of 162 closes.
Only 5 of 265 attempts to close failed at that point. In one project a close
took between 42 and 61 seconds, almost always to repeat checks that had just
passed. Recording this command's passes makes the agent's own check the proof.
When reuse was added, a gate of four commands across two directories ran in
about 50 seconds, and the close that followed reused all four and took 0.26
seconds.

Ratchet writes the pass rows itself, so the command, its directory and the
fingerprint come from the same run that returned the exit code, and a pass
always describes the gate that produced it. An agent once wrote its own script
that ran the checks in parallel and wrote pass records for the tool to trust,
and the script was removed.

**Acceptance.**
- `ratchet gate` on a step with open todos runs the gate and changes no
  checkbox.
- A `ratchet gate` that passes, followed by `ratchet done` with nothing changed, runs
  no command.
- `ratchet gate` with the ID of a todo is refused, and the refusal prints the
  `ratchet gate` command for the todo's step.

## Reusing a pass

### GATE-7. A close reuses a pass only while the pass still holds

**Requirement.** When `ratchet done`, a step's last ack or a recheck of closed
steps (GATE-14) checks a gate, it uses an earlier recorded pass of a command
only when all of these hold:
- a `gate` row in the plan, for any step, records a pass of the same command in
  the same repository and directory, and no later row for that command,
  repository and directory records a failure
- the run of that row started in a later second than the one in which any
  failure of that command, repository and directory that is recorded above it
  ended. A run started `ms` before its row's `at`
- for each repository that any command of the gate runs in, the fingerprints in
  that row, taken before and after the run, both equal the current one. A
  repository missing from either map counts as not equal.

If any is false, or Ratchet cannot take a fingerprint, it runs the command. A
`close` or `checked` row names each pass it used by the step and time of its
`gate` row, and marks the ones it reused (STA-2).

A fingerprint that cannot be taken now means that no command of the gate is
reused, also when the row holds `null` for that repository too: two nulls make a
row a pass (STA-2) and say nothing about the files. A failure is any `gate` row
that is not a pass by STA-2, so a run during which any repository in its maps
changed is one. The rows can be of any step, one that the plan no longer has
included, and any pass below the latest failure can be the one that is used, not
only the latest pass. A plan with a row that cannot be read is unreadable
(FMT-11), and no pass of it is used. A pass has no age limit. A command whose
directory is not there is run, and is not reused (DIS-6), because a fingerprint
holds no empty directory.

The rule on times only ever refuses a pass that the order of the rows would
allow. Known limits of it:
- A failure and a pass in the same second count as overlapping, so a command
  that is run again at once after a failure runs one more time.
- A failure whose `at` is ahead of the clock, from a wrong clock or a hand edit,
  stops every reuse of its command until a run starts after that time. The row
  stays in the record, so one far in the future stops reuse for good unless the
  row is corrected by hand. Ratchet does not say that this is the reason.
- A clock that is moved forward during a run, or a failure recorded on a machine
  whose clock is behind, can hide an overlap, and the pass is then reused as the
  order of the rows allows.

Known limit: only the files before the first command and after the last one are
compared. A file that is changed and put back while the gate runs gives the same
two fingerprints, and the pass is recorded, although a command can have read the
changed file. A longer gate leaves a longer time for this.

When one command fails a close, Ratchet still records the passes of the others,
so the next attempt runs only the commands that failed or did not run.
`ratchet gate` never uses an earlier pass. A gate that reuses a pass for each of
its commands runs none of them and needs no slot (GATE-10).

**Reason.** Taking a fingerprint at each end of the run detects an edit made
while the gate was running. Without that, the run would count as a pass for a
tree the gate never saw. The pass covers every repository in the gate, not only
the command's own, because a command reads files outside its own directory. For
example, when two tools share one Go module, one tool's tests compile the other.

An older pass can be used because two steps can share a command and run the
rest of their gates in other repositories, so the latest pass can lack a
repository that an older one has.

The times are compared because two gates can run the same command at once. A
failure that one records while the other is still running is above the row of
the other's pass, so the order of the rows says that the pass is the later
result, and the failure would be hidden from every later close. The close of the
gate that passed stands, since its own rows prove it (STA-14). Comparing whole
seconds is coarse because `at` is to the second.

A later failure voids every earlier pass of the same command, whatever the files
were. On the same files, the two results show that the command does not pass
reliably. On different files, the cost is one more run.

Known limit: anything that can write the plan file can forge a pass row, because
a fingerprint takes one `git write-tree` to compute, and a close would accept a
hand-written row that has the current fingerprint and an `exit` of 0. A run
never reuses a pass that another process appended during one of its attempts
(RUN-15). An agent in a session could still forge a row. That is accepted for
the same reason as the ack channel's limit
([overview.md](overview.md#the-ack-channel)): forged acks were seen only with
self-hosted models, and Ratchet's loop gives those no tool that writes the plan.

**Acceptance.**
- A pass, then no change, then a close: nothing runs.
- A pass, then an edit to a tracked file in one of the gate's repositories,
  then a close: every command runs again.
- A pass, then a new untracked file: every command runs again.
- A pass, then a change to an ignored file: nothing runs. This is the known
  limit in GATE-8.
- A pass during which a file was edited is not reused.
- A close where the second of three commands fails, each in its own directory,
  then a fix, then a close: only the second runs, unless the fix changed a
  fingerprint, in which case all three run.
- A pass, then a failure of the same command with no file changed, then a close:
  the command runs.
- Two steps share a gate command, and the second needs an ack. After the first
  closes and nothing changes, `ratchet done` on the second runs nothing, appends
  a `checked` row naming the first step's pass, and leaves it waiting for acks.
- Two closed steps share a gate command, and their gates run in different
  repositories. A recheck with nothing changed runs no command.
- A failure of a command is recorded while a gate that runs it is under way, and
  that gate passes. The next close runs the command.

**Rejected.**
- **Copying a reused pass into a new `gate` row for the step.** The record would
  hold rows for commands that did not run, and a step with no gate command would
  still have nothing to show that it was said to be done.
- **Reusing passes for as long as a commit is unchanged.** A commit does not
  include uncommitted work, so a pass would remain valid after edits that should
  void it, and agents would commit only to satisfy a gate.
- **Allowing reuse only for passes recorded in the same workspace.** The record
  travels with the plan, so a pass from another checkout is visible, and
  matching fingerprints mean the files are the same. The environment can still
  differ, such as installed dependencies or tool versions, but the fingerprint
  does not detect that within one workspace either. Limiting reuse to one
  workspace would need an identity for each workspace, and would reduce the
  environment gap without closing it.

### GATE-8. A fingerprint is the git tree of a repository's files as they are on disk

**Requirement.** A repository's fingerprint is the git tree ID of its working
files, tracked and untracked, leaving out ignored files, Ratchet's own temporary
files ([concurrency.md](concurrency.md), CON-7), and the plan the gate belongs
to, when the repository contains it. Ratchet computes it by copying the
repository's index to a temporary file, adding every file to that copy, and
writing a tree from it. The real index, the history and the working files are
unchanged. Ratchet cannot take a fingerprint when a submodule contains changes
of its own, so it never reuses a pass of a gate that runs in that repository.
The same holds for any repository inside the work tree, and one with no changes
of its own counts by the commit it has checked out. There is also no fingerprint
outside git, before the first commit, while the index has unmerged paths, or
when a file of the index cannot be reached, such as one in a folder without the
search permission, because git would keep its old content.

A submodule that is not checked out, with an empty folder or none, is left out of
the tree, so the fingerprint differs from the one with it checked out, and a pass
can be reused in either state. The tree of a submodule cannot show that one of
its own submodules is not checked out, so that counts as a change of the outer
one, and there is no fingerprint.

A file that is on disk counts, though the index says to pass over it: in the
copy, Ratchet replaces an entry marked assume-unchanged or skip-worktree with one
that holds no file times or size, so that git reads the file. Clearing the mark
alone is not enough, because git compares times in whole seconds and does not
protect a marked entry that was edited in the second it was added. A file that is
not on disk and has the second mark stays as the index has it, as in a sparse
checkout.

A submodule's files are read the same way, and its changes are found by
comparing that tree with the commit it has checked out. A submodule's index is
not written either. Adding the files makes git run a status inside each
submodule, so every command of a fingerprint leaves the optional locks alone.

The settings that hide an edit or change what is written are overridden while
the fingerprint is taken: the file system monitor, the untracked cache, the
split index, `core.safecrlf`, `core.ignoreStat`, `core.trustctime`,
`core.checkStat`, `core.fileMode` and `core.symlinks`. The last two are set to
true, so that a change of mode and a file that replaced a link are seen. No hook
runs. The ignore rules of the repository and of the user's `core.excludesFile`,
and the attributes, filters and line-ending conversion, apply, because they say
what its files are.

**Reason.** Untracked files count because a new test file that is not yet
tracked must void a pass. Ignored files do not, because most of them are caches
or the output of a build, and each build would then void every pass. Copying the
index means git does not hash again the files it already knows are unchanged. A
submodule appears in its parent's tree as a commit ID, which does not change
when files inside it do, so the tree cannot show those changes. The plan is left
out because Ratchet writes each pass into it, and with the plan in a code
repository, that write would void the pass it records. A write to another plan
in the same repository still voids it, and the gate runs again.

An unmerged path has no one content, and adding the file would put the conflict
markers in the tree as if they were its content.

Measured on 10,000 files of 4.7 KB on a memory file system, a fingerprint takes
39 ms when the index is current, the first time and the second. It takes 215 ms
when the recorded time of every file is out of date, and 75 ms with 1,000 more
files untracked. Ratchet never writes the real index, so it pays those again
each time, until a git command of the user's refreshes the index.

The cost: the fingerprint does not detect a change to an ignored file that a
command reads (such as an environment file or a generated bundle), to a file in a
repository that no command of the gate runs in, to the environment, or to tool
versions. It is a tree of files, so it also leaves out `HEAD`, the index, the
history and empty directories: a command such as one that checks that
`git status --porcelain` prints nothing is reused after a commit or a `git add`.
After such a change, run `ratchet gate` again.

**Acceptance.**
- Fingerprinting leaves `git status`, the index file's bytes and `HEAD`
  unchanged.
- Editing a tracked file, adding an untracked one, and deleting a tracked one
  each change the fingerprint. Editing an ignored file does not.
- A repository with a modified submodule reports that its fingerprint cannot
  be taken.
- A repository with an unmerged index reports that its fingerprint cannot be
  taken, and the index is unchanged.
- Editing a file that is marked assume-unchanged or skip-worktree changes the
  fingerprint.
- Fingerprinting leaves a submodule's index file's bytes unchanged.
- A submodule that is not checked out gives another fingerprint than the same
  one checked out, and one inside another submodule gives none.

### GATE-9. Output marks every reused pass

**Requirement.** Every view of a command's result marks a reused pass as reused
and gives the time of the original run. The close row contains the fingerprint
it relied on and which passes it reused (STA-2).

**Reason.** A user reading "passed" assumes the command just ran. The time of
the original run lets a reader who doubts the pass decide to run the gate again.

**Acceptance.** A close that reuses a pass prints the command, `reused`, and
the run's time. The JSON result carries the same.

## Sharing the machine

### GATE-10. A machine-wide limit sets how many gates run at once

**Requirement.** A gate takes a slot before it starts any command and releases
it when the last one ends. All Ratchet processes on the machine share the same
slots. A gate uses one slot however many directories it runs in.
`RATCHET_GATE_SLOTS` sets the number of slots, 2 by default, and `0` removes the
limit. Any value other than zero or a positive integer fails the gate. A slot is
a lock file held with `flock`, so the kernel releases it when its holder exits.

The slots live in the machine state folder (CON-8). When that folder cannot be
created, or neither `$XDG_STATE_HOME` nor a home directory is set, a gate with
a limit above 0 fails before running any command, with the code `io`, naming
the folder it tried and saying that `XDG_STATE_HOME` set to a writable folder
fixes it. A gate never runs without its slot because the folder is missing.

A gate that runs inside another gate's command takes no slot. Ratchet sets
`RATCHET_GATE_SLOT` to the slot's number, from 1, in each command's environment,
or leaves it unset when the limit is 0, and a gate that finds the variable set
takes none.

**Reason.** The limit keeps the machine below the load at which tests fail for
reasons unrelated to the change. When three agents built at the same time on a
machine with 16 cores, the load average rose to 22 and later 44. At 44, a full
test suite had 6 failures in tests that passed when run alone. The default, 2,
is not measured. It assumes that 16 cores can run two suites and leave capacity
for agents. A limit of 1 would make every other gate wait for the slowest one.

`flock` is used because the kernel releases the lock however the holder dies. A
nested gate skips the slot because otherwise two outer gates could take both
slots and then wait forever for their nested gates. The limit is an environment
variable so that every process started under the one that set it inherits the
same limit.

**Acceptance.**
- With the limit at 1, a second gate waits until the first releases, then
  runs.
- A slot held by a process that was killed is free.
- A gate run from inside a gate command takes no slot and does not wait.
- `RATCHET_GATE_SLOTS=two` fails the gate, naming the value.
- Every test sets the limit to 0 or uses its own slot folder, so the test
  suite never takes the machine's real slots.
- With `HOME` and `XDG_STATE_HOME` unset and the limit at 2, a gate fails
  naming the folder. With the limit at 0, it runs.

**Rejected.**
- **A separate limit for each project.** Gates from different projects compete
  for the same cores.
- **Capping each test runner's parallelism.** It reduces the load of one suite
  but not the number of suites, and it makes a gate slower when nothing else is
  running.

### GATE-11. A gate waiting for a slot says so, and says who holds the slots

**Requirement.** A gate that has to wait prints that it is waiting, how many
slots are in use, and for each holder its workspace's `name` (DIS-4) and how
long it has held the slot. It prints again when the holders change, and once
more when it gets a slot. A gate that gets a slot at once prints nothing about
slots. Each holder writes its process ID, start time, directory and workspace
name into its slot file, and clears it on release. A locked slot whose file is
still empty, because its holder has just taken it, is shown as a holder that is
starting.

**Reason.** Without a message, a gate waiting for a slot looks like a hung
command, so an agent kills it or a user looks for a bug.

**Acceptance.**
- A waiting gate's output names the holder's workspace and its time held.
- A gate that finds a free slot prints no slot message.
- A holder that was killed is never named, because Ratchet ignores a slot that
  is not locked.

## Slow proofs

### GATE-12. A slow step is proved by a proof file, which a gate checks

**Requirement.** Ratchet provides two commands:
- `ratchet prove <file> --paths <paths> -- <command>` runs the command and, only
  if it exits 0, writes a proof file holding a hash of each file under the given
  paths and the time, creating its folder if needed.
- `ratchet verify-proof <file> --paths <paths>` exits 0 only if the proof file
  exists and its hashes match those paths now.

A step whose proof is too slow to run on every close, needs hardware the gate
cannot reach, or changes something real, runs its work through `ratchet prove`,
and its gate is the matching `ratchet verify-proof`. The proof file lives in a
`proofs` folder beside the plan, in the plan home, and is committed with it.

Ratchet sets `RATCHET_PROOFS` to the absolute path of that folder in the
environment of every gate command and of a Claude Code executor. The gate names
the file through it, as in `ratchet verify-proof "$RATCHET_PROOFS/router.json"
--paths config/`.

A proof file is one JSON object with `version` (1), `at`, `command`, `paths` as
given, and `files`, a map from each file to the SHA-256 of its content. The
files are those that `git ls-files --cached --others
--exclude-per-directory=.gitignore` lists under the given paths, so files a
`.gitignore` ignores are left out. The user's own ignore file is not read,
because a local run's container does not have it. `--paths` takes one path and
may be given more than once, and the order does not matter. Paths are relative
to the directory the command runs in, and both commands are run from the same
one. `verify-proof` lists the files again and fails when a file was added,
changed or removed, naming each, or when `--paths` differs from the file's
`paths`. Both commands refuse a directory outside a git repository, and paths
that contain the proof file itself, since writing the proof would then void it.

A local executor cannot write a proof file, because its container mounts the
folder read-only (RUN-11). A step that needs `ratchet prove` is worked in a
session or by a Claude Code executor, and leaves out `files` so that a local run
pauses at it (LOC-1).

**Reason.** Before proof files, such a step could only have an ack, which
stopped the work for a user with nothing to verify. A proof file proves the
step, where an ack would only claim it. The check is written into the plan with
the step, before the work exists, so it fails until the work has run, and that
makes it a gate. It fails again when the files the work exercised change. In the
measured case the check took 6 ms.

The gate needs the variable because it runs in a code repository, and the plan
home can be anywhere (DIS-1). The proof file holds one hash for each file so
that a failure can name what changed.

The proof covers only the given paths, so a change anywhere else does not force
an approved slow step to run again. Ratchet provides both commands so that plans
do not each contain their own hashing code, which an earlier version documented
as a shell snippet for every plan to copy.

**Acceptance.**
- `ratchet prove` around a command that exits 1 writes no proof file.
- A proof, then no change, then `verify-proof`: exit 0.
- A proof, then an edit inside the paths: `verify-proof` fails, naming the
  paths that changed.
- A proof, then a new file inside the paths: `verify-proof` fails, naming it.
- A gate using `$RATCHET_PROOFS` passes from two checkouts whose plan homes are
  in different places.
- A proof, then an edit outside the paths: `verify-proof` still passes.
- A proof file with a hash changed by hand fails the check.

**Rejected.** Tying the proof to a commit. The work is often uncommitted when it
is proved, and an agent would commit only to make the gate pass.

## Gates that cannot fail

### GATE-13. A sweep reverts each step's change and checks that a gate notices

**Requirement.** `ratchet plan verify <plan> --sweep` runs the check of GATE-14
and then the sweep. The sweep checks, for each closed step, that at least one of
its gate commands fails when the step's change is undone. A step with no gate
command, or whose files do not differ between its start and its latest close,
has nothing to sweep and is reported as such. A close records only the
repositories its gate runs in, so the report also names each other repository of
the plan, whose files were not compared. For each other step it:
1. makes a scratch worktree of each repository the step's gate runs in, at the
   current files, and runs the repository's `setup` commands from its
   `ratchet.json` there (GATE-15)
2. runs the gate unchanged, and reports any command that fails there as
   unsweepable
3. finds the files that differ between the step's starting fingerprints and
   the `trees` of its latest close, restores them to their starting state, and
   runs the gate again
4. reports the step as covered when at least one command that passed unchanged
   now fails with an exit other than 126 or 127, and as uncovered otherwise. A
   step none of whose commands passed unchanged is reported as unsweepable.

A gate command that passes both before and after the revert is reported by name,
as a check that missed the revert. The sweep stops after `--budget <minutes>`,
30 by default, and reports which steps it did not reach. The default is a
judgment, not a measurement. It never touches the real working files.

A step's starting fingerprints are the `trees` of its `start` row (STA-2). A
step with no `start` row, or with `null` for a repository the sweep needs, is
reported as unsweepable, with the reason. A step whose starting tree git no
longer has, because nothing referenced it and git pruned it, is reported as
unsweepable.

**Reason.** A gate that passes whether or not the work is done reports a proof
that did not happen. Undoing the step's change tests whether the gate would have
detected that the step was not done. It is the one mutation that works the same
for every language and framework. It shows that a gate is sensitive, never that
it is sufficient.

The unchanged run comes first because a scratch worktree lacks whatever the
repository ignores, such as installed dependencies. In one sweep without that
run, four of seven gates failed before anything was changed, three of them for a
missing dependency folder, and would have been counted as the strongest gates. A
command that fails with 127 detected nothing, so it never counts as noticing.

The sweep judges each step by whether any of its gates fails, because some
commands correctly pass before and after a revert, such as a check that a
guarded file is untouched. The defect is a step where no gate notices the
revert, because a worker could close it without doing any work.

One completed plan had 52 gates, and an early sweep found 18 of them passing
under every change it tried. Most of those traced to defects in the sweep: it
changed only the first file a step listed, and it never edited a guarded file in
place, which 9 of the gates existed to detect. Three gates were weaker than they
looked. One asked the package manager whether a dependency was installed, which
reads the dependency folder instead of the manifest, and still passed with the
dependency removed from the manifest. Another counted passing tests, so emptying
every assertion changed nothing it saw.



**Acceptance.**
- A step whose gate is `true` is reported uncovered, naming `true`.
- A step whose gate tests the code it added is reported covered.
- A gate that fails in the unchanged worktree is reported unsweepable, not
  covered.
- A gate that exits 127 after the revert does not make the step covered.
- After a sweep, `git status` and the fingerprint of each real repository are
  unchanged.
- A sweep with a budget too small for every step lists the steps not reached.

**Rejected.**
- **A library of generic mutations.** An earlier design had seven, such as a
  stray token or an emptied test body. Five of the seven assumed one package
  manager, and two named a file of one repository. A mutation that targets one
  gate's check is as specific to a project as that gate. A general mutation
  library per language is years of work that tools for that language already do.
- **Undoing one file at a time.** It needs a scratch worktree per file and
  multiplies the sweep's cost. Undoing the whole step asks the question
  directly.
- **The previous step's close as the starting point.** It can already include
  work started out of order, it may lack a repository this step's gate uses, and
  the first step has none.
- **The `ready` row as the starting point.** A plan can be marked ready long
  before it starts, so undoing to that point undoes other work too. Almost any
  gate then fails, and the step is reported covered.

Using the `start` row costs one fingerprint and one row per step.

### GATE-14. Before a run resumes, the gates of closed steps are checked again

**Requirement.** Before a run starts or resumes, Ratchet runs the gate of every
closed step in the plan, reusing passes that still hold. Each command that runs
is recorded with a `gate` row. A closed step whose gate now fails is then
reopened, with a row naming the failing command, and the run starts at the first
open step.

`ratchet plan verify <plan>` does the same check on request, appends no row and
reopens nothing. It lists each closed step with each of its gate commands, and
says for each one whether it ran, with its result, or reused a pass, with that
pass's time. A failure is reported with the command's output, and the command
exits 1.

**Reason.** A record says a step passed when it closed, not that it passes now.
A later step can break an earlier one, and a revert in a code repository leaves
the plan home unchanged, because the two are separate repositories
([overview.md](overview.md#where-plans-live)). Running the gates again detects
both. When nothing changed, every pass holds and nothing runs.

The verify command lists what it reused as well as what it ran, so that a reader
can distinguish a check that ran nothing from one that found nothing wrong. It
reopens nothing because a user or agent asking for a report may not want the
plan changed. The report names the step, so the caller can reopen it with one
command.

**Acceptance.**
- A plan with steps 1 to 3 closed, where step 4's work broke step 2's gate:
  resuming reopens step 2 and starts there.
- A run that stops before its first attempt, started again with nothing changed,
  runs no command for the closed steps.
- `ratchet plan verify` on the same plan reports step 2 failing, lists steps 1
  and 3 with each command as ran or reused, appends no row, and exits 1.

**Rejected.** Running every closed step's gate on every status read. A close in
one project needed between 42 and 61 seconds (GATE-6), and status is read far
more often than a run resumes.

## The repository file

### GATE-15. A code repository may commit a `ratchet.json` describing itself

**Requirement.** A code repository may hold a `ratchet.json` at its root,
committed with its code. It is the same file format as the workspace file
([discovery.md](discovery.md), DIS-4), with a `repository` object: `setup`, a
list of commands run in order from the repository's root, and `timeout`, the
default for gate commands in the repository (GATE-2). Ratchet reads the file
from the directory the workspace maps the repository to. It runs `setup` only
when it makes a worktree itself, as the sweep does (GATE-13), and in a local
run's setup container (RUN-11), which mounts the user's checkout. It never
runs `setup` on the host in a user's own checkout. The `repository` object
also holds `image` and `network` for a local run's container (RUN-11).

**Reason.** How to prepare a worktree and how long a suite needs are facts about
the code, the same in every workspace and plan that uses the repository.
Committed with the code, they change with the code that needs them. If they were
kept in each plan, plans for the same repository would drift apart.

`setup` contains commands because no standard file for this was found that works
across languages. A search found the same pattern in several forms: a
`script/setup` entry point, a task in a tool manager such as mise, or a dev
container's post-create command. A repository that already has an entry point
calls it from `setup`, such as `["script/setup"]` or `["mise run bootstrap"]`.

**Acceptance.**
- A sweep of a repository whose `ratchet.json` has
  `"repository": {"setup": ["npm ci"]}` runs
  `npm ci` in the scratch worktree before the unchanged gate run.
- A repository with no `ratchet.json` is swept with no setup, and gates that
  fail unchanged are reported unsweepable.
- `{"version": 1, "repository": {"setup": "npm ci"}}`, a string where a list
  belongs, is
  refused naming the key.
- No Ratchet command runs `setup` in a mapped directory on the host. A local run
  runs it there inside its container (RUN-11).

**Rejected.**
- **Setup in each workspace's own file.** Every workspace using the repository
  would repeat it, and Boss, which makes a workspace per task, would need it in
  each.
- **Reading a dev container's post-create command.** Those commands run inside
  the container they configure, so running them on the host could install into
  the wrong place.
- **A second file name for the repository's settings.** See DIS-4 in
  [discovery.md](discovery.md).

### GATE-16. Log files are named so another tool can find them, and Ratchet prunes only its own

**Requirement.** When the workspace sets `logs` (DIS-4), each gate run writes
one file, `gates/<plan ID>/<time>-<step ID>-<4 hex>.log`, under that folder.
The time is UTC, written `20261224T153012Z`, and the hex digits are random, so
two gates started in the same second do not collide. Each run of an executor
writes `runs/<plan ID>/<time>-<4 hex>.jsonl` (RUN-13).

A gate run in which every command reuses a pass runs nothing and writes no log.
In a log of a run that reuses only some, the first line still names every
command, and the last gives the reused ones the outcome `reused`. The last line
is written when the commands end, before the second fingerprint, so a command
that failed only because files changed (GATE-2) is `passed` there.

A gate log opens with one JSON line holding the plan's ID and path, the step's
ID and title, the commands in order with their repositories and directories,
`by` and `via` (STA-3), the process ID and the start time. Each line of output
follows as it arrives, written `<seconds since start> <command> <tag>
<text>`, where the command is its number in the opening line's list, 0 for
Ratchet's own narration, and the tag is `out`, `err` or `ratchet` (GATE-4).
The number tells apart the lines of commands that run side by side. The log
closes with one JSON line holding each command's outcome, as AGC-13 gives a
gate run.

While the gate runs, its process keeps an exclusive `flock` on that log file. A
reader that finds no closing line tries a shared lock without waiting. If it
gets the lock, the gate was interrupted, by a kill or a machine that stopped,
and a listing and the detail view never call it failed. If it does not, the gate
is still running.

A gate that ended and could not write its closing line, as on a full disk, also
reads as interrupted, because the file cannot show the difference. Its result
and its output say that the log is incomplete. A panic in a caller that is
reading the gate's output, while commands still run, leaves no closing line
either.

The log and the folders Ratchet makes for it can be read by the user only
(modes 0600 and 0700), because a command can print secrets. A link to the logs
folder is followed. Below it, `gates` and each plan's folder must be folders: a
link there makes the log fail, and pruning does not go through it. The logs
folder has to be readable by the user: one that can only be written and
searched, mode 0300, gets no log, and the gate reports it. When the gate ends
and the log's path no longer leads to the file it wrote, as after `rm -rf`, the
result has no path and says that the log is incomplete.

Lines are written as they arrive and are not buffered past the end of a line,
so another tool can follow the file while the gate runs.

Each command's output in the log is capped at 8 MiB. Past that, Ratchet keeps
that command's last 2 MiB in memory, and when the command ends writes a line
saying how many lines it dropped, then those last lines. The end is kept
because that is where a test runner prints its summary. The cost: past the
cap, a follower sees nothing more of that command until it ends, and a gate
killed past the cap loses the lines held in memory.

A failure to write a gate log changes nothing about the gate. The gate runs to
its end, its result stands, and the output and the result in JSON note that
the log is incomplete, naming the error.

At the start of each gate run and each run, Ratchet removes files under `gates/`
and `runs/` whose names give a time older than the workspace's `log_days`
setting, 30 by default. `0` keeps every file. It removes only files whose names
match the two patterns above, and never the newest run log for each plan path,
which a crashed, paused or stopped run resumes from (CON-9). A removal that
fails is noted on standard error and changes nothing else. A log whose gate
holds its lock is not removed. A gate run whose log
has been removed has no `log` field in JSON.

**Reason.** A user who starts a gate in a terminal, and an agent or a second
tool watching the same plan, need to find the same file. A name built from the
plan and step, and a first line that says who started it, let a tool find and
follow the gate without asking the process that runs it. The closing line
distinguishes a gate that failed from one that never finished, which the output
alone does not.

A logs folder grows by one file per gate run, so Ratchet prunes it. Matching the
name keeps Ratchet from deleting a file a user put there. The age comes from the
name because a copy or a backup restore can change a file's modified time. A
logging failure, such as a full disk, says nothing about the code, so it never
fails a gate.

The 8 MiB, 2 MiB and 30 days are judgments.

**Acceptance.**
- A gate run writes a file whose name holds the plan's ID and the step's ID,
  whose first line names the caller, and whose last line holds each
  command's outcome.
- `tail -f` on the file while a command prints a line, sleeps and prints
  another shows the first line before the command exits.
- A gate killed with `SIGKILL` leaves a log with no closing line, and the
  detail view does not show the gate as failed. A gate still running is
  told apart from it by the lock.
- A command printing 20 MiB leaves a log under 11 MiB that ends with its last
  lines and says how many it dropped.
- Two commands running side by side write lines carrying their own numbers.
- With the logs folder read-only, a passing gate still passes, and its result
  says the log is incomplete.
- A log 31 days old is removed at the next gate run. A file named
    `notes.txt` in the same folder is not. The newest run log of a plan whose
  run crashed is kept however old it is.

