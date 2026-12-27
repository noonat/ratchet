# Ratchet's requirements

These documents specify Ratchet. Together they are meant to be enough to build
it from.

## Reading order

[overview.md](overview.md) comes first, because every other document uses its
terms and its model. The rest are listed so that each one mostly relies on the
documents above it.

| Document | IDs | Covers |
| --- | --- | --- |
| [overview.md](overview.md) | P1 to P3 | What Ratchet is for, its terms, who may do what, and how a step closes |
| [plan-format.md](plan-format.md) | FMT | The file: front matter, steps, todos, todo states, and the record's syntax |
| [ids.md](ids.md) | ID | Plan and item IDs, and what changes them |
| [discovery.md](discovery.md) | DIS | Finding plans and the repositories a plan names, and `ratchet.json` |
| [ordering.md](ordering.md) | ORD | Step order, dependencies between plans, priority, and groups |
| [gates.md](gates.md) | GATE | Running gates, reuse by fingerprint, gate slots, proof files, and the sweep |
| [status.md](status.md) | STA | The record's events, computing status from them, and the views |
| [agent-contract.md](agent-contract.md) | AGC | Commands, flags, hints, refusals, JSON output, and `ratchet doc` |
| [concurrency.md](concurrency.md) | CON | Locks, atomic writes, crash recovery, and merging two copies of a plan |
| [runs-and-executors.md](runs-and-executors.md) | RUN | The run loop, the two executors, budgets, retries, failure types, and run logs |
| [plans-for-local-models.md](plans-for-local-models.md) | LOC | Writing a plan that a local model can finish, and the `files` check |
| [eyeball-integration.md](eyeball-integration.md) | EYE | Where Ratchet uses Eyeball |
| [engineering.md](engineering.md) | ENG | How the code is built and tested |
| [out-of-scope.md](out-of-scope.md) | | What Ratchet leaves out, and why |
| [open-questions.md](open-questions.md) | | Every question that is not decided |
| [voice.md](voice.md) | | How to write the documents, code comments and commit messages |

## How a requirement is written

Each requirement has an ID, and other documents cite it by that ID. The prefix
says which document defines it, so GATE-7 is in `gates.md`. An ID is never
renumbered or reused.

A requirement has up to four parts:

- **Requirement**: what Ratchet does.
- **Reason**: why, with the evidence and the cost.
- **Acceptance**: criteria a test can check.
- **Rejected**: the alternatives, and why each was not chosen.
