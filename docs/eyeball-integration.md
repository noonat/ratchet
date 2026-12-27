# Eyeball integration

Eyeball is where the user reviews an agent's work. This document names every
point where Ratchet and Eyeball meet: the review loop for a plan that the doc
text teaches, what a review asking for changes does to a closed step, and the
one check where Ratchet reads Eyeball itself, to confirm that a plan's
approval is real before an unattended run trusts it.

Ratchet works without Eyeball. Every point here is either guidance for the
agent or a setting a user turns on.

Eyeball's own commands and answers are defined by `eyeball doc`, which is
Eyeball's contract. Nothing here restates more of it than Ratchet relies on.

## The boundary

### EYE-1. Ratchet reads Eyeball through its command line, and writes nothing to it

**Requirement.** Ratchet calls two Eyeball commands, `eyeball show` and
`eyeball cat`, both with `--json`, and only in EYE-4. Both read and record
nothing. Ratchet never asks for, answers, replies to or abandons a review. The
agent does those, following the doc text (EYE-2). Ratchet imports no Eyeball
code (ENG-3) and reads no Eyeball file or socket. Ratchet's calls may start
Eyeball's daemon, as any Eyeball command does. Ratchet runs whichever
`eyeball` the `PATH` finds, with Eyeball's own environment variables passed
through, and accepts that whoever controls the environment controls which
Eyeball answers. The same user can already edit the plan.

Eyeball writes nothing into a plan, and Ratchet gives it no way to. An
approval in Eyeball becomes a state in Ratchet only through a row the agent or
the user appended before the review (EYE-2).

**Reason.** Eyeball is a general review tool. It records that the user approved
some given content, and the tool that owns the state decides what that approval
means. Ratchet owns plan state, so Ratchet has to connect an approval to a ready
plan.

Eyeball's documented contract is its command line with `--json`. Its internal
routes can change between versions without notice.

**Acceptance.** A test that replaces `eyeball` on the path with a script that
logs its arguments, then runs every Ratchet command, finds only `eyeball show`
and `eyeball cat` calls, and only from a run given `--review` (EYE-4).

**Rejected.** Ratchet opening the plan's review itself when a plan is marked
ready: Ratchet would then have to wait for a verdict, which can take hours and
is the agent's loop.

## Guidance for the agent

### EYE-2. The doc text gives the review loop for a plan

**Requirement.** The plan-writing part of `ratchet doc` (AGC-17, item 2) gives
this loop, under a heading that says it applies when the user reviews in
Eyeball:
1. Mark the plan ready: `ratchet plan append ready <plan>`.
2. Ask for the review with the plan file as the path:
   `eyeball request <plan file> -m "<what to look at>"`. Then
   `eyeball wait <id>`.
3. On approval, commit the plan when `commits` is `agent`, and leave it for the
   user when it is `user` (AGC-8). Then pass the review's ID to a run that needs
   it (EYE-4).
4. On a request for changes, append `ratchet plan append unready <plan> -m
   "<reason>"`, make the changes, mark the plan ready again, and request the
   next round: `eyeball request --review <id> -m "<what changed>"`.

The loop is in the doc text, not in hints. No hint names an Eyeball command.

**Reason.** The ready row is written before the review, and the approval
therefore covers it (see [overview.md](overview.md#where-plans-live)). An agent
can forget to write a row after the verdict, once the review is done.

Hints leave Eyeball out because Ratchet works without it. A hint naming a
command that is not installed would break AGC-7, which says that a printed
command runs as shown.

**Acceptance.**
- `ratchet doc` holds the four steps, found by a test that names a phrase from
  each.
- No hint printed by any command names `eyeball`, checked by the test of every
  hint (ENG-10).

**Rejected.** A hint after `plan append ready` that names `eyeball request`,
because Eyeball may not be installed.

### EYE-3. Changes asked for on a closed step reopen it

**Requirement.** The doc text says that when a review asks for changes to work
whose step is closed:
1. the agent appends `ratchet plan append reopen <step> -m "<the comment>"`
   before making the changes (STA-4)
2. closes the step again with `ratchet done` once they are made, which checks
   the gates and needs the step's acks again (STA-4)
3. then asks for the next round.

**Reason.** No gate checks a fix made after a close, unless the step is reopened
(see [overview.md](overview.md#the-loop)). After a reopen, the fix has to pass
the step's gate before the step closes again, and the record shows why the step
was reopened. An ack given before the fix covered the work as it was then, so
the reopened step asks for it again. The step closes before the next round so
that the round shows it closed, with the rows that back it.

**Acceptance.** `ratchet doc` holds the rule, found by a test that names a
phrase from it.

## Confirming an approval

### EYE-4. With `approval: eyeball`, a run confirms the plan's approval first

**Requirement.** The workspace key `approval`, or the same key in the user's
`defaults` (DIS-4), takes `eyeball` or `none`. The default is `none`. A
workspace file can turn the check on where the user's default is `none`, and
cannot turn it off where the user's default is `eyeball`. A workspace value of
`none` under a user default of `eyeball` is reported by `ratchet check`
(DIS-7) and has no effect.

With `eyeball`, `ratchet plan run <plan>` needs `--review <id>`, the Eyeball
review that approved the plan. After the refusals in RUN-1 and before anything
else, it:
1. runs `eyeball show <id> --json` in the plan's repository, and requires the
   review's state to be `approved` and its latest round to have captured the
   plan file in scope
2. runs `eyeball cat --base <that round's base> <plan file> --json`, which
   returns the approved bytes and checks them against their digest
3. parses the approved bytes as a plan, and requires their latest `ready` row
   to be the current plan's latest `ready` row, byte for byte, and their
   contract hash (STA-9) to equal the hash that row holds.

Each Eyeball call has a 30-second timeout. Any failure refuses the run with
exit 1, naming the reason and the fix:

| What was found | The refusal says |
| --- | --- |
| No `--review` given | `approval: eyeball` needs the review's ID |
| The review is not approved, or did not capture the plan file | Eyeball's state for the review, and the plan file's path |
| The approved bytes' latest ready row is not the plan's latest | The plan was marked ready again after the review, so it needs a new review, asked for after the plan is committed |
| The approved bytes' contract differs from the ready row's | The approved plan is not the one marked ready |
| `eyeball` is not on the path, timed out, or refused | Eyeball's error, and that the approval could not be confirmed |

A confirmed approval is written to the run log with the review ID and the
ready row. A resumed run reuses it, without calling Eyeball, while that ready
row is still the plan's latest.

`ratchet plan run <plan> --executor <name> --check` prints the result of this
check, and starts nothing (RUN-11).

**Reason.** A ready row is a claim. It records who appended it (STA-3), but `by`
is self-reported, so an agent can mark a plan ready that no user approved. In a
session, the user is there and sees it. When a run is unattended, the run is the
first thing to act on that claim, and it may act on it for hours. This check
ties the claim to content the user approved before the run starts.

*Matching on content.* Commits made in the plan home during or after the review
do not matter. The plan can be committed with other work, or after other
commits, and work can start before the check. For one review of Ratchet's own
documents, Eyeball's digest for a captured file was compared with `sha256sum` of
the same file in the commit that held it, and the two matched. The review ID
only finds the review. The approved bytes decide whether the run starts.

*Why step 3 is needed.* The digest alone leaves a gap. An agent could mark one
plan ready, have a different one reviewed, and then put the first back. The
approved bytes would then hold a ready row with another plan's hash, or would
not hold the plan's latest ready row, and the run refuses in either case. RUN-1
already refuses a plan whose current contract differs from its latest ready row,
so a plan that passes both checks has the contract the user approved.

*Reuse on resume.* If a resumed run had to confirm the approval again, it would
fail when Eyeball is stopped, or when Eyeball has pruned an old review, which
its own documents leave undecided.

*Tighten, not loosen.* An agent works where the workspace file is, and can edit
it, so that file can turn the check on but not off. This guards against a
mistake, such as a run started on a plan nobody reviewed. It does not stop an
agent determined to get around it, which could, for example, run a command that
is not Ratchet.

**Costs.**
- An approved review takes no more rounds, so a plan changed after its
  approval needs a new review, with a new ID.
- `eyeball cat` refuses as `ambiguous` when two approved reviews from the same
  base captured the plan file with different bytes. A third review from that
  base would be ambiguous too. The fix is to commit the plan, mark it unready
  and ready again, and ask for a new review, which is then measured from the
  new commit. Committing the plan before asking for the second review avoids
  the case.
- The design is measured only as far as the digest comparison above.

**Acceptance.**
- With `approval: eyeball`, a plan whose approved bytes hold its latest ready
  row starts a run given that review's ID, though other commits were made in
  the plan home after the review.
- A plan marked ready again after its approval is refused, saying it needs a
  new review.
- A test whose approved bytes hold a ready row with a hash that does not match
  them is refused.
- A run with no `--review` is refused, and with `approval: none` the same run
  starts.
- A run that confirmed its approval and is resumed with Eyeball stopped
  resumes.
- A workspace `approval: none` under a user default of `eyeball` still
  requires `--review`.

**Rejected.**
- **`eyeball check` on the commit that added the ready row.** It requires that
  commit to hold exactly the reviewed changes, measured from the commit the
  review was measured from. In a plan home that holds several projects, any
  commit made while the review waits moves the base, and the check then refuses
  a plan the user approved. In one tool, a review check was dropped because it
  refused in the common case like this.
- **The review ID in the ready row.** The ready row is written first (EYE-2),
  and the ID does not exist until the review is asked for. The approval would
  not cover a row added after the verdict to hold the ID.
- **The check on every command, not only a run.** In a session the user is
  present. A refused `ratchet start` would stop work the user is watching, for a
  check that protects unattended work.

## What this leaves out

- **Reviewing code.** A step's code is reviewed however the project reviews
  code, and Ratchet has no part in it. A gate may run `eyeball check` itself,
  as a command like any other.
- **Notifications.** Eyeball notifies the user of a review. Ratchet notifies no
  one.
- **Acks.** An ack is given in the session or through a tool built on Ratchet
  ([overview.md](overview.md#the-ack-channel)), not in Eyeball. Approving a
  review is not an ack, since a review covers content and an ack covers a
  claim about one step that only the user can make.
