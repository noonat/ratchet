# Engineering

This document fixes how Ratchet's code is built, structured and tested: the
language, the boundary with the tools built on it, dependencies, errors, and
the rules that keep its tests fast and trustworthy. The behavior the code must
have is in the other documents. This one says how to build it so that the
behavior holds.

## The build

### ENG-1. Ratchet is one Go module that builds one binary, installed with `go install` or from a release

**Requirement.** Ratchet is written in Go, as one module,
`github.com/noonat/ratchet`. `go install` of the module builds the `ratchet`
binary with no other tool: no code generation step, no Node, no C compiler. The
version comes from the build information Go embeds (AGC-16). The `install`
target of the Makefile is `go install`, with nothing added.

Each GitHub release also carries built binaries for Linux and macOS, on amd64
and arm64, built from the release's tag so that `ratchet --version` prints
the tag. Release binaries are built with `CGO_ENABLED=0`. `go install` of the
tagged version gives the same version.

**Reason.** Ratchet runs on every machine an agent works on, and a script often
sets that machine up. One command that needs only Go keeps that setup to one
line.

*Why Go.* Its standard library has `flock`, process groups, signals, and running
a child process with a timeout. Boss is written in Go and imports Ratchet
(ENG-2), so one language serves both. Every engineering measurement in this
document was taken on Go code, so it applies directly.

*One way to build.* In one tool, the Makefile's install target copied a binary
from a build folder onto the user's path. Users who had also used `go install`
had two binaries and could not tell which one their shell ran. With one way to
build, there is one binary.

*Release binaries.* A user without a Go toolchain installs from a release, and a
built binary needs nothing else on the machine. With cgo on, which is Go's
default where a C compiler is installed, a binary that uses Go's network
packages links the system C library and needs a compatible one where it runs.
Measured with Go 1.26.8 on Linux, such a build was dynamically linked, and the
same build with `CGO_ENABLED=0` was static.

**Acceptance.**
- `go install` of the module on a machine with only Go installed produces a
  binary whose `ratchet --version` is not empty.
- `make install` writes the binary to the folder `go install` writes to, and
  nowhere else.
- A binary attached to a release prints that release's tag as its version.

**Rejected.**
- **Packages for system package managers.** They are not needed yet, because the
  two ways above cover a machine with Go and one without.
- **Rust.** It also builds one binary, but Boss would have to cross a language
  boundary to use Ratchet, and the measured lessons below would not apply as
  written.

### ENG-2. Ratchet is a library first, and the command line is one caller of it

**Requirement.** Ratchet's packages fall in two groups:
- the engine: parsing, IDs, status, the rules for every change, gates, runs,
  writing files, and the types of the JSON output (AGC-13)
- the command line: flags, text output, hints and exit codes.

The engine's packages are importable from outside the module, so Boss can use
them. The command line's packages are internal to the module.

The engine prints nothing, exits nothing, and reads no process-wide state. It
hands back a result or an error, which the caller prints or turns into JSON.
A refusal is one exported error type holding its code (AGC-10), its message,
its fix and the items it names, so a caller branches on the code and never on
the message. The fix is a list of complete commands, so the engine builds it,
and the caller passes in the scope flags that AGC-7 says a printed command
carries.
What the command line takes from the process, the caller passes in: the
working directory, `by` and `via` (STA-3), settings such as the gate slot
limit, and the environment for child processes. Where the engine produces
output as it works, such as a gate's lines (GATE-4) or a run's progress, the
caller passes functions that receive it, and the engine never calls them from
two goroutines at once.

The command line takes its output and error writers, its working directory
and its environment as values from `main`. It never writes to the process's
own standard output or error, and never reads the process's working directory
or environment, so a test runs a command against buffers and values of its
own.

Every engine call that can block takes a context, and canceling it stops any
child process the call started, with its process group (GATE-2).

Each rule for changing a plan, such as which transitions a todo may make (FMT-6
to FMT-8) or what a close needs (GATE-5), is written once, in the engine. The
JSON shapes are defined once, in the engine, and both the command line and
Boss use those types.

The engine offers a check that says, without running anything, whether a close
would be refused for a reason it can know now, such as a todo nobody started
or an ack not given.

The engine also offers these to a caller:
- status for a set of plans whose paths and content the caller passes in, with
  no file read, so a caller can show plans from a git commit
- the write of CON-1 for a file of the caller's own, which can also create the
  file
- the check for a run that holds a plan (CON-8)
- the check that `ratchet plan verify` does (GATE-14), with each gate's output
  as it arrives
- the events of a run (RUN-16)
- the change of a plan's priority (ORD-17).

**Reason.** Boss changes plans and runs gates inside its own process, and shows
a gate's output as it arrives. If it ran the `ratchet` command instead, each
call would cost a process, and streaming gate output would need a streaming form
of the JSON output.

*One copy of each rule and shape.* If the command line held rules or shapes,
Boss would need a second copy within a release, and the two would drift. In one
tool, a server and a command line each built the same JSON shape with their own
type. When both were asked about one workspace, they gave two different names
for its branch.

*No process-wide state.* In one tool, commands wrote to the process's standard
output. Its tests replaced that output to read it, so they could not run in
parallel. Go also does not let a parallel test change the process's working
directory or environment, so a command that read them would need tests that run
alone. A library that read them would also get the server's values when Boss
called it, not the user's or the agent's. A server handles many callers at once,
so each call has to pass its own.

*The check before a close.* It lets a caller such as Boss distinguish a refusal
from work it should start. Without it, a server would report "started" for a
close that could only be refused.

*Plans from content.* Boss lists plans that were pushed to a repository it has
not checked out. If the engine read only files, Boss would have to write each
plan to a temporary folder first.

*The locked write.* Boss keeps files that several processes change, and a second
copy of this code could differ in a step that only matters after a crash.

**Acceptance.**
- A test fails when an engine package imports the package that writes to the
  terminal, or names `os.Exit`, a standard stream, or a listed function that
  reads the environment or the working directory. The list is mostly from `os`
  and `path/filepath`, and a path function counts when it is called with a
  relative path written as a literal. The test reads syntax, so it does not find
  a relative path held in a variable, a path function used as a value, a path
  given to another package's function, or a command whose `Env` is nil, which
  gets the process's environment. A command's environment is set in the one
  package that starts processes (ENG-17).
- For every refusal the command line gives, the engine's API gives the same
  refusal, checked by a test that runs each through both.
- Canceling a close while its gate runs stops the gate's child processes.
- The check before a close refuses a step with an open todo without starting a
  process.
- Status for a plan passed as content equals status for the same plan read from
  its file, and works when no file has that path.
- Every command's test runs with `t.Parallel()` and reads its output from
  buffers.

**Rejected.** Boss running `ratchet --json` for everything, because of the
process per call and the streaming format described above.

### ENG-3. Ratchet depends on nothing outside itself but its allowed modules, and a test proves it

**Requirement.** A test walks the dependency closure of every package in the
module and fails if it reaches a package outside the module, the standard
library and the allowed modules (ENG-4). The walk stops at an allowed module.
That module's own dependencies were looked at when it was added to the list.
Test-only modules are on a separate list, and the closure of code that is not
a test must not reach them.

Ratchet never imports Boss or Eyeball. It uses Eyeball through Eyeball's
command line, at the points named in
[eyeball-integration.md](eyeball-integration.md).

**Reason.** Boss is built on Ratchet. If Ratchet also depended on Boss, neither
could change alone. One tool had a check that covered only direct imports, and
it passed while the engine reached the orchestrator through a package in
between, so the test has to walk the whole closure. It lists what is allowed
instead of what is forbidden, so it catches a new path without an edit to the
test.

**Acceptance.**
- Adding an import of any module not on the list, directly or through a new
  package in between, fails the test.
- Using a test-only module from code that is not a test fails the test.
- The test fails if it finds fewer packages in the module than exist on disk,
  so it cannot pass by walking nothing.

**Rejected.** A list of forbidden imports, because it catches only the paths
someone thought of.

### ENG-4. The standard library first, a short list of modules, and git by its command line

**Requirement.** Ratchet uses the standard library unless it lacks something
Ratchet needs. Each module outside it is on this list, which ENG-3's test
holds, and is used through one Ratchet package that the rest of the code calls:

| Module | What Ratchet uses it for | Why not the standard library |
| --- | --- | --- |
| `github.com/yuin/goldmark` | Parsing plans as CommonMark, with the source position of every block (FMT-4, FMT-12) | It has no Markdown parser |
| `go.yaml.in/yaml/v3` | Parsing front matter and step blocks to nodes with lines (ENG-5) | It has no YAML parser |
| `github.com/urfave/cli/v3` | The command tree, with flags accepted after any command word (AGC-4) | `flag` stops reading flags at the first argument, and has no subcommands |
| `github.com/cockroachdb/errors` | Wrapping errors with a stack taken where they enter (ENG-6) | `fmt.Errorf` keeps no stack |
| `golang.org/x/term` | Telling a terminal from a pipe, for color and layout (AGC-12) | It has no terminal check |
| `golang.org/x/text` | Putting titles and todo texts in Unicode NFC before they are hashed (ID-3) | It has no normalization |

Test-only: `github.com/onsi/gomega`, for assertions that wait on a condition
(ENG-11).

A module is added to the list, with its row, in the same change that first
uses it.

Ratchet runs git as a child process for everything, and never through a git
library.

**Reason.** Each dependency is code that Ratchet ships and that nobody can be
expected to read in full. When one Ratchet package wraps each module, replacing
the module changes only that package.

The modules above `golang.org/x/text` were checked against the Go module proxy
on 2026-12-23, and `golang.org/x/text` on 2026-12-27. Each had a release within
the year. `go.yaml.in/yaml/v3` is the YAML organization's
continuation of `gopkg.in/yaml.v3`, which has had no release since May 2022. The
node behavior that ENG-5 works around was seen in the older module. The newer
one keeps its code, so ENG-5 applies to it as written.

*The cost of `cockroachdb/errors`.* This is the costly entry. It is the default
because one tool converted about 276 call sites to it. Measured on 2026-12-23
with v1.14.0:

- Its module requires protobuf, gRPC and the Sentry error-reporting client,
  among others.
- Its root package imports some of them. A program that imports it links 12
  Sentry packages and 5 gogo protobuf packages, and no gRPC.
- That program built to 8.7 MB. A program importing only `fmt` and `runtime`
  built to 2.4 MB.
- None of the linked Sentry packages has an `init` function. The client sends
  nothing unless its reporting functions are called, and Ratchet never calls
  them.

The cost is therefore about 6 MB of binary, a longer `go.sum`, and unused code
in the binary. The alternative is a Ratchet error package of about a hundred
lines, built on `runtime.Callers`, which would give only the stack and the
wrapping that ENG-6 needs.

*Git by its command line.* It does everything Ratchet needs, including the
temporary index in GATE-8, and it behaves as the user sees in their own shell.

**Acceptance.** The test in ENG-3 fails for a module not in the table.

**Rejected.**
- **A git library.** One tool considered a Go git library and rejected it,
  because it could not create worktrees or rebase, and it brought about 25
  modules with it.
- **`spf13/cobra` for the command tree.** It would also work, and the choice is
  close. A tool built for the same job used `urfave/cli/v3`, so its handling of
  flag placement is known to fit. Measured with v3.17.0, it accepts a flag
  before the last command word, as in `ratchet --by user plan append ack`, so
  Ratchet checks the order of the arguments itself (AGC-4). It answers an
  unknown command with "No help topic for", so Ratchet writes that refusal
  itself too (AGC-5). `cobra` was not measured.

### ENG-5. YAML is checked node by node, and values are read as written

**Requirement.** Front matter and step blocks are parsed to YAML nodes first.
Ratchet compares the keys of every mapping with the allowed set (FMT-2, FMT-9),
reporting each bad key with its line in the plan file, and only then turns the
nodes into values. A scalar that looks like a number is read as its text
wherever the field is text, such as a `depends_on` entry or an ack name, and so
is any other scalar there, such as `true` or a date.

**Reason.** A YAML decoder's strict mode, which rejects unknown fields, does not
reach every level. In one Go YAML library, decoding a node inside a custom
decoder starts a new decoder with strict mode off, so a misspelled key inside a
gate mapping was accepted. Walking the nodes reaches every level and keeps the
line numbers.

The same library, decoding into a plain value, read `081` as a float and `0127`
as an octal number. A dependency written `depends_on: [081]` would then mean
plan 81, or fail. Because Ratchet reads the node's text, plan names need no
quotes.

**Acceptance.**
- A misspelled key inside a gate mapping in a step block is an error naming
  the key and its line.
- `depends_on: [081]` is read as the text `081`, so ORD-8's error names the
  plan `081` refers to, not the number 81.

**Rejected.** The decoder's strict mode alone, because it does not reach every
level.

### ENG-6. An error is wrapped once, where it enters Ratchet, and a refusal says how to fix it

**Requirement.** An error from outside Ratchet, from the standard library, a
module or a child process, is wrapped at the first line that receives it, with
context saying what Ratchet was doing, and with a stack. An error Ratchet made,
or one already wrapped, is returned as it is, and wrapped again only to add
context. An error from a child process carries the process's standard error.

The stack is shown only when `RATCHET_DEBUG` is `1` (AGC-4). The message a
user sees is the chain of contexts and the cause.

A refusal, such as a close with an open todo, is not an error in this sense. It
says what went wrong and the exact command that fixes it (AGC-10), and its
text is what the user and the agent read.

An error that does not stop a command is still reported. The engine returns
it with the result, as a warning, and the command line prints each warning on
standard error, with or without `--json`. A warning does not change the exit
code. The `warnings` field of `ratchet plan run --check` (AGC-13) is
different: it holds what the check found, and is part of that command's
result. A cleanup that fails, such as a
scratch worktree (GATE-13) or a container (RUN-11) that could not be removed,
names what was left behind and the command that removes it. Errors from
closing a file after a read that succeeded, and from removing a temporary
file, are not reported.

**Reason.** A stack taken where an error is made shows the cause, and a stack
taken in `main` shows only `main`. One tool's configuration code returned the
standard library's errors unwrapped, so nothing showed where those failures came
from.

A git failure reported as "exit status 255" does not say what went wrong. Git's
standard error does.

A dropped error looks like success. In one tool, a workspace whose plans could
not be read was shown as empty, and a rollback that failed left worktrees behind
without listing them. Warnings go to standard error so that the JSON on standard
output keeps its shape (AGC-13).

**Acceptance.**
- An error from a failed file read, shown with `RATCHET_DEBUG=1`, has a stack
  whose top frame is in Ratchet's package that read the file.
- A failing git command's error holds git's standard error.
- A scratch worktree that cannot be removed, because its folder was made read
  only, gives a warning naming the folder and the `git worktree remove`
  command, and the command's own result is unchanged.

**Rejected.** A linter that requires a wrap wherever an error leaves a package,
because it would wrap errors that already have a stack.

### ENG-7. A value derived in more than one place is derived by one function

**Requirement.** Each derived value has one function that computes it, called
everywhere the value is needed: a resolved path, a step or todo ID (ID-3),
whether a fenced block is a step block (FMT-9), the resolved gate (GATE-1),
the canonical forms of STA-9, the run lock key (CON-8).

**Reason.** Two copies of a derivation drift. In one tool, a recursive close
passed one path to the code that changed lines, while IDs were hashed from
another. Closing every step of a plan in one command then failed with "not
found" for any plan in a subfolder. In the same tool, the documentation showed a
step block under a fence name that the parser ignored, because the code that
parsed plans and the code that displayed them each had their own rule for what
counts as a step block.

**Acceptance.**
- `ratchet list`, `ratchet gate`, `ratchet done` and a run resolve the same
  gate for one step, compared by a test.
- A plan reached through a symbolic link gets the same plan, IDs and run lock
  key as through its real path.

## Tests

### ENG-8. A test runs nothing it was not given: no user folders, no real git setup, no real executor, no machine slots

**Requirement.** Every test package starts from a setup that:
- points `HOME`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME` and
  `CLAUDE_CONFIG_DIR` at temporary folders
- clears every `RATCHET_` and `GIT_` variable it inherited
- gives git a throwaway global configuration, with a committer name and email,
  no hooks, and automatic maintenance off
- sets the gate slot limit to 0, or a slot folder of the test's own
- puts a stub first on the path for each executor's command, which fails if
  run, unless the test installs its own stub. A test checks that the stub is
  what the path finds.

A live test (ENG-19) is the one exception. The one real program it tests gets
the user's own `HOME`, and `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`
and `CLAUDE_CONFIG_DIR` as the test process inherited them, unset where they
were unset. The test gives them to no other process, though the program passes
them on to the processes it starts. The helper that starts the program fails in a
binary built without the `live` tag, so no test in `make check` can use it to
start one.

Measured on 2026-12-26 with temporary folders: podman listed no local image, and
Claude Code answered "Not logged in". Measured on 2026-12-27 with the user's own
`HOME`: with `XDG_DATA_HOME` at a temporary folder, `podman image ls` listed 0
images, against 54 without it, and with `CLAUDE_CONFIG_DIR` at a temporary
folder, `claude auth status` reported `"loggedIn": false`. A live test copies no
credential, and Claude Code writes its session files to the user's own folder.

A model host in a test is a recorded run log replayed (RUN-13), or a fake host
that sends scripted replies, never a real host. The fake host can drop the
connection, cut a reply short, and report a clean finish for a reply it cut.
Each such test asserts the failure type RUN-3 gives that fault, and is shown
to fail with the fault removed.

A test that writes a script to run, such as a stub, runs it once right after
writing it. On Linux, while it gets "text file busy", it tries again every 20
milliseconds, for up to 5 seconds.

**Reason.** A test that uses the machine's real state can read or change what
the user owns, and its result depends on what is on the machine:
- With the real folders, a test would read the user's `ratchet.json` and take
  real run locks (CON-8), and `ratchet install` would write to the user's own
  data folder and Claude Code settings.
- Without a committer name and email, every git commit made a host name lookup,
  and one such command once took 5 seconds. With a throwaway configuration, one
  tool's suite went from 26.6 to 9.8 seconds.
- A global hooks setting ran the user's hooks inside test fixtures.
- Git's background maintenance started a repack during one test, about one run
  in 40.
- A test that passed when run by hand failed when a gate ran it, because the
  gate had set the mark that tells a nested gate to skip its slot.
- A test that started the real Claude Code command would spend money and could
  change files.
- A model host can report that a reply finished cleanly when it was cut off. The
  failure type of the same cut reply would then depend on what the host claimed.
  In one tool, two tests of injected faults passed while asserting nothing.
- On Linux, a script just written can fail to start with "text file busy" while
  another test's newly started process has it open to write. On a loaded Mac, a
  new script's first start took as long as 10 seconds, spent on a file check.
  Running the script once when it is written lets the retry handle both, before
  any wait that the test measures.

**Acceptance.**
- A test that tries to run the Claude Code command without its own stub fails.
- The suite passes when run as a gate command, inside a gate that set the
  slot mark.
- After the suite, Ratchet's own folders under the user's real config, state and
  data folders are unchanged, and so are Claude Code's settings and list of
  plugins. Other programs write to the rest while the suite runs. The check
  leaves out the state folder's own entry and its `runs/` and `slots/`, because
  other runs and gates create them and hold their locks there (CON-8, GATE-10).
  It therefore does not see a test that takes a real lock. The temporary
  `XDG_STATE_HOME` keeps code that finds the folder through the environment from
  taking one.

### ENG-9. Concurrency is tested across real processes

**Requirement.** A test of a lock or a write that other processes can see
starts real processes, by running the test binary again as a helper, as well as
goroutines. CON-1's acceptance is one such test.

The suite runs with Go's race detector. The engine has tests that change and
read one plan from many goroutines at once, then check the final state. The
setup of ENG-8 sets `GORACE=atexit_sleep_ms=0` for every process a test
starts.

**Reason.** Goroutines share one process, one set of open files and one view of
memory. A test made only of goroutines therefore cannot show one process reading
a file that another is halfway through writing, which is the fault CON-1
prevents.

In one tool, a test restored a package variable in its cleanup while a goroutine
the test had started was still reading it, and only the race detector found the
fault.

The race detector has two costs:
- It needs cgo, so `make check` needs a C compiler, though building Ratchet does
  not (ENG-1). Measured with Go 1.26.8 on Linux, `go test -race` with cgo off
  refused to run.
- A binary built with it sleeps 1 second when it exits. In the tool above, each
  start of a helper built with the race detector cost 1 second until that sleep
  was turned off.

**Acceptance.** The CON-1 test starts 40 processes. With the lock removed, it
fails because marks are lost. With the rename replaced by a write in place,
the reader loop in the same test fails because it reads a partial file.
A test that writes one variable from two goroutines without a lock fails
`make check`.

**Rejected.** The race detector only in GitHub Actions (ENG-15). `make check`
would then need no C compiler, but a race that an agent added would be found
after the push instead of at the step's gate.

### ENG-10. A test that reads a list from the source asserts it found something

**Requirement.** A test that checks every item of some kind finds the items
from the source, not from a list in the test: every command the documentation
shows (AGC-20), every hint printed (AGC-7), every JSON field (AGC-13), every
package (ENG-3). Each such test fails when it finds fewer items than a floor
set in the test.

**Reason.** A list in the test misses an item added later. A test that finds its
own items has the opposite fault: when its pattern stops matching, it finds
nothing, checks nothing, and passes. The floor turns that into a failure.

**Acceptance.** Breaking the pattern of each such test, so it matches nothing,
fails it.

### ENG-11. A flaky test is fixed at its cause, and waits on what it asserts

**Requirement.**
- A test waits for the state it asserts, such as a lock taken or a line
  written, and never for a fixed time.
- A wait allows up to 30 seconds and returns as soon as its condition holds.
- A wait that times out fails with what it saw last, such as the last lines of
  output it read.
- Every delay the product waits, such as a retry wait (RUN-7), the lock wait
  (CON-1) or the slot poll (GATE-10), can be set by a test, so no test waits
  for a production delay.
- A flaky test is fixed at its cause, not by a longer timeout. The failure is
  reproduced first, so it is known how many runs one failure takes on
  average. The fix counts only after three times that many runs pass in a
  row, with the full suite running beside it.
- A test waits for every process and goroutine it started to stop writing to
  its temporary folder before it returns.

**Reason.** Gates run while agents work, so tests run on a loaded machine. In
one tool, once gates ran alongside agents, waits of 1 and 10 seconds timed out
in old and new tests alike. A long limit costs nothing on an idle machine,
because the wait returns as soon as its condition holds. A timeout that says
only "timed out" makes the reader run the test again, and then it passes.

RUN-7's transport waits alone add up to 65 seconds. A suite that waited for them
would be slow enough that it stops being run.

A fixed number of passing runs proves little for a rare failure. A test that
fails one run in 40 passes 20 runs in a row more than half the time. The
required number of runs therefore depends on the measured failure rate.

In one case, a test's helper process was still writing when the test ended, and
cleanup failed because the directory was not empty. That happened in 2 of 60
runs once the helper was slowed down to reproduce it.

**Acceptance.** A test of each wait helper shows it returning early when its
condition holds, and failing with the last output it saw.

### ENG-12. The suite runs on Linux and macOS, and platform code is kept in one place

**Requirement.** `make check` runs the full suite on the platform it runs on,
and builds and vets the code for the other one. It vets both with and without
the `live` build tag, and lints this platform's both ways. The full suite runs on
both Linux and macOS before each merge to the default branch, in GitHub Actions
(ENG-15). Code that differs by
platform sits in files named for the platform, each with a fallback for
platforms Ratchet does not target (see [concurrency.md](concurrency.md), "What
this leaves out").

**Reason.** One tool's suite was developed on macOS, and it found real faults
the first time it ran on a fresh Linux install:
- Linux's `sh` forks even for a single command. Canceling by killing the shell
  left its child alive with the pipe still open, so the caller never finished
  reading (GATE-2).
- Linux stamps file times from a clock that is some milliseconds behind the one
  a program reads, so a log created right after a process started appeared to be
  older than the process.

A script just written can also fail to run on Linux while another process has it
open to write (ENG-8).

Building for the other platform in `make check` finds code that does not compile
there, which is the cheapest fault to find. Finding the others requires running
the suite there.

**Acceptance.**
- `make check` on Linux fails when a file meant for macOS does not compile.
- Each merge into the default branch comes with a passing suite on each
  platform for the commit being merged.

### ENG-13. Git is run by one package, and other tests use a fake of it

**Requirement.** One Ratchet package runs git, behind an interface that names
each git operation Ratchet uses, such as taking a fingerprint (GATE-8),
reading `HEAD`, listing the paths that differ between two trees, and
committing. A test scans every file that is not a test and fails if any other
package starts git. The scan reads the source, so it finds these forms alone:
`git` or a path ending in `git`, written out or as a constant of the package in
a list or call; a list element beginning `git `; and, in a list or call, a
string after `-c`, or after short options ending in `c` such as `-lc`, in which
`git` is a command word. That is `git` or a path to it at the start or after
`;`, `&`, `|`, `(` or a newline, also behind `if`, `then`, `do`, `exec`, `!`,
`{` and variable assignments. It does not see `git` behind any other word, such
as `env` or `sudo`, or in quotes, and it does not see a command
that the program builds as it runs, as with `fmt.Sprintf` or `strings.Join`.

That package is tested against real git. Every other package that needs git
is tested with a fake of the interface that keeps its state in memory:
- one set of contract tests calls every operation on real git and on the
  fake, and the two must answer alike
- the fake refuses any operation it does not model, and the refusal fails the
  test, so a test that needs real git cannot pass on the fake by accident
- each flow that ends in git, such as a close with `commits` set to `agent` or
  a run resuming a due commit (CON-9), keeps one test on real git.

Test fixtures on real git, such as a repository with plans and history, are
built once per test binary and copied for each test. The copy rewrites every
file that holds the template's absolute path, such as a worktree's link to its
repository. A copy that still holds the template's path fails the test using
it.

Production code that asks git several questions about one repository asks
them in as few processes as git allows.

**Reason.** Starting a process from Go is slower than it seems. In one suite
measured on macOS, starting git took 65.5 milliseconds on average, and git's own
work took 15.9, because Go starts child processes one at a time under a
process-wide lock, and a busy test binary forks slowly. That suite ran 48,111
git processes in 333 seconds. The same costs on Linux were not measured.

Two changes in that tool reduced the number of git processes:
- Moving 377 of 614 tests in one package to a fake of its git interface, checked
  by contract tests like those above, cut that package's git processes from
  19,331 to 15,739.
- Building fixtures once and copying them cut the git processes by a third. A
  copy took 30 milliseconds, and building the same fixture took 1.3 to 1.9
  seconds.

Most of Ratchet's tests are about plans, status and rules, not git, so most can
use the fake.

The fake can be trusted because the contract tests fail when it drifts from git.
The scan for stray git calls keeps every call behind the interface. In one tool,
two places ran git directly until a test like it was added.

**Acceptance.**
- A file outside the git package that starts git fails the scan.
- The contract tests fail when the fake's answer for any operation is changed.
- A test that calls an operation the fake does not model fails.
- A test that counts git processes for a close of a step with one repository
  holds the count at or below a number set when the close is built, so a
  change that adds calls shows in the test.

**Rejected.** A mock that returns a scripted answer for each call: it encodes
the order of calls, and cannot find a fault in how git is used. The fake instead
models what git holds, a tree, refs and `HEAD`, and answers from that.

### ENG-14. One command checks everything, changes nothing, and uses pinned tool versions

**Requirement.** `make check` checks formatting, runs the linter and runs the
full suite with the race detector (ENG-9), and changes no file. Formatting is
gofumpt's, with its extra rules, run through the pinned linter as
`golangci-lint fmt --diff`, with `extra.group-params` and
`extra.clothe-returns` set in the linter's settings. It is the
command the repository's own plans gate on. The linter's version is pinned, and
it is set to wait when another copy of it holds its lock, not to exit. When the
Go command edits `go.mod` or `go.sum`, the edit is committed with the change
that caused it. `GOFLAGS` from the environment or from `go env -w` does not
change what the checks run: the Makefile keeps only `-buildvcs` from it, because
a value such as `-n` or `-exec=true` passes a check that ran nothing. For the
same reason, make stops with an error when it is run with `-i`, `-n` or `-t`,
from its command line or `MAKEFLAGS`: the first ignores a failed command, and
the others run none. `make install` alone takes them.

Tests run in parallel. Each test function calls `t.Parallel()`, or a comment in
it or above it that starts with `Not parallel:` says why it cannot.

The suite's target is to finish within 2 minutes on a quiet developer machine.
That number is a judgment, not a measurement. `make check` prints how long it
took and does not fail on it. A change that pushes the suite past the target
is followed by work to bring it back, recorded in the project's TODO, and the
target is not raised to fit.

A test expected to be slow calls a helper, `testutil.Slow(t)`, as its first
line. Under `go test -short` the helper skips the test, and otherwise it logs
that the test is marked slow. A test is slow when it takes more than 1 second
on a quiet machine, or starts more than a few child processes, such as the
40-process test of ENG-9. The 1 second is a judgment. `make check` runs every
test. `go test -short ./...` runs the fast set, for a check that must be
quick. From the suite's JSON output, `make check` lists each test that took
more than 1 second and is not marked slow, and does not fail on it.

**Reason.** *Changes nothing.* A gate that rewrote files would change the
fingerprint its own pass is recorded against (GATE-7), and in a run would change
files outside a step's list (LOC-3).

*Waits for the linter's lock.* Two gates can run at once (GATE-10). A linter
that exits when another copy holds its lock would fail one of them for no fault
in the code.

*Pinned versions.* When one tool's linter moved to a new version, it found new
issues on the default branch, and the gate of every piece of work then failed on
its first command. In another case, the linter could not read the newer Go
version's compiled packages at all until it was upgraded. With a pinned version,
an upgrade happens only when someone makes it on purpose.

*Committed `go.sum` edits.* Agents tended to discard the Go command's edits to
`go.sum`, and each new worktree then produced the same edit again.

*gofumpt.* It is gofmt with more rules, so the author decides less of the
layout. Its extra rules group adjacent parameters of one type, as in `a, b int`,
and rewrite a bare `return` to list the values it returns. Running it through
the linter ties formatting to the linter's pinned version, with no second tool
to install and pin. Measured with golangci-lint 2.15.0, `fmt --diff` exited 1 on
a file gofumpt would change and 0 on a clean one. The older `extra-rules`
setting printed a warning that it is deprecated in favor of the two settings
above.

*A target, not a limit.* A plan's gate runs the suite at every close, and an
agent waits for it. In one tool, running every check took between 5 and 7
minutes, and a 5-minute limit on each command forced the suite to be split into
three commands. A time limit that failed the check would fail on a loaded
machine for no fault in the code, which ENG-11 rules out, so `make check`
reports the time instead.

*Marked slow tests.* If each slow test is skipped under `-short` from the day it
is written, a fast set exists when the full suite becomes too slow for a gate.
Adding the skips later would mean timing and reading every test. The list of
unmarked slow tests shows when a mark was missed, and it needs the helper's log
line. A plain `testing.Short()` check leaves no trace in a full run, so one run
could not tell a marked slow test from an unmarked one. A second run under
`-short` could, but it would run the fast tests twice.

**Acceptance.**
- `make check` on a clean checkout of the default branch passes and leaves
  `git status` empty.
- Two `make check` runs at once both pass.
- `make check` fails on `func F(a int, b int)`, and passes on
  `func F(a, b int)`.
- `go test -short ./...` skips the 40-process test of ENG-9.
- A test that sleeps 2 seconds and is not marked slow is listed by
  `make check`, which still passes.

### ENG-15. GitHub Actions runs the suite on both platforms, and builds each release

**Requirement.** A GitHub Actions workflow runs `make check` on Linux and on
macOS for every push and every pull request. A merge to the default branch
needs both to pass for the commit being merged (ENG-12). A second workflow,
started by pushing a version tag, builds the release binaries ENG-1 names and
attaches them to the GitHub release for that tag.

**Reason.** The faults that ENG-12 cites appeared only when the suite ran on the
other platform. Hosted machines run it there for every change, so nobody has to
remember to. Building releases from the tag in the same place means that a
binary's version is the tag, and that no release is built on a machine with
local changes.

**Acceptance.**
- A pull request whose code fails to compile on macOS shows a failed check.
- Pushing a tag produces a release with one binary for each platform and
  architecture in ENG-1, each printing the tag as its version.

**Rejected.** Running the macOS suite by hand before each merge, because it can
be skipped, and a skipped run is not visible afterwards.

### ENG-16. The project's conventions are checked by tests

**Requirement.** gofumpt and the linter settle formatting and the checks they
know. A convention of this project that they cannot check is enforced by a
unit test in the repository, which fails on a violation and names the file and
line. ENG-3's dependency walk and ENG-13's scan for code that starts git are
two such tests. A new convention is added with its test.

The constants of an enumeration start with the name of their type, with the
first letter in the case of the constant's own export, as in `stateNotRun` of
type `state`, so that a name read alone shows that it is one of a set. An
enumeration is two or more constants that a package declares with one type that
it defines, so constants of `string`, `int` or another package's type are not
one.

A test added for a requirement is shown to fail once, with the code it tests
broken by hand, before it is committed. A known fault that is not yet fixed is
written as a test that asserts what the code does now, with a comment naming
the fault, so fixing the fault flips that test.

**Reason.** A rule that nothing checks gets broken. In one recorded session that
built another tool, each of four unchecked rules was broken between two and five
times, and no rule that a tool enforced was broken. A test runs in `make check`
on every change, so it enforces a convention without a reviewer finding each
break.

A test that cannot fail gives the same green result as a good one. In one tool,
two tests of injected faults passed while asserting nothing. In that tool, tests
already covered every line when each of its faults shipped. A test that asserts
a known fault keeps it visible in the suite, and the diff of the fix shows the
changed expectation.

**Acceptance.** Each convention named in this document has a test that fails
when it is broken, checked by breaking it once.

**Rejected.** Conventions written only in the repository's agent instructions,
because agents read them and still break them.

### ENG-17. One package starts every child process, and stops each the same way

**Requirement.** One Ratchet package starts every child process: git, gate
commands, setup commands, podman, `eyeball`, `claude plugin` and executors.
Each child:
- starts in a new process group, with standard input from `/dev/null` unless
  the child reads a brief on it (RUN-9)
- on a timeout or a cancel, gets `SIGTERM` sent to its whole group, then `SIGKILL`
  5 seconds later if any process in the group is still running. A process is
  reported as left when a look for it that began 1 second after it was sent
  `SIGKILL` still finds it, so the wait counts from the signal and not from when
  the signal was due. A process first found later gets `SIGKILL` and its own
  second, and the stop gives up 3 seconds after the first `SIGKILL`, so that one
  that forks without end does not keep it going. The stop is one for the group,
  the descendants found by the ID below, a child that has left its group, which
  gets the same signals by its own ID, and reading what is left of the output. On
  an idle machine it takes a little more than 5 seconds. A look for the
  descendants reads every process, and on a loaded machine one can take seconds,
  which adds to these times. Output is read while the stop runs. What is left to
  read after it is waited for at most 1 second, and not later than 6 seconds after
  the stop began. That limit holds though output keeps coming and the caller is
  slow to take it, and output that is lost to it is reported as cut at the limit,
  not as held open by a process. The limit does not cover a caller's `Write` that
  never returns, because no writer is called after the run ends: such a caller
  keeps the run from returning after the child was stopped. A cancel that arrives
  while the descendants of an exited child are being stopped starts a stop of its
  own, with the same limits.

A child is waited for only after the last signal to its group. Until then its
process ID, which is the group's ID, cannot be given to another process or
group. A process is running while any of its threads is, also when its first
thread has exited.

A child's group is not always everything it started, because a child can put
its own children in new sessions. So each child that can start others, an
executor, a gate command or a setup command, gets an environment variable
holding an ID unique to that child, which its descendants inherit. The ID is in
the variable's name, so a Ratchet that such a child runs adds a mark of its own
and keeps the outer one. When the child exits, Ratchet finds every process
still running whose environment holds that ID, by reading `/proc/<pid>/environ`
on Linux, and stops them the same way, at once. The child's exit status stands.
When it exited by itself, the processes signaled then are reported, and those
that a timeout or a cancel stops are not listed. A process that was not stopped
and still holds the child's output open 5 seconds later is reported as an
error, because the output can be incomplete. The 5 seconds count only the time
spent waiting for output, so a caller that takes its time over the output loses
none, and a process that writes without end is given up on. Processes started
by other children, such as a gate running beside it (GATE-3) or another task's
work in a program that imports Ratchet, hold other IDs and are left alone.

A descendant that clears its own environment escapes this, and so does one whose
environment Ratchet may not read, such as a setuid program's. On macOS another
process's environment can be read through `sysctl` with `KERN_PROCARGS2`,
which has not been tested for this, so until it is, Ratchet claims this
cleanup on Linux only.

Git processes also:
- run with `GIT_TERMINAL_PROMPT=0`, so git fails where it would ask for a
  password
- have `GIT_OPTIONAL_LOCKS` set to `0` when the command only reads, so it
  never takes the index lock that the user's or the agent's own git command
  needs
- time out after 60 seconds, except a commit, a fingerprint (GATE-8) and
  making a worktree, which take the repository's gate timeout (GATE-2),
  because a commit hook can run checks and a large tree takes time.
- never run an askpass program, the user's configured one included
- are not changed in what they answer by the user's configuration. Ratchet
  reads output with `-z`, takes paths literally and overrides the settings that
  GATE-8 lists. A commit keeps the user's hooks, signing, ignore rules and
  language, because they are the user's rules for commits.

A commit that was made is never reported as failed, since the caller would
commit again. Ratchet looks for it in the history of `HEAD`, also when git was
canceled or timed out, or a hook left a process behind, and then warns. The
commit is the one in `HEAD`'s first parents that is on top of the `HEAD` from
before, so after a hook that amends it, it is the amended one, and a commit that
a hook made and undid does not count. A hook can also make a commit and keep it,
so unless git exited 0 the reflog has to show it under this call, and it has to
hold the named paths as they are on disk. When Ratchet cannot tell whether the
commit was made, because it cannot read the repository, `HEAD` moved and nothing
shows that this call moved it, or git exited 0 and `HEAD` is where it was, it
says that. A read whose output was held is an error.

A commit that is not made leaves every index entry as it was. Ratchet does not
try a commit that would replace an entry that only has the intent to add,
because git cannot put that entry back without its file.

Ratchet never removes an `index.lock`, because it cannot tell whether another
git process holds it. Git removes its own on `SIGTERM`. When one is left after a
command that failed, the error names it.

Ratchet removes, from the environment it was started with, every variable
that git uses to choose a repository, as `git rev-parse --local-env-vars`
lists them, such as `GIT_DIR` and `GIT_INDEX_FILE`. Git processes and gate
commands get that environment, and Ratchet then sets its own where it needs
one, such as the temporary index of a fingerprint. Ratchet holds that list, and
a test fails when the installed git names a variable the list lacks. When
`MAKELEVEL` is set, Ratchet runs under make, and it also removes `MAKEFLAGS`,
`MFLAGS` and `MAKELEVEL` from a gate command's environment, so that a `make`
gate does not take flags such as `-i` from the outer make and exit 0 though a
check failed. Otherwise a gate inherits Ratchet's environment. What an executor's environment holds is in
[runs-and-executors.md](runs-and-executors.md), RUN-9.

The 5 and 60 seconds are judgments, not measurements.

A test in the sense of ENG-16 fails when any other package starts a process.

**Reason.** *`SIGTERM` first.* Git removes its lock files when it gets
`SIGTERM`, but cannot when it gets `SIGKILL`. A git process that is killed
outright leaves an `index.lock` that fails every later git command in that
repository until someone deletes it. The 5 seconds give git time to clean up,
and give a test runner the chance to stop its own children.

*The marker.* A child's process group does not contain every process it started.
Measured on Claude Code 2.1.357, the shell it runs for each command is the
leader of its own session, apart from Claude Code's group. A child started there
in the background is outside the group Ratchet created, and can keep editing
files after the executor ends. The marker finds such a process in any session,
and only the descendants of the child that Ratchet marked have it. If Ratchet
stopped all of its descendants instead, it would also stop a gate running beside
the one that exited.

*No password prompt.* In an unattended run, a git process that asks for a
password waits forever, because nobody is there to answer. When it fails at
once, the error shows the problem.

*Optional locks.* A plain `git status` refreshes the index and takes its lock to
write the result. In one tool, page reads ran `git status` while a rebase ran in
the same worktree, and the rebase failed on the lock. A read that skips the
optional lock cannot cause that.

*Removed variables.* `ratchet check` is meant to run as a git hook (STA-15), and
git sets `GIT_DIR` and `GIT_INDEX_FILE` for its hooks. If Ratchet's own git, or
a gate's, inherited them, it would use the hook's repository and index instead
of the intended ones. `git rev-parse --local-env-vars` is git's own list of
those variables, so a test against it shows when git adds one. Asking git at
each start was not chosen, because it would cost a process.

**Acceptance.**
- A canceled gate whose command ignores `SIGTERM` is gone within 6 seconds.
- A git command canceled while it holds `index.lock` leaves no lock file.
- A git command that would prompt for credentials fails without waiting.
- With `GIT_DIR` set to another repository, `ratchet check` and a gate's
  `git rev-parse --show-toplevel` both use the repository of the plan's
  mapping, and a fingerprint still uses its temporary index.
- On Linux, an executor stub that starts a child with `setsid` in the
  background, which edits a file after the stub exits, is stopped before the
  scope check runs, and the file is not edited.
- Two gate commands run side by side in different directories. The first
  exits while the second still runs, and the second runs to its end.
- On Linux, a command whose first thread has exited is stopped on a cancel.
- A caller that takes longer than 5 seconds over a command's output loses none
  of it.
- A commit that was made is reported as made, though git was canceled or timed
  out afterwards. When a hook removed what shows it, the outcome is reported as
  not known.

**Rejected.**
- **Each package starting its own processes.** The rules above were learned one
  fault at a time in separate places, and a package that missed one had the
  fault again.
- **Making Ratchet a child subreaper and stopping every orphan it adopts.**
  Ratchet would then be the parent of every orphan, so nothing would say which
  child started it, and the cleanup after one gate would stop the gate beside
  it.

## Structure and coverage

### ENG-18. Each package has one job, and imports only the packages below it

**Requirement.** The module's root package is `main`, so that `go install` of
the module builds a binary named `ratchet` (ENG-1). It passes the process's
arguments, writers, working directory and environment to `internal/cli` and does
nothing else. These are the packages:

| Package | Holds |
| --- | --- |
| `api` | The types of the JSON output (AGC-13), and the refusal type with its codes (AGC-10, AGC-22) |
| `plan` | A plan's content parsed to steps, todos, step blocks and rows, IDs, and the line edits of FMT-12. It reads no file |
| `status` | What a plan's content means: gates, hashes, approval, work, dependencies and findings. It reads no file |
| `scope` | `ratchet.json`, the search for the workspace file, the scope, and plan names |
| `engine` | Every operation a caller asks for: views, changes, gates, closes and verify |
| `run` | The run loop, the interface every executor implements, the brief, the run log and the events |
| `internal/cli` | The command tree, text output, hints and exit codes |
| `internal/doc`, `internal/install` | The doc text, and `ratchet install` |
| `internal/format` | The formatter (FMT-14) |
| `internal/gate` | Running a gate's commands, slots, gate logs and proof files |
| `internal/claude`, `internal/local`, `internal/container` | The two executors, and the local executor's container |
| `internal/eyeball` | The calls of EYE-4 |
| `internal/git`, `internal/proc`, `internal/files` | Git (ENG-13), child processes (ENG-17), and locks and atomic writes (CON-1) |
| `internal/git/gitfake` | The fake of the git interface (ENG-13), which only test files import |
| `internal/markdown` | Markdown blocks from goldmark, and the YAML in front matter and fenced blocks as checked nodes (ENG-5) |
| `internal/nfc` | Unicode NFC, from `golang.org/x/text` |
| `internal/errors`, `internal/term` | The wrappers for `cockroachdb/errors` and `golang.org/x/term`. `internal/cli` wraps `urfave/cli` |
| `internal/testutil`, `internal/conventions`, `internal/conventions/cmd/report`, `internal/conventions/cmd/accept` | Test setup and helpers (ENG-8), the tests of ENG-16, the program that prints the results of `make check`, and the program of `make accept` (ENG-19) |

An import goes only from a package to one in a lower layer, so two packages of
one layer do not import each other. From the top, the layers are:

1. `main`, `internal/conventions`, `internal/conventions/cmd/report` and
   `internal/conventions/cmd/accept`
2. `internal/cli`
3. `internal/doc` and `internal/install`
4. `internal/claude` and `internal/local`
5. `internal/container`
6. `run`
7. `engine`
8. `internal/gate` and `internal/format`
9. `scope`
10. `status`
11. `plan`
12. `api`
13. `internal/git/gitfake`
14. `internal/git` and `internal/eyeball`
15. `internal/proc`, `internal/files`, `internal/markdown`, `internal/nfc` and
    `internal/term`
16. `internal/errors`, which imports nothing from the module

ENG-6 has every package wrap errors through `internal/errors`, and ENG-17 has
`internal/git` start its processes through `internal/proc`, so the lowest
packages take three layers. `internal/eyeball` also runs a program, so it is in
`internal/git`'s layer. The fake is a layer above `internal/git`, whose types it
implements, so the tests inside `internal/git` do not import it, and the
contract tests are the fake's own. The executors implement an interface that `run` defines,
so they import `run`, and `internal/cli` passes the chosen one in. A new package
is added to the table and to a layer in the change that creates it.

Test files follow the layer of their package, with these differences. Only test
files import `internal/testutil`, from any layer, and it is in no layer itself:
of the module's packages it imports only those of `internal/git`'s layer and
below. `internal/conventions` holds only test files. It is in the top layer, so
a test of a convention can read any package's lists.
`internal/conventions/cmd/report` and `internal/conventions/cmd/accept` are
programs, and nothing imports them.

`internal/errors` also provides what Ratchet uses from the standard library's
`errors`, such as `Is` and `As`. No other package imports the standard one, so
the name `errors` means the same package in every file.

**Reason.** `plan` and `status` take content and read no file, because a caller
can ask for the status of a plan that is on no disk (ENG-2). Most rules are in
those two packages, so most tests need no file, process or git.

The layers keep the command line's rules out of the engine. A cycle between two
packages does not compile in Go, but an import that goes the wrong way without a
cycle does.

**Acceptance.**
- A test fails when a package imports one in its own layer or a higher one, when
  a file that is not a test imports `internal/testutil`, and when a package in
  the module is missing from the table above.
- A test fails when a package other than `internal/errors` imports the standard
  library's `errors` or `cockroachdb/errors`.

**Rejected.**
- **One engine package.** A rule about a plan's content could then read a file
  or start a process, and no import would show it.
- **`main` in `cmd/ratchet`.** `go install` of the module's own path would then
  build nothing.

### ENG-19. Every acceptance criterion names the test that proves it

**Requirement.** A criterion is written as its requirement's ID, a slash, and
its position in that requirement's **Acceptance** list, from 1, such as
`GATE-7/3`. A requirement whose acceptance is one paragraph has one criterion. A
test calls `testutil.Covers(t, "GATE-7/3")` for each criterion it proves. The
IDs are string literals, so that a check can read them from the source.

A test that needs an installed program or a paid service has the build tag
`live`. `make check-live` runs those tests and `make check` does not.
`LIVE=<program>` on make's command line limits the target to the tests that need
that program. The target stops with an error when `LIVE` comes from the
environment, because ignoring it would run every program's tests, and some cost
money. The name
of each such test starts with `TestLive` and the program, such as
`TestLiveClaude`, and no other test has such a name.

`internal/conventions/evidence.txt` lists the criteria that no test in the suite
proves. Each line starts with the criterion and is one of two kinds:
- a result, such as a check that ran in GitHub Actions: the date, what was run
  and what it printed
- `open` and a reason, for a criterion that nothing has proved yet.

`make accept` reads the criteria from these documents. It fails and names each
one that has no passing test and no line in `evidence.txt`, and it prints the
open ones. `ONLY=<file>` limits it to the criteria in a file, which holds one at
the start of each line, so that a change can be checked against the part it was
meant to build.

`make accept` reads the test results that `make check` and `make check-live`
wrote, so a skipped test covers nothing. A criterion also fails when a test that
claims it failed, whatever its line says, or when it has no line and that test
did not run. A claim counts only if the test or subtest that made the call, the
tests above it and its package passed, and none of its own subtests was skipped.
Each program's live results are kept in their own file.

`make accept` also fails when the results of `make check` hold a failed test or
package, whether or not it claims a criterion. A claim in a package that did not
compile counts as failed, so a line of evidence does not cover it, unless another
run has it passing. `ONLY` is taken from make's command line and not from the
environment.

Every results file holds a hash of the source files, taken before its tests ran,
and `make accept` refuses one whose hash is not the current one, or one that is
incomplete, with a package that has no end. It fails without complete, current
results of `make check`. A live file that it refuses is named and left out, so an
old run of a paid service does not stop a check that needs none of it. The hash
covers the path and content of every file in the module, and the target of every
symlink. It leaves out each file and folder whose name starts with a dot, such as
`.git` and `.build`, other than `.github`, `.gitignore` and `.golangci.yml`.

The results name a test by its package and function, so one folder declares a
top-level test name once, and `make check` fails on a second. This also refuses
two files for two platforms that each declare the test for their own.

`make check` fails when a criterion has neither a `testutil.Covers` call nor a
line in `evidence.txt`, and when either one names a criterion that does not
exist.

No code, test, comment or document in this repository names the plan that a
change was built from. Plans are kept elsewhere and are discarded when their
work is done, while the requirements stay with the code.

A criterion added to a requirement goes at the end of its list, because an
earlier position would renumber the ones after it. A change that removes one
corrects the calls and evidence lines for those after it.

**Reason.** These documents have more than 600 criteria, and one left out looks
the same as one that is met. An agent that works without a user watching needs a
command that says what is missing.

The check shows that a test claims a criterion and passes. It does not show that
the test proves it. ENG-16's rule, that each test is shown to fail once, and the
review of each change cover that part.

**Acceptance.**
- A criterion whose only test is skipped fails `make accept`.
- Adding a criterion to a requirement here, with no call and no evidence line,
  fails `make check`.
- A `testutil.Covers` call that names `GATE-7/99` fails `make check`, and so
  does an evidence line that names it.
- `make accept ONLY=<file>` checks the criteria in the file and no others. It
  fails for a file that is missing or empty, or that names a criterion that does
  not exist.
- `make accept` after a source file changed, with no new `make check`, fails.
- `make accept` prints an `open` criterion with its reason, and does not fail
  for it.

**Rejected.**
- **A table of criteria and tests kept by hand.** A test that is renamed,
  skipped or deleted leaves its row in place.
- **A file that assigns each criterion to the plan that builds it.** The numbers
  mean nothing once the plans are gone, and every later criterion would need a
  plan to point to.