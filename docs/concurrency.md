# Concurrency

Several processes touch one plan at once as a matter of course: a user in an
editor, an agent marking todos, a run working a step, a gate that takes
minutes, and git. This document fixes how Ratchet writes a file so that none
of them loses another's change, how a run holds a plan, what a crash leaves
behind, and how two copies of a plan come back together.

The whole design assumes a local filesystem with working `flock` and an atomic
`rename` within one directory. A network filesystem is not supported (see the
end of this document).

## Writing a file

### CON-1. Every write is one locked, atomic read, change and replace

**Requirement.** Every file Ratchet changes, a plan or a workspace file, is
written in one sequence:
1. resolve the path through symbolic links, so a link stays a link and its
   target is what changes
2. lock the directory that holds the file with `flock`, exclusively, waiting
   at most 5 seconds before failing with the directory's path and the time
   waited in the error
3. read the file
4. make the change in memory
5. write the result to a new temporary file beside the original, with the
   original's permissions and, on Linux, its access list, and flush it to disk
6. rename the temporary file over the original, and flush the directory, so
   the rename itself survives a power loss
7. release the lock.

If the change fails at step 4, nothing is written and no temporary file is
left. Readers take no lock. A change that returns the bytes it read writes
nothing, so the file keeps its inode and its modification time. On Linux without
`/proc`, an existing file is refused before its change is made.

A write also keeps these rules:
- The path is resolved again once the lock is held. If it now leads to another
  folder, Ratchet locks that one instead, and every later operation goes
  through the locked folder, not through its path.
- Just before the rename, Ratchet checks that the path still leads to the same
  folder and name, and that the file has the bytes, mode, owner, group, number
  of hard links and access list that were read. If not, another program changed
  it without the lock, and Ratchet starts over from step 1. It does the same
  when the file is removed or replaced while the change is made. After 3 tries
  it gives up and writes nothing.
- The new file keeps the original's owner and group. Where Ratchet cannot give
  them to it, the write is refused.
- On Linux the new file also keeps the original's POSIX access list, the
  attribute `system.posix_acl_access`. A new file in a folder with a default
  list gets that list, and Ratchet removes it when the original has none. When
  the list cannot be read, set or removed, the write is refused. A file system
  that keeps no lists has none to copy. Ratchet reaches the attribute through
  `/proc/self/fd`, so without `/proc` every write of an existing file is
  refused, one that would change nothing too, and the error names `/proc`.
- A write that would change the file is refused when the file is not a regular
  file, is marked read-only, cannot be opened for writing, or has more than one
  hard link. So is one whose change returns no content, for a file that has
  some or for one to be created, because no plan is empty.
- A symbolic link that leads to no file counts as a missing file. No write
  creates its target (CON-5).
- A wait for the lock ends at a cancel as well as at the limit, and a write
  canceled before its rename writes nothing.
- If the folder cannot be flushed after the rename, the write fails and says
  that the file was changed and that a power loss may undo the change.

**Reason.** Without the lock, two processes can each read the file, change a
different line, and write the file back, and the second write erases the first.
In one measured case, 40 processes started at once, and each marked its own todo
in a plan of 40 todos. 35 of them reported success, but the file had only 30
marks afterwards. The other 5 failed with "not found", because they had read the
file while another process was halfway through writing it. Five further runs
kept between 32 and 34 of the 40.

The rename protects readers. Within one directory it replaces the name in one
step, so a reader opens either the whole old version or the whole new one.
Readers therefore need no lock, and an editor or git, which take no lock, never
see a plan half written.

The temporary file has a name that no other writer uses (CON-7). In one tool,
the only atomic write used the file's name plus a fixed suffix, so two writers
at once shared one temporary file.

A wait tries the lock every 5 ms. Every waiter wakes at each try, so a shorter
interval takes the CPU from the writer that holds the lock: at 1 ms, each of 40
writers on 4 loaded CPUs tried 2,400 to 3,100 times, and each held the lock for
up to 1.6 times as long as at 10 ms. An interval that grows to 10 ms left the
lock idle between writers on a quiet machine, and the longest of 40 writes took
380 ms instead of 200. At 5 ms it took what it did at 1 ms. No interval makes
the wait fair. `flock` keeps no queue, and a writer that releases the lock can
take it again before any waiter's next try: with 8 writers in a loop and each
change taking 10 ms, 17 or 18 of 2,720 writes reached the limit at 1 ms, at 5 ms
and with the growing interval.

The lock covers only file reads, the change and the write, which take
milliseconds: 26 ms for a mark on a plan of 118 KB, with 500 todos and
1,000 rows. 40 processes that each marked a todo of such a plan at once took up
to 1.9 seconds each, measured with Go 1.26.8 on a Ryzen 7 PRO 8845HS and tmpfs,
where a flush costs almost nothing. On an encrypted btrfs volume, 40 processes
on a plan of 50 KB with 500 todos and no rows took up to 0.42 seconds each, and
up to 0.36 seconds on tmpfs in the same runs, so the flushes added little there.
A slower disk was not measured.

The 5-second wait is reached when something is wrong, such as a process stopped
while it held the lock, by steady heavy writing to one folder, or by one burst
of many writers on a loaded machine. With the race detector, on 4 CPUs at a load
of 49, 16 to 28 of 40 writers started at once reached it.

The rename needs only a writable folder. Without the refusals above, it would
replace a file that its owner marked read-only, leave the other names of a hard
link with the old content, and give another user's file to the writer. A lock
does not stop a program that never takes one, so the check before the rename
catches its save, or its removal of the file, up to the last moment that
Ratchet can look.

**Acceptance.**
- 40 separate processes, each starting its own todo in one plan, all
  succeed, and all 40 marks are in the file. The test starts real processes,
  since threads in one process cannot show one process reading another's
  half-written file.
- A reader parsing the plan in a loop during those writes finds every todo on
  every read.
- A write through a symbolic link changes the target and leaves the link.
- A plan with mode 0600 keeps mode 0600 after a write.
- A change that fails leaves the file's bytes unchanged and no temporary file.
- A file marked read-only, or with several hard links, is refused and left as
  it is.
- A file that another program changed during the write is read again, and that
  change is kept.
- On Linux, a write leaves a file's access list as it was, and adds none to a
  file without one in a folder with a default list.

**Rejected.**
- **Writing in place.** A reader that opens the file during the write sees part
  of it.
- **Refusing as soon as another program has changed the file.** The change is a
  function of the file's bytes, so making it again from the new bytes keeps
  both changes. A file that changes on every try is refused.

### CON-2. Ratchet locks the directory, not the file

**Requirement.** The lock in CON-1 is a `flock` on an open descriptor of the
directory holding the file. No lock file is created.

**Reason.** The rename in CON-1 gives the plan a new inode, but a lock on the
file would stay on the old one. A process that opens the file after the rename
would lock the new inode and run at the same time as the first. The directory's
inode does not change, and it is the same whether the directory is reached
through a scope, a symbolic link or a relative path.

A `flock` belongs to the open descriptor, and each write opens its own, so two
threads of one process exclude each other as separate processes do. The kernel
releases the lock when the process ends for any reason.

The cost is that writes to plans in the same folder wait for each other. Each
write holds the lock for milliseconds, so the wait is not noticeable.

**Acceptance.**
- A process holding a write lock on a plan delays a write to a second plan in
  the same folder, and not one in another folder.
- A process killed while holding the lock does not delay the next write.

**Rejected.**
- **A lock on the plan file.** The lock would stay on the inode that the rename
  replaces.
- **A lock file next to every plan.** Every plan folder would contain files for
  the user to ignore, and a lock on the directory needs no file.
- **A lock on the plan home.** Two scopes can reach the same file through
  different roots, so a lock on one root would not exclude the other.

### CON-3. A write finds its target again under the lock

**Requirement.** Inside the lock, Ratchet parses the file it has just read and
finds each target again by ID in that parse, not by the line it was at when
the command started:
- a checkbox change finds the todo by its ID (ID-3), checks that the change it
  is making is still allowed (AGC-2), and changes the mark at the todo's
  current line
- appended rows go at the current end of the record, after any rows written
  since the command started, or start the record if there is none
- a front matter change finds the key's current line.

A change of a target is refused, with nothing written, when the target's ID is
no longer in the plan (`id-changed`), or when the change is no longer allowed,
such as starting a todo another process has finished. A change that is no longer
allowed has the code of the rule that refuses it, such as `todo-finished`,
`step-closed` or `parked` (AGC-10). The error names the ID and the reason.

A write is also refused when the file is no longer a plan (`not-a-plan`) or
cannot be read as one (`unreadable-plan`, which covers an ID that now names two
items, ID-7), when the file holds another plan than the one the command found
at its path (`id-changed`), when another file of the scope has the plan's ID
(`duplicate-plan-id`, ID-2), and when the change cannot be made to its lines or
the file cannot be written (`io`). An `io` refusal of a file that was replaced,
and whose folder then could not be flushed, says that the file was changed.

A command that changes todos, or that appends a row, also lists the scope again
inside the lock, so a copy or a rename of a plan since the command started
counts (ID-2, ORD-9). With 300 plans, 1.2 MB of them, the whole list command
was measured at 0.25 seconds and a `done` at 0.46, so each listing holds the
lock for about 0.2 seconds, and a write waits 5 seconds for it.

One lock covers a folder, so this limits how many commands can write its plans
at one time. With those 300 plans, 20 `done` commands started at once on
different plans all succeeded, and of 40, 4 failed with "another process still
holds the lock". A command that fails this way writes nothing and can be run
again.

**Reason.** Ratchet changes lines by number (FMT-12), and a line number is
correct only for the text it came from. If a user adds a line above a todo while
a command runs, every line below it moves, and a write by the old number would
change the wrong line. Finding the target again in the text that is about to be
replaced gives the current number. The change is made only at the mark the
parser found, because a check that only looked for a `[` on the line would
accept a line whose first bracket opens a link.

**Acceptance.**
- A todo whose line moved down by one after the command read the plan is
  changed at its new line, and the line it used to be on is unchanged.
- A close whose gate ran while a user appended an ack row writes its rows
  after the ack.
- A todo deleted while a command ran is refused, naming its ID.
- A line `see [the guide](url) first` is never changed as a checkbox.

**Rejected.**
- **Refusing on any change to the file.** This would be simpler, but wrong for a
  close. A gate can run for minutes. If a user's ack or another todo's mark
  written in that time made the close fail, the whole gate would have to run
  again.
- **Searching for the todo's text near its old line.** The ID already identifies
  the todo. A search by nearness is a guess, and this is the one place where a
  guess can damage the user's file.

### CON-4. One command's changes to one plan are one write

**Requirement.** Everything one command changes in one plan goes in a single
write under CON-1: every todo mark from a command given several IDs (AGC-2), and
for a close, the gate rows, the todo marks, and the `close` or `checked` row
together. A command that changes several plans makes one write per plan.

**Reason.** A reader between two writes sees half a change. When one tool closed
a step in two writes, a reader could find the close without the status it
implied, and a failure between the writes left the plan that way.

The changes of one command are found in one parse of the file and checked by one
parse of the result, because both happen under the lock. Measured with Go 1.26.8
on a Ryzen 7 PRO 8845HS, 600 marks in a plan of 54 KB with 600 todos held it for
4.8 s with a parse and a check of their own for each, which is about the whole
of another command's wait, and for 10 ms with one of each.

**Acceptance.**
- A close is one rename of the plan file, counted by a test hook.
- `ratchet done` given three IDs in one plan writes once.

**Rejected.** Validating everything first and then writing step by step: the
writes are still separate, so a failure partway, however unlikely, leaves part
of the change.

### CON-5. A write never creates a file that is missing

**Requirement.** A command that changes a plan or a workspace file, and finds
it missing at step 3 of CON-1, fails, and the error names the path. Only the
commands made to create a file do: `ratchet plan init` (ID-1), `ratchet
workspace init`, and `ratchet workspace commits --global` and `ratchet
workspace approval --global`, which create the user's file (DIS-7).

**Reason.** The user, or git checking out another branch, can delete, rename or
move a plan while a command works on it. A write that created the missing file
would make a new plan of one checkbox or one row, and the user would find a
stray file with no sign of where it came from.

**Acceptance.** A plan deleted between a command's first read and its write
gives an error naming the path, and no file exists at that path afterwards.

## Gates and the lock

### CON-6. Gates run outside the lock, and a close refuses a gate edited during its run

**Requirement.** No gate command runs while Ratchet holds a write lock. A close
resolves the step's gate (GATE-1), runs it without the lock, then writes under
CON-1. Inside the lock it resolves the gate again from the fresh parse, and
compares the step's todos with the parse taken when the gate started. If the
commands or the acks differ from those it ran against, or a todo of the step was
added or had its mark changed, or the step was reopened, while the gate ran, no
`close` or `checked` row is written, nor the `ack` row when an ack asked for the
close, and the command exits 1 with "the plan changed while the gate ran; run
the close again". An ack is also refused this way when another process wrote a
`gate` row of the step that records a failure after the command read the plan,
since the ack was given for the work as it was before. The todos `ratchet done` finishes (AGC-3, step 2) are marked
in this same write, and only those that were in progress when the gate started
and still are. A todo that was added, or reset and started again, while the gate
ran stays in progress, since no one has said that its work is done. The
todo changes and the gate rows are still written, as for a failed gate (AGC-3),
since those commands did run and their results are true.

The marks alone are compared. A todo that was in progress, reset and started
again while the gate ran reads as it did, and neither command writes a row for
it, so it is finished as one that was never touched. Recording each reset and
start would add rows to every plan for a case that needs both commands within
one gate run.

Nothing is written when there is nothing to write to: the step was removed or
retitled, or the plan was replaced, moved or cannot be read. The close is
refused, and where commands of the gate ran, the output says that their results
are not in the plan's record, as for `ratchet gate` (GATE-6).

A plan found parked at the write refuses the close as `parked`, and no todo is
marked, since a park refuses every change of one (STA-7). The gate rows are
written. A step that another command closed while the gate ran gets no second
`close` row, and its todos are left as they are.

A close also applies GATE-7's rule again to each pass it reuses, with the rows
of the fresh parse. When the rule then names no pass for one of those commands,
as after another process recorded a failure of it, the close is refused in the
same way. When it names a later pass, the close relies on that one.

This holds for every close: in a session, and in a run. A close by
`ratchet done` in a session checks again for a run at that write (CON-8).

**Reason.** A gate can run for minutes. If the lock were held that long, every
todo change in the folder would wait for it.

Without the lock, the plan can change while the gate runs. If the step's gate
block was edited in that time, a close that trusted the gate it resolved before
the run would record a pass for commands the plan no longer contains. One tool
did exactly that.

The gate rows are kept because a later close can reuse a pass that still holds
(GATE-7). Keeping them claims nothing about the step, because a close row is
backed only by rows for the gate it ran (STA-14).

In a run, LOC-3 also compares the plan's contract hash, which covers changes to
`files` as well as gates.

**Acceptance.**
- A test whose gate command edits the step's gate block while it runs gets
  exit 1 and the message. The file keeps the edit, has the gate rows, and has
  no close row.
- A todo marked in the same folder while a gate runs is written at once.
- A test that resets one of the step's todos while its gate runs gets exit 1
  and the message, and no close row.
- A step with one todo in progress closes with one `ratchet done`, and the
  todo is marked done in the write that adds the close row.
- A close that reuses a pass, and whose other commands run while a failure of
  the reused command is recorded, exits 1 and writes no close row.
- A todo that is added and started, or a done one that is reset and started,
  while a step's gate runs is still in progress after the refused close.
- A failure of the step's gate that is recorded while the last ack's gate runs
  refuses that ack, and no `ack` row is written.

**Rejected.** Holding the lock while the gate runs, because every todo change in
the folder would wait for it.

## Crashes

### CON-7. A crash leaves one whole version of the file, and possibly a stray temporary file

**Requirement.** A temporary file is named `.<file name>.ratchet-<random>.tmp`,
in the directory of the file it replaces. `<random>` is 26 characters of `A` to
`Z` and `2` to `7`, and the pattern matches that form alone, so a user's file
such as `.notes.ratchet-ideas.tmp` is left alone. A file name too long for the
rest to fit in 255 bytes is cut in the temporary name. Before writing, under the lock,
Ratchet removes any regular file in that directory whose name matches the
pattern. One that cannot be removed, such as another user's file in a sticky
directory, does not stop the write. A file whose own name matches the pattern is
never written, because the next write would remove it.

**Reason.** A process that dies before step 6 of CON-1 leaves the original
unchanged and a temporary file beside it. Every writer holds the directory lock
while its temporary file exists. A process that holds the lock and finds a
matching file therefore knows that its writer died, so it can remove the file
safely without a record of who made it.

The name ends in `.tmp`, so it is not a Markdown file and no plan search finds
it (DIS-2, FMT-1). It begins with a dot, so most tools hide it. A fingerprint
(GATE-8) leaves out files that match the pattern, so a leftover file in a mapped
repository does not void a gate pass, and does not count as a change outside a
step's `files` (LOC-3).

**Acceptance.**
- A process killed between writing the temporary file and renaming it leaves
  the plan's bytes unchanged.
- The next write in that directory removes the leftover file.
- A leftover file in a mapped repository leaves its fingerprint unchanged.

**Rejected.** Removing leftover files whose creating process is no longer
running: the name would need the process ID, and a reused ID would keep a stray
file. The lock already shows that the writer is gone.

## Runs

### CON-8. A run holds a lock file in the machine state folder, named for the plan's path

**Requirement.** The machine state folder is `$XDG_STATE_HOME/ratchet`, or
`~/.local/state/ratchet` when that variable is unset. A run (RUN-2) locks
`runs/<key>.lock` in that folder with `flock`, exclusively and without waiting,
where the key is a SHA-256 hash of the plan file's path, with symbolic links
resolved. If the lock is taken, it tries again for up to one second, then is
refused with the holder's process ID, start time and path. It writes those
three into the file, holds the lock until it exits, and empties the file before
releasing it.

A command that needs to know whether a run holds the plan, to refuse an event or
to leave it out of a hint (RUN-2), takes a shared, non-blocking `flock` on the
same file. If it gets one, no run holds the plan, and a command that then writes
keeps the shared lock until its write is done, so no run starts in between. A
command that runs a gate releases the shared lock while the gate runs and takes
it again for the write. If a run has started by then, a close writes what it
writes when the plan changed while the gate ran (CON-6), so its gate rows and
todo changes are kept and its `close` or `checked` row is not, and it is refused
as `held-by-run`. `ratchet gate` writes its rows and leaves the ack and the
close out of its hint. A user's ack is allowed while a run holds the plan
(RUN-2), so a close that a user's ack asks for never checks for a run. An ack
from an agent or a tool is refused during a run, and its close checks as
`ratchet done` does. If the first try does not get the lock, it tries again
every 10 milliseconds for up to 100 milliseconds before deciding that a run
holds the plan. A lock can stay held for a moment after its holder released it,
while a child process it forked still has the descriptor open before its exec
closes it. The timings are judgments.

Every lock descriptor Ratchet opens is closed on exec, so no child process,
such as a gate command or an executor, inherits a lock.

Gate slots (GATE-10) are lock files in `slots/` in the same folder.

**Reason.** A run lasts hours, so its lock cannot be the directory lock of
CON-1, which every write in the folder takes. A lock file beside the plan would
be in the user's plan home. The state folder is where a Linux system keeps files
that a program needs between runs and the user does not edit. The only state a
command reads back from a lock file is the holder's details.

*One lock per file.* The key is the resolved path, so two names for one file
through symbolic links share one lock. Two copies of a plan, such as one in each
git worktree, are two files with two locks, so two runs can work them at once.
Each copy keeps its own record, and the copies are merged through git (CON-10).

*A shared lock for the check.* Two commands that check at the same time do not
mistake each other for a run. The short retry covers a run that starts while
such a command holds its shared lock.

*Closed on exec.* The kernel releases a `flock` only when every descriptor for
it is closed. A gate command or executor that inherited the descriptor would
keep the lock after the run died, and every later run would be refused.

**Acceptance.**
- A second run on a plan is refused, naming the first run's process ID.
- A second run on the same plan reached through a symbolic link is refused.
- After the first run is killed, a second run starts, even with a gate command
  the first run started still running.
- Two worktrees of one repository can each run their copy of the plan at once.
- Two agents' `plan append` commands checking the lock at the same moment are
  neither refused as if a run held the plan.

**Rejected.**
- **A key from the plan ID.** Every copy of a plan has the same ID (ID-1), so a
  run in one worktree would block a run in another.
- **The lock in the workspace's `logs` folder.** Two workspaces can have
  different logs folders and reach the same plan file.
- **Checking with the exclusive lock.** Two commands checking at once would each
  mistake the other's lock for a run.

### CON-9. A run that crashed resumes from the plan and its log

**Requirement.** A run keeps nothing in memory that it needs after a crash. Each
run log records the plan file's resolved path (RUN-13), and a run resumes from
the latest log for that path, so a copy of the plan in another worktree never
resumes from this one's log. The log is flushed to disk after each line that
resuming depends on: the step's baseline (LOC-3), each attempt's start and end,
and each commit line below. The line for an attempt's start holds the number of
rows in the record then, so after a crash every later pass that the run did not
log itself counts as appended by another process (RUN-15).

On `ratchet plan run`, before the run does any other work, it takes these steps.
Step 1 comes as soon as the run holds the lock (CON-8), before the other
refusals of RUN-1. Steps 1 and 5 apply only after a crash:
1. **Stop what the crashed run left running.** The log records, for each
   executor and gate, its process group, its start time and the ID in its
   environment that marks its descendants (ENG-17), and the name of the run's
   container (RUN-11). A group still alive whose start time matches is stopped,
   and so is every process that holds one of those IDs, on the systems where
   ENG-17 can find them. The container is removed. A group whose ID now belongs
   to a process started later is left alone.
2. **Finish a due commit** (below).
3. **Find the step.** The plan says which steps are closed, and the run starts
   at the first that is not (RUN-1). A cut-off last line in the log is ignored
   (RUN-13).
4. **Keep the baseline.** The baseline for the step is read from the log. An
   attempt that started and has no end line crashed, and its changes are not
   taken into the baseline as changes made outside an attempt (LOC-3).
5. **Start a new attempt.** The crashed attempt is not continued, and the step
   has its full number of attempts, as after any rerun (RUN-7).

With `commits` set to `agent` (RUN-12), a run writes a close, or the `checked`
row it pauses on (AGC-3), in this order:
1. a due line in the log naming, for each repository the commit covers, its
   `HEAD`, the paths the commit is to hold (RUN-12), and the repository's
   fingerprint (GATE-8)
2. the `close` or `checked` row, under CON-1
3. one commit per repository, each followed by a line naming the repository and
   its new commit.

After a crash or a failed commit, a due line can have repositories with no
commit line. For each one:
- if none of the named paths, the plan file aside, differs from the repository's
  `HEAD`, the work is already committed, and there is nothing to do
- if the due line's `close` or `checked` row was written, no later `reopen` row
  and no later failed `gate` row names the step, `HEAD` is the one in the due
  line, and each named path, the plan file aside, still has the content it had
  in the fingerprint, Ratchet commits exactly the named paths, with the message
  RUN-12 gives
- otherwise, or when `commits` is now `user`, Ratchet commits nothing there, and
  prints and logs the named paths that are not committed.

Unless a commit fails again, which stops the run (RUN-12), the run then writes a
line that settles the due line for that repository, and no later run looks at
it.

**Reason.** Laptops sleep and processes are killed. A run that kept its state in
memory would lose the work done since its last write, or resume with a wrong
view of it. The rest of this requirement comes from the crash cases below, and
none of it is measured.

*Processes left running.* A killed run's executor can outlive it. The run's lock
is gone (CON-8), so a new run can start while an old Claude Code process or gate
command still edits the files, and the new run's baseline would include those
edits. Ratchet therefore stops the old processes first. It matches them by start
time, so that it does not stop an unrelated process with a reused ID.

*Changes by a crashed attempt.* A crashed attempt has no end line, so nothing
records what it changed. If the baseline included its changes, a change outside
the step's `files` would be accepted, and a crash would become a way around
LOC-3. The cost is that a file the user changes between a crash and the resume
is also reported as a scope failure, and the feedback names it.

*A crash between the close and the commit.* The close and the commit are two
actions, and a crash can fall between them. Without the due line, a resumed run
would find the step closed and its work uncommitted. The next step's commit
would then include that work, so the step could no longer be undone on its own.
The due line lists the paths and their content, so a resumed commit contains
only the step's work and never an edit made after the crash. Ratchet checks the
paths against `HEAD` instead of trusting the log, which covers two cases: a
crash between a commit and its line, and a commit the user made by hand after a
hook refused Ratchet's (RUN-12). In both, the work is already in a commit, and
committing again would fail or make an empty commit.



**Acceptance.**
- A run killed after the close and before the commit, then started again,
  makes the commit with the step's title before the next step's first
  attempt, and the commit holds only the step's paths.
- A run killed after the commit and before its log line, then started again,
  makes no second commit.
- A run killed with a gate command still running, then started again, stops
  that command before taking a fingerprint.
- A run killed during an attempt, then started again, starts a new attempt at
  the same step, with its full number of attempts.
- A crashed attempt that changed a file outside `files` leads to a scope
  failure for that file on the next attempt.
- A run log whose last line is cut off resumes without error.

**Rejected.** Committing before the `close` or `checked` row is written: if a
crash then lost the row, the plan would show the step as working, and the next
run would work it again on top of its own commit.

## Copies of a plan

### CON-10. Two copies of a plan merge through git, and a record conflict is resolved by hand

**Requirement.** Ratchet does nothing to git's merge of a plan. When two copies
of a plan both appended rows, git reports a conflict in the record. The doc
text (AGC-17) says how to resolve it:
1. keep both sides' rows, the current side's first, each side's in its own
   order
2. delete the marker lines and nothing else, leaving the record's fence in
   place. A diff3 conflict also shows the common ancestor's lines, from the
   `|||||||` line to the `=======` line, and those go too
3. run `ratchet check` on the plan. If it reports a close that is not backed,
   both sides changed that step: check its work and close it again, which clears
   the finding (STA-14).

A record that still holds a conflict marker is unreadable (FMT-11), and the
error names the marker's line, says it is a merge conflict, and points to
these steps.

**Reason.** The record is append-only (STA-1). When two copies of a plan both
get rows, on two branches or two machines, both add lines just above the
record's closing fence, and git cannot tell which addition comes first. The
conflict is not a real disagreement, so the fix is mechanical: keep both sides.

How often this happens is not measured. A plan worked on one branch gets rows
only there, and its merge into the default branch adds them with no conflict. A
conflict needs the same plan to get rows on both sides between merges, such as
when a plan home is used from two machines without pulling.

The order of the two sides is a choice, and it matters because status follows
file order (STA-1). If both sides changed the same step, such as one reopening
it and one closing it, the merged status depends on the order kept.
`ratchet check` after the merge reports a close that the rows before it no
longer back (STA-14). Each side's rows stay in their own order, so a close still
follows the rows that back it.

The check does not catch every order. A merge can place one side's `reopen`
above the other side's `close`, and the step then reads closed, because the
close is backed by its own side's rows.

**Acceptance.**
- A record with conflict markers left in it is unreadable, and the error names
  the first marker's line and the steps above.
- A record resolved by the steps above passes `ratchet check`, when the two
  sides added rows for different steps.
- A step waits for two acks, and one side reopens it while the other gives the
  last ack and closes it. With the reopening side first, `ratchet check` reports
  the close as not backed, and passes once the step is closed again.
- `ratchet doc` holds the three steps.

**Rejected.**
- **A merge driver that joins the two records.** Git can call a program to merge
  a file type, and one that kept both sides' rows would remove the conflict. It
  would cost a new command, code for a case not seen often, and setup in every
  clone, because git takes merge drivers only from the user's configuration. It
  remains an option if resolving by hand becomes a burden.
- **git's built-in `union` merge.** It keeps both sides' lines for every
  conflict in the file. Two different edits to one prose line would both stay in
  the plan, and no conflict would show it.
- **The record in a separate file per plan.** The record is in the plan so that
  one file holds a plan's whole state ([overview.md](overview.md#the-record)). A
  separate file would conflict in the same way.

## What this leaves out

- **Editors.** The lock is advisory. Editors, an agent's file-editing tool and
  git ignore it, and the rename keeps them from reading a half-written file. A
  save that lands while Ratchet is writing is kept, because Ratchet reads the
  file again just before its rename (CON-1). One that lands between that read
  and the rename is lost, and nothing reports it. So is a save in place that is
  still being written when Ratchet reads: both reads can see the same partial
  file, and the rest of the save goes to the file that the rename replaced. An
  editor that saves a buffer loaded before Ratchet's write overwrites that
  write, and Ratchet cannot see it. In one tool with an editor built in, a save
  that came a few hundred milliseconds after an agent's change undid it, until
  saves carried a hash of what the editor had loaded. Ratchet has no editor. A
  tool that adds one should do the same.
- **Extended attributes.** The new file has the original's mode, owner, group
  and, on Linux, POSIX access list, and none of its other extended attributes,
  such as a user's tags.
- **Access lists on macOS.** A write does not copy the list of a file. A user or
  group that the list gave access loses it, one that the list denied is no
  longer denied, and the inheritable entries of the folder apply to the new
  file, which can grant access that the original did not.
- **Network filesystems.** `flock` on a network filesystem may not exclude
  processes on other machines, and on some it is a local lock only. Ratchet
  does not detect one. Working copies on two machines are merged through git
  (CON-10), not shared through one filesystem.
- **Systems with no `flock`.** The lock does nothing there, and the rename
  still keeps readers from torn files. Ratchet targets Linux and macOS, which
  both have it.
