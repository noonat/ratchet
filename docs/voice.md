# Writing voice

These guidelines apply to all prose in this repository: documentation, code
comments, command help and manuals, plans, commit messages, and pull request
descriptions. A document that switches voice halfway makes the
reader wonder what changed and why.

## Writing guidelines

**Write straightforward technical prose.** Write like an engineer explaining a
system to a teammate. Use a period, comma, colon, or parentheses instead of an
em dash.

**Use precise engineering terms, not circumlocutions.** Use the standard
terminology of the language and systems involved (`struct`, `unmarshal`, `AST`,
`zero value`, `flock`, `cancellation`, `goroutine`, `world-writable`) rather
than vague paraphrases like "what decoded", "what it holds", or "a thing".

- **Bad:** "A type error empties the mapping around it, so checking what decoded
  would report a missing field the file does have."
- **Good:** "When `yaml.v3` hits a type error, it leaves the surrounding struct
  zeroed out. Running validation on that partial struct would report false
  'missing field' errors."

**Do not end paragraphs with aphorisms or punchlines.** State the concrete
technical reason and stop. Avoid philosophical truisms or epigrams.

- **Bad:** "A list missing entries stops being read as a list of what exists."
- **Good:** "This check fails if a package is missing from the table so the list
  stays complete."
- **Bad:** "Someone opened it up on purpose, and closing it again is not the
  daemon's call."
- **Good:** "If the directory has group or world permissions set, the daemon
  refuses to start instead of running `chmod` itself."

**Use literal verbs instead of metaphors or personification.** Use standard
technical verbs (`calls`, `returns`, `reads`, `passes`, `cancels`, `validates`)
rather than figurative ones (`sits`, `travels`, `names`, `cuts the thread`,
`buries`).

- **Bad:** "A function that makes its own root context cuts the thread an
  interrupt travels along."
- **Good:** "Creating a new root context inside a function breaks cancellation
  propagation."

**Start sections with complete sentences.** Don't repeat the heading as a
sentence fragment on the first line.

**Put the subject first.** Write "`product.md` describes what the tool does"
rather than "What the tool does is in `product.md`."

**Connect related ideas naturally.** Keep sentences clear and direct, and join
related clauses with "and", "so", or "because" when it makes the
cause-and-effect relationship clearer.

**Lead with the main point.** State what happens or what was decided first, then
explain how it works and why.

**Explain the mechanism.** Describe how the code works and what its failure
modes or costs are so the reader can verify the claim.

**Document tradeoffs and rejected alternatives.** When a design choice has
non-obvious tradeoffs, briefly note the alternatives that were considered and
why they were not picked.

**Distinguish measurements from assumptions.** Be explicit about whether a
number or behavior was measured ("measured at 2m30s") or assumed ("assumed, not
measured").

**Refer to roles or components, not individuals.** Write "the on-call engineer"
or "the request handler", not a name. Never write in the first or
second person: no "I", "we", "us", "you", or "your". Naming the audience in the
abstract is fine.

**Use American English spelling.**

## Code comments

Let clear identifiers explain what the code is doing, and save comments for why:
invariants, workarounds for specific bugs, external system constraints, or
non-obvious tradeoffs. Cite concrete failure modes when possible ("the deploy
job waited 20 hours on a secret key that did not exist") rather than vague
warnings ("be careful here").

## Commit messages say why, not what

The subject line says what changed. The body says why: the problem, the
constraint, the tradeoff. A reader has the diff already and cannot recover the
reason from it. If a paragraph would survive being replaced by `git show`, cut
it.

Leading with the problem and then pivoting into what was built is still a
what-body.

**State a correction as a correction.** If a commit reverses an earlier claim,
identify the claim and say why it was wrong. A silent reversal leaves two
contradictory statements in the history and no way to tell which one is correct.

**No trailers.** No `Co-Authored-By`, no `Signed-off-by`, even when a tool or a
reminder asks for one. A trailer tells a reader of the history nothing about why
the change was made.

## Design docs vs. plans

Design docs describe the target architecture. When the target design changes,
update the docs in the same change rather than leaving inline notes about how
the code diverged. A plan records what was intended for a body of work. If
implementation details change along the way, note the difference in the plan.

## Refining a draft

An author often cannot tell that a sentence adds nothing, because the author
already knows the reason behind it. So for anything that matters, hand the draft
to a fresh reader and ask one question: does this give a reason, or does it
summarize the diff?
