# Ratchet

Ratchet drives plans for coding agents. A plan is a Markdown file that holds an
ordered list of commit-sized steps. A step closes only when Ratchet has run the
commands that prove it and a user has given every ack the step requires, so the
agent doing the work cannot declare the step done by itself.

It is meant for a user who hands plans to agents, both an agent in a supervised
session, such as Claude Code, and an unattended run with a model on the user's
own machine.

## Status

Ratchet is unfinished. It supports working plans in a supervised session.
Unattended runs are in development.

Build and install the command with Go 1.26 using `go install .`. In an empty
working directory, create a workspace and a plan:

```sh
ratchet workspace init
mkdir plans
ratchet workspace plans plans
cat > plans/example.md <<'PLAN'
# Update project notes

## Record the shell requirement

- [ ] Write down the shell the project uses.
PLAN
ratchet plan init plans/example.md
ratchet list example.md
```

The detail view prints the step's ID. The example below reads it from the
listing so the commands work with the ID assigned to this plan. Starting the
step starts its todo. After the work, `done` finishes the started todo and
closes the step.

```sh
step=$(ratchet list example.md | awk '/^s-/ { print $1; exit }')
ratchet start "$step"
printf '%s\n' 'The project uses Bash.' > project-notes.md
ratchet done "$step"
ratchet list --all
ratchet check
```

A user in a Claude Code session can add `--by user` to
`ratchet workspace commits agent` or `ratchet workspace approval none`.
These settings affect who can commit work or how a run confirms approval.

`ratchet --help` lists the available commands and flags. The
[requirements](docs/README.md) describe the intended behavior.

## Development

Ratchet is written in Go 1.26, for Linux and macOS. At run time it needs git
2.34 or later, the first release with `git add --sparse` by git's release notes.
Only git 2.56.1 has been run, and only on Linux.

| Command           | What it does                                                                                                  |
| ----------------- | ------------------------------------------------------------------------------------------------------------- |
| `make check`      | Checks formatting, lints for this platform, builds and vets for both, and runs the tests                      |
| `make accept`     | Fails until each acceptance criterion has a passing test or a line in `evidence.txt`, and lists the open ones |
| `make check-live` | Runs the tests that need an installed program or a paid service                                               |
| `make install`    | Installs `ratchet` with `go install`                                                                          |

## License

Ratchet is licensed under the GNU Affero General Public License, version 3 or
later. See [LICENSE](LICENSE).

## Repository

The GitHub repository is a public mirror of `master`. Development happens in
a private repository, and merged changes appear on GitHub after they
land there.
