# Open questions

Every open question about Ratchet is here and nowhere else, because a copy in
another document would not be updated when the question is answered. Each entry
says why the question matters, what the options are, and what would settle it.
When a question is answered, the answer goes into the document it belongs in and
the entry is deleted.

## The cost of Claude Code as an executor

**Why it matters.** When Claude Code works a step as an agent in a session, a
user watches and the session moves on when the step closes. When Ratchet
starts Claude Code headless as an executor, nobody watches, and Ratchet alone
decides when to run gates, retry, or stop. Whether the headless way costs more
or less than the same work in a supervised session, and whether the work's
quality changes, is not measured.

**What would settle it.** The same two plans run both ways, with tokens, wall
time, gate failures and review findings recorded for each.

## Whether a small model's note helps the next attempt

**Why it matters.** A local executor that nears the end of its context window
writes a note for the next attempt (RUN-10). The request takes time and context
in every long attempt. A wrong note could cost the next attempt more than having
none.

Whether the request disturbs the attempt itself is not known either. In three
tries with an 8-billion-parameter model, the reply after the note was 2,500
tokens of thinking, the limit of the test, with no tool call. Without the
request, the same conversation gave the same result three times, so the test
shows no difference.

One test with a second model, Muse Glimmer 1.5 at medium effort, showed no harm.
The step's cause of failure was one of 14 generator stages, and the first
attempt had found it. Each new attempt started from the unchanged files, and
every one passed:

| What the attempt got | Runs | Calls |
| --- | --- | --- |
| no note | 6 | 35 to 39 |
| the note that the model wrote | 6 | 15 to 19 |
| a note with a wrong cause | 1 | 31 |
| a note that claimed finished work | 1 | 22 |

With both wrong notes, the model read the files and found the cause. After it
wrote its own note, it went on with tool calls each time.

The test is small. The history of the first attempt was written by hand, and its
window was not close to full. Several runs were identical, so there are fewer
independent results than runs. It shows that a note can save repeated reading,
and not that a step closes that would otherwise fail.

**What would settle it.** Steps too large for one window, each worked with the
note and without it by the same model, counting attempts and closed steps.

## The size of `ratchet doc`

**Why it matters.** The skill prints all of `ratchet doc` when it loads (see
[agent-contract.md](agent-contract.md), AGC-17 and AGC-18). The text is limited
to 29,000 bytes, about 7,000 tokens by estimate, because Claude Code does not
show an agent much more than that. Every session that loads the skill pays that
cost, in money for a hosted model and in context for a local one.

**Options.**

1. The full text within the limit, with only the JSON shapes on another page, as
   now. Agents have been seen reading only the start of a long contract when
   told to run a command, which is why the skill prints all of it.
2. A shorter text holding what every session needs, the rules for a local model
   included, an index of `ratchet doc <topic>` pages, and a search across every
   page at once. It costs less per session. Whether agents would then miss rules
   they need is not known.

**What would settle it.** The same plans worked by agents given each form,
counting tokens, the rules in AGC-19 broken, and refused commands.

## Showing what changed in a plan since it was marked ready

**Why it matters.** A plan's text may be edited after it is marked ready, in
the parts that do not void approval (STA-9), and status shows only that it
changed. A user deciding whether to approve again wants the change itself.

**Options.**

1. A separate command that finds the commit that added the latest ready row
   and prints a diff of the plan file since then. Status never starts a
   process (STA-12), so it cannot be part of `ratchet list`.
2. Nothing in Ratchet. The user runs `git log` and `git diff` on the plan file.

**What would settle it.** A user asking for the diff often enough that typing
the git commands is a burden.

## A proof file written without running its command

**Why it matters.** A gate on a proof file checks the hashes in it (GATE-12). An
agent could write the file by hand with the right hashes and never run the slow
command, and the check would pass.

**Options.**

1. `ratchet prove` also appends a row holding the file's fingerprint, and
   `verify-proof` requires the row. That stops an agent taking the easy path,
   not one set on getting around it, the same limit the ack channel accepts
   (see [overview.md](overview.md#the-ack-channel)).
2. Leave it. A forged proof file is visible in review, since the file is
   committed with the work.

**What would settle it.** Whether an agent is seen writing a proof file by
hand.

## A hook that shows plan status when a session starts

**Why it matters.** An agent that does not know a plan is in progress may
start the same work again, or skip a step's gate. A Claude Code hook that runs
when a session starts can put the plan status in front of the agent before its
first turn. In one session, such a hook printed an overview and the whole
contract, 50.8 KB. The harness saved the output to a file and showed the agent
a preview of its first 2 KB. Whether agents then open the saved file is not
measured.

**Options.**

1. `ratchet install` also adds a session-start hook that prints only the
   overview of `ratchet list` for the session's scope.
2. A command that prints that overview, which the user adds to a hook by hand.
3. No hook. The skill already prints `ratchet doc` when it loads (AGC-18), and
   the doc gains a line telling the agent to run `ratchet list` before resuming
   work. Nothing tells the agent that today.

**What would settle it.** Sessions with the skill and no hook, checked for
whether the agent ran `ratchet list` before changing a plan or its code.

## A close that does not cover the step's gate

**Why it matters.** A close is checked against what it says it relied on
(STA-14). A row written by hand that names nothing, or one pass of a gate with
two commands, and no ack, is backed and closes the step. Status shows the step
as closed, and `ratchet check` has no finding.

**Options.**

1. `ratchet check` reports a closed step whose close does not cover the gate as
   the plan reads now. A step whose gate gained a command after it closed would
   be reported too, and STA-14 does not check a close against the plan as it is
   now.
2. No finding. `ratchet plan verify` and the check before the next run run the
   gate again (GATE-14).

**What would settle it.** Whether such a row is seen in a record.
