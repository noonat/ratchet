# Ratchet

Ratchet drives plans for coding agents. A plan is a Markdown file that holds an
ordered list of commit-sized steps. A step closes only when Ratchet has run the
commands that prove it and a user has given every ack the step requires, so the
agent doing the work cannot declare the step done by itself.

It is meant for a user who hands plans to agents, both an agent in a supervised
session, such as Claude Code, and an unattended run with a model on the user's
own machine.

## Status

Ratchet is unfinished and cannot work a plan yet. The binary answers
`ratchet --version` and `ratchet --help`, and refuses every other command. The
requirements in [docs/](docs/README.md) describe what is being built. No license
has been chosen.

## Development

Ratchet is written in Go 1.26, for Linux and macOS. The tests have not run on
macOS yet.

| Command           | What it does                                                                                                  |
| ----------------- | ------------------------------------------------------------------------------------------------------------- |
| `make check`      | Checks formatting, lints, vets and builds for both platforms, and runs the tests                              |
| `make accept`     | Fails until each acceptance criterion has a passing test or a line in `evidence.txt`, and lists the open ones |
| `make check-live` | Runs the tests that need an installed program or a paid service                                               |
| `make install`    | Installs `ratchet` with `go install`                                                                          |
