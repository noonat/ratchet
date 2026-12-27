# Ratchet

Ratchet drives plans. A plan is an ordered list of commit-sized steps, and a
step closes only when the commands that prove it pass and the people who must
approve it have said so. Ratchet is useful on its own. Boss builds on it, and
Ratchet knows nothing of Boss.

No code exists yet. The requirements are being written first, so that a fresh
agent can implement Ratchet from this repository alone.

**This file is an index.** It holds pointers, and rules short enough for one
line.

## Read this before

| Doing                     | Read                                                |
| ------------------------- | --------------------------------------------------- |
| anything                  | this file; then [docs/README.md](docs/README.md)    |
| picking up work           | [specs/ratchet/TODO.md](../specs/ratchet/TODO.md)   |
| noting an idea, not doing | [specs/ratchet/TODO.md](../specs/ratchet/TODO.md)   |

## Voice

[docs/voice.md](docs/voice.md) says how to write the documents, code comments and
commit messages of this repository.

## Terms

**plan**, **step**, **todo**. A plan is the file. A step is one commit-sized
chunk of it. A todo is one checkbox in a step. Never call a step a task: Boss
uses "task" for the unit an agent works.

## Rules that fit on one line

- Write every requirement in new words. Quote no earlier tool's code, identifiers or text.
- Cite the measurement, not the file path: paths outside this repository break.
- A rejected alternative is the only form a past failure takes in these documents.
- Read only this repository, its plan folder `../specs/ratchet/`, Boss, Eyeball and public sources. An uncommitted `.claude/settings.local.json` denies the rest on this machine.
- Open questions live in one file, `docs/open-questions.md`, and nowhere else.
