# Ratchet

Ratchet drives plans. A plan is an ordered list of commit-sized steps, and a
step closes only when the commands that prove it pass and the people who must
approve it have said so. Ratchet is useful on its own. Boss builds on it, and
Ratchet knows nothing of Boss.

Ratchet is unfinished. The requirements in `docs/` are written to be enough to
implement it from, and the code is being built against them. Work is planned in a
plan folder outside the public repository.

**This file is an index.** It holds pointers, and rules short enough for one
line.

## Read this before

| Doing                   | Read                                                              |
| ----------------------- | ----------------------------------------------------------------- |
| anything                | this file; then [docs/README.md](docs/README.md)                  |
| writing or moving code  | [docs/engineering.md](docs/engineering.md); ENG-18 has the layout |
| finishing a change      | run `make check`                                                  |
| checking what is proven | run `make accept`; ENG-19 says how a test claims a criterion      |

## Voice

[docs/voice.md](docs/voice.md) says how to write the documents, code comments and
commit messages of this repository.

## Terms

**plan**, **step**, **todo**. A plan is the file. A step is one commit-sized
chunk of it. A todo is one checkbox in a step. Never call a step a task: Boss
uses "task" for the unit an agent works.

## Rules that fit on one line

- Write every requirement in new words. Quote no earlier tool's code, identifiers or text.
- When a review introduces a convention, update the convention tests where practical and verify that they catch a violation (ENG-16).
- Use `map[K]struct{}` for membership sets. Use `map[K]bool` when both values carry meaning, such as when an entry set to `false` differs from a missing entry.
- Cite the measurement, not the file path: paths outside this repository break.
- A rejected alternative is the only form a past failure takes in these documents.
- Read only this repository, its plan folder, Boss, Eyeball and public sources. An uncommitted `.claude/settings.local.json` denies the rest on this machine.
- Open questions live in one file, `docs/open-questions.md`, and nowhere else.
