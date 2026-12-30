# Finding plans and repositories

A Ratchet command needs two answers before it can act: which plans it is
acting on, and where each repository a plan names is on disk. This document
defines how both are found.

The short version: the plans come from a flag or from a workspace file, never
from a guess. The repositories come only from the workspace file, which maps
each name a plan uses to a directory. A plan that runs no gates needs no
workspace file at all.

## Two questions, answered separately

A plan lives in a plan home, outside the code it changes (see
[overview.md](overview.md#where-plans-live)). One plan home is checked out in
many places: a user's own clone, a worktree per agent, a temporary copy for
an unattended run. In each place the repositories sit somewhere different. So
the plan says which repositories it needs, by name, and the place the work
happens says where they are.

| Question | Answered by | Needed for |
| --- | --- | --- |
| Which plans? | `--plan`, `--dir`, or the workspace file's `plans` | every command but `plan init` |
| Where is each repository? | the workspace file's `repos` | running gates, and fingerprints |

Listing, finishing and resetting todos read and write only the plan file, and so
does starting one, apart from the first start in a step. Skipping a todo also
appends a row to the plan's record, in the same file. That first start appends a
`start` row (STA-2) and takes a fingerprint of each repository it can find, and
it succeeds when it finds none. All of them work on a bare folder of plans with
nothing set up.

## The scope

### DIS-1. Every command but `plan init` acts on one scope, and a missing scope is an error that says how to name one

**Requirement.** A command's scope is the set of plans it reads. It is the
first of these that applies:

1. `--plan <file>`: one plan file.
2. `--dir <folder>`: every plan under a folder.
3. The `plans` folders of the workspace file (DIS-4).

With none of these, the command fails. The error names all three ways to give
a scope, and the command that writes a workspace file. `ratchet plan init` is
the exception (ID-1). It names its file, it is what a user runs before there is
any plan to list, and the command printed for a `--plan` file that is not a plan
has no `--plan`. It refuses a scope that is given and cannot be read, since a new ID
could then be one of its plans'.

**Reason.** The scope decides which plans Ratchet searches for an ID (ID-7) and
which plans a status view shows. A wrong guess would therefore act on the wrong
plan or show the wrong state, and nothing would say so. An agent can correct a
missing scope at once when the error says how.

**Acceptance.**
- In an empty directory with no workspace file above it, `ratchet list` exits
  non-zero, and the error names `--plan`, `--dir`, the workspace file, and the
  command that writes one.
- With a workspace file present, `--dir <other>` lists the other folder's
  plans and none of the workspace's.
- `--plan` given a directory is refused, and the error names `--dir`.

**Rejected.**
- **An environment variable naming the plans folder.** Every process started
  under the one that set a variable inherits it, and nothing in the command line
  shows it. One tool had a variable that named a task. It reached agent sessions
  it was never meant for, where commands acted on an item that did not exist. A
  variable for the plans folder would reach the same sessions.
- **A conventional folder such as `specs/` under the nearest repository root.**
  This was tried in a checkout of several repositories. The convention matched a
  shared repository of plans and put 265 files from every user's folders in
  scope. In agent workspaces, the plans folder was a link with a derived name,
  so no convention would have found it.

### DIS-2. A folder scope is searched at every depth

**Requirement.** `--dir` and the workspace file's `plans` folders are searched
recursively. A file is a plan by the rule in
[plan-format.md](plan-format.md), FMT-1. The search:
- skips directories whose names start with `.`
- follows a link given as the folder itself, and follows no link inside it
- sorts results by path within the scope
- treats a folder that does not exist as an error naming the path.

A file is read when its name ends in `.md`, in any case. A link, a pipe or
anything else that is not a regular file is passed over. A folder or a file that
cannot be read refuses the command as `io`, because a listing without it looks
like one with no such plan. A file that several paths lead to, such as through
two `plans` folders where one holds the other, is listed once, and each of its
paths below a folder is a name for it. It shows under the first of those paths
in order, and with several folders the plans are in the order of the paths they
show under, so the order of the folders changes nothing.

**Reason.** Plan homes gain subfolders: one per project, a `done/` folder for
finished plans, or a folder per user in a shared repository. When a search
covered one level only, a workspace whose plans folder was above those
subfolders found no plans, so it listed nothing and enforced no gate. Moving a
plan between folders does not change its IDs (ID-1), so a deep search has no
effect on identity.

The scope folder is often a link itself, so Ratchet follows it. It does not
follow links inside, because a link back up the tree could make the search loop
or list one plan twice.

A missing folder is an error because the likeliest cause is a typo, and an empty
list would look the same as a folder with no plans in it.

**Acceptance.**
- Plans at depths one, two and three are all listed.
- A plan under `.git/` or `.cache/` is not listed.
- A scope folder given as a link to a real folder lists the real folder's
  plans. A link inside it pointing at its own parent does not loop and adds
  nothing.
- `--dir ./missing` exits non-zero naming `./missing`.
- An existing folder with no plans lists nothing, says so, and says how to
  make a file a plan.

### DIS-3. A plan is named by path, by plan ID, or by a prefix, and an ambiguous name is refused

**Requirement.** Where a command takes a plan, it accepts, in this order:
1. a plan ID, such as `p-7c41e09a`
2. a path within the scope, with or without `.md`
3. a path from the working directory
4. a file name, with or without `.md`
5. a prefix of a path or file name within the scope.

The first kind with any match decides. Two plans with the one plan ID that was
given are copies of one plan, and are refused as `duplicate-plan-id` (ID-2).
For the third, any file that exists is a
match: one that is not a plan is refused as `not-a-plan` (FMT-1), and a plan
outside the scope is refused as `no-match`, saying that it is outside the scope.
Two or more matches of that kind are refused, listing each. When nothing
matches, the error shows the list command and at most five plans with the name
somewhere in their path.

Names match with their case, and the paths offered for a name with no match do
not need it. An empty name matches nothing. Output names a plan by its path
within the scope where that path means this plan alone, and else by its absolute
path.

**Reason.** A user types a short name, an agent copies a path, and another tool
stores a plan ID, and all three mean the same plan. An ambiguous name is refused
because acting on whichever match sorts first would be a silent wrong guess. A
plan ID is tried first because it is the only name that cannot match two plans
in a valid scope (ID-2).

**Acceptance.**
- `014` names `014-export.md` when no other plan starts with `014`.
- With `a/notes.md` and `b/notes.md` both plans, `notes` is refused naming
  both, and `a/notes` succeeds.
- A plan ID names its plan wherever the file is in the scope.
- An exact file name beats a prefix: `export` names `export.md` over
  `export-v2.md`.

## The `ratchet.json` file

### DIS-4. One file, `ratchet.json`, describes a workspace, a repository, or both

**Requirement.** Ratchet's settings live in JSON files named `ratchet.json`.
A file has these top-level keys, and each role has its own object:

| Key | Meaning |
| --- | --- |
| `version` | Required. The file's format version, an integer. This document defines 1. |
| `workspace` | Present when the file describes a workspace. Keys below. |
| `repository` | Present when the file describes the repository whose root holds it. Keys below. |
| `defaults` | Present only in the user's file, below. Keys below. |

| Key in `workspace` | Meaning |
| --- | --- |
| `repos` | An object mapping each repository name to a directory |
| `plans` | A list of folders that make up the default scope |
| `logs` | A folder for the output of each gate run (see [gates.md](gates.md), GATE-4), and for each run's log ([runs-and-executors.md](runs-and-executors.md), RUN-13). Files are named and pruned as GATE-16 says |
| `log_days` | How many days a log file is kept before it is removed. Defaults to 30 (GATE-16) |
| `name` | A label for this workspace in output. Defaults to the name of the file's folder. |
| `commits` | `user`, who is asked when the plan is finished, or `agent`, who commits at each step's close (see [agent-contract.md](agent-contract.md), AGC-8). Overrides the user's default. |
| `run` | Limits for runs, each optional: `attempts` (3), `operations` (200), `silence` (`"15m"`), `repeat_warn` (25), `repeat_stop` (50), `transport_retries` (3) and `context` (32768). See [runs-and-executors.md](runs-and-executors.md), RUN-7, RUN-8 and RUN-10 |
| `approval` | `eyeball` or `none`: whether a run confirms the plan's approval in Eyeball before it starts (see [eyeball-integration.md](eyeball-integration.md), EYE-4). Can turn the user's default on, never off. |

| Key in `repository` | Meaning |
| --- | --- |
| `setup` | Commands that prepare a fresh worktree of the repository (see [gates.md](gates.md), GATE-15) |
| `timeout` | The default timeout for gate commands in the repository (see [gates.md](gates.md), GATE-2) |
| `image` | The podman image a local run's container uses (see [runs-and-executors.md](runs-and-executors.md), RUN-11) |
| `network` | `true` gives a local run's container the network during attempts. Defaults to `false` (RUN-11) |

| Key in `defaults` | Meaning |
| --- | --- |
| `commits` | `user` or `agent`, as above, where the workspace file does not say |
| `approval` | `eyeball` or `none`: whether a run confirms approval in Eyeball. Either file can turn it on |

The user's file is `ratchet.json` under `$XDG_CONFIG_HOME/ratchet/`, or
`~/.config/ratchet/` when that variable is unset. It holds only `version` and
`defaults`, and a `workspace` or `repository` object in it is an error. A
`defaults` object in any other file is an error. A value in the workspace file
wins over the same value in `defaults`, except `approval`, which either file
can turn on and neither can turn off (EYE-4). A relative `XDG_CONFIG_HOME` is
ignored, as the XDG base directory specification says, and so is a relative
`HOME`.

A file with a `workspace` object is a workspace file. Ratchet reads the
`repository` object of the file at the root of each directory the workspace
maps a repository to. One file can hold both: a project with one repository
can keep a single `ratchet.json` at the repository's root, mapping
`{"app": "."}` and naming its setup. A `repository` object in a file that is
not at a mapped repository's root has no effect, and a check reports it.

A small file with both roles:

```json
{
  "version": 1,
  "workspace": { "repos": { "app": "." }, "plans": ["../specs/app"] },
  "repository": { "setup": ["npm ci"], "timeout": "30m" }
}
```

Paths are absolute, or relative to the file's folder. An unknown key at any
level is an error that gives the key, its object, and the nearest known key in
that object, or, for a key of another object, that object. A repository mapped
to a subfolder of a git work tree is an error too (DIS-6). A version higher than
the running Ratchet supports is refused with both numbers, and nothing else in
that file is reported.

A file is one JSON object in UTF-8 with no byte order mark, of at most 1 MiB.
Keys are matched with their case. A repeated key, `null`, a blank string and a
string holding NUL or half of a surrogate pair are errors. `log_days` is a whole
number from 0 to 100000. The numbers of `run` are whole numbers from 1 to
1000000000, and `transport_retries` may also be 0. `silence` and `timeout` are
times above zero with a unit, such as `90s`, as a gate's `timeout` is in a plan.

A file with any of these errors is refused whole, with the code
`bad-settings`, by every command that reads it except `ratchet check`, which
reports it.

A user's default belongs to the user, not to one checkout: a user who lets
agents commit in every cloud session should not have to say so in each
workspace. The workspace value still wins, so one project can keep stricter
review than the rest.

**Reason.** The workspace file holds the mapping because directories differ
between two checkouts of one plan. For example, a plan names `api`. In a user's
clone `api` is `~/src/api`, and in an agent's workspace it is a worktree beside
the plan home. The plan is the same in both.

*One object per role.* A reader can see which settings belong to which role, and
Ratchet identifies a role by whether its object is present, not by a list of
keys. The cost is one more level of nesting in a file often written by hand.

*A small, strict format.* The file has several writers: a user by hand, a
command, and other tools such as Boss. Each of them can write a small, versioned
format correctly. Unknown keys are errors for the same reason as in front matter
(FMT-2). If Ratchet ignored a misspelled `repos`, no gate would have a directory
and no message would say why.

*One file name.* There is one file to find and one format to learn. In a project
with one repository, the workspace and the repository are the same folder, so
one file serves both. That file is committed with the code, so its `repos` and
`plans` paths must be relative and correct in every checkout, as `{"app": "."}`
is. Where a path differs between checkouts, such as a plan home in a different
place for each user, the `workspace` object goes in a `ratchet.json` one folder
up. The repository's own file then keeps only its `repository` object.

*Effect on gate reuse.* A committed file is part of the repository's tree, so
editing it changes the fingerprint and ends the reuse of the repository's gate
passes (GATE-7). That is correct when `setup` or `timeout` changed. It would be
a silent loss if a tool rewrote the file to add a mapping, so the commands in
DIS-7 never write a tracked file. A `logs` folder inside a repository changes
the fingerprint on every gate run unless git ignores it, so the check command
reports one that is not ignored.

**Acceptance.**
- `{"version": 1, "workspace": {"repos": {"api": "../api"}}}` maps `api` to
  the `api` folder beside the file's folder.
- The example file above, at a repository's root, acts as both the workspace
  file and that repository's file.
- A `repository` object in a workspace file that is not at a mapped
  repository's root is reported by the check command, and changes nothing.
- `{"version": 1, "workspace": {"repo": {}}}` is refused, suggesting `repos`.
- `{"version": 1, "setup": ["npm ci"]}` is refused, saying `setup` belongs in
  `repository`.
- `{"version": 2}` read by a Ratchet that supports 1 is refused naming both.
- A test checks these tables against the parser's key lists.
- With `"commits": "agent"` in the user's file and no `commits` in the
  workspace file, the setting is `agent`. With `"commits": "user"` added to
  the workspace file, it is `user`.
- A `defaults` object in a workspace file is refused, and so is a `workspace`
  object in the user's file.

**Rejected.**
- **Paths in the plan's front matter.** They would be right in one checkout and
  wrong in every other.
- **A machine-wide list of repositories.** Two workspaces on one machine, such
  as two agents' worktrees of the same repository, need one name to mean
  different directories.
- **All keys at the top level, with the role read from which keys are present.**
  This removes a level of nesting, but a reader has to know which key belongs to
  which role. A list in the parser would decide a new key's role, instead of its
  position in the file.
- **Separate file names for the workspace and the repository.** A project with
  one repository would keep two Ratchet files in one folder for one purpose.
  Using one file name costs two rules in DIS-5: the search passes over a file
  with no `workspace` object, and it takes the outermost workspace file so that
  a repository's own mapping never hides the workspace around it.
- **Taking each repository from a directory of the same name beside the plan
  home.** This is a guess. It fails for every layout that does not match, and
  the error is about a missing directory instead of a missing mapping.

### DIS-5. Ratchet searches for the workspace file from the working directory upward

**Requirement.** `--workspace <file>` names the workspace file. Without it,
Ratchet looks for a `ratchet.json` with a `workspace` object in the working
directory and in each parent. The last directory it checks is the parent of the
root of the enclosing git work tree. It takes the outermost file found. A
`ratchet.json` with no `workspace` object, such as a repository's own file, is
passed over. Outside any git work tree, only the working directory is checked.
Links in the working directory's path are resolved first. A `ratchet.json` that
is a link is read where it is found, so its paths are relative to the folder
holding the link.

A directory is the root of a git work tree when it holds a `.git` file, as a
linked work tree and a submodule do, or a `.git` folder with a `HEAD` in it. Git
passes over a `.git` folder with no `HEAD`, such as an empty one, and over one
that cannot be searched, such as another user's.

Ratchet reads the candidates from the outermost inward, and stops at the first
with a `workspace` object. A file it reads that has an error refuses the command
as DIS-4 says, and so does one that cannot be read, is not a regular file or is
a link to nothing, as `io`. Passing over such a file would let an outer file
with a misspelled `workspace` key give way to an inner one with another
mapping. A file named by `--workspace` with no `workspace` object is refused as
`bad-settings`.

The outermost file wins so that a repository whose own `ratchet.json` maps
`{"app": "."}`, which lets it work alone, still joins a workspace of several
repositories when it sits inside one. The cost is the reverse case: a
`ratchet.json` with a `workspace` object one folder above a repository that was
meant to work alone replaces the repository's own mapping. Ratchet names the
file it used in its output, and `--workspace` picks the other one.

The workspace file is found from where the command runs, not from where the
plan is. A `--plan` or `--dir` scope changes which plans are read, and still
takes its repositories from the workspace file.

**Reason.** A common layout has the repositories and the plan home side by side
in one folder that also holds the workspace file. A command run inside any of
the repositories then finds the file one level above that repository's root. The
search stops there so that it never uses an unrelated file from further up, such
as one in the home directory. The root of a worktree counts as a work tree root,
so an agent working there finds the file beside its worktrees.

The working directory decides the workspace because one plan is worked from
several places, and a command should use the directories of the place it runs
in.

**Acceptance.**
- With a `workspace` object in `w/ratchet.json`, and only a `repository`
  object in `w/api/ratchet.json`, a command run in `w/api` finds
  `w/ratchet.json`.
- With a `workspace` object in both `w/ratchet.json` and
  `w/api/ratchet.json`, a command run in `w/api` uses `w/ratchet.json`, and
  with `--workspace w/api/ratchet.json` uses the inner one.
- With `w/ratchet.json`, `w/api/.git` and `w/web/.git`, a command
  run in `w/api/internal` finds `w/ratchet.json`.
- With a `ratchet.json` in the home directory and a repository two
  levels below it, a command run in that repository does not find it.
- A command run in a git worktree of `w/api` placed at `w/api-2` finds
  `w/ratchet.json`.
- A command run with `--dir` naming a plan home elsewhere runs a plan's gates
  in the directories that `w/ratchet.json` maps.

### DIS-6. A gate runs in the directory its repository maps to, however the scope was found

**Requirement.** A gate with `repo: api` and `dir: sub` runs in the `sub`
folder of the directory the workspace maps `api` to. It never depends on
whether the scope came from `--plan`, `--dir` or the workspace file, or on the
working directory.

A run is refused when any gate, `files` or `reads` path of the plan names a
repository the workspace does not map (RUN-1). Outside a run, when a gate names
a repository the workspace does not map, or there is no workspace file, the
step's gates are unknown, as in FMT-10: its todos can be worked, but Ratchet
refuses its close, and the error names the repository, the workspace file
Ratchet looked for, and the command that adds a mapping. A missing mapped
directory is the same kind of error, and names the directory, and so is a mapped
path that is not a directory or cannot be read. A `dir` that climbs out of the
repository, by `..` or by a link, is an error. Each part of `dir` that exists is
resolved in turn, so a link that leaves the repository is an error even above a
part that is missing or one that leads back in, and so is a link to nothing.
`..` goes up from where the parts before it lead, and after a part that is
missing it is an error. A gate written in a plan has its `dir` cleaned as text
first (GATE-1), so `out/..` there is `.` even when `out` is a link. The gate
still cannot leave the repository, because the cleaned path is what is resolved.

If the `dir` folder is missing when its gate is about to run, that command fails
before it starts, and the error names the directory and the repository it was
looked for in. It is not a finding of `ratchet check`, because a step may create
the directory its own gate runs in.

A mapped directory inside a git work tree must be the work tree's root. One that
maps to a subfolder is an error in the settings file (DIS-4), and the message
names the root to map and the `dir` a gate would use. A linked worktree and a
submodule each have a root of their own.

A mapped directory outside any git work tree is allowed in a session, and a run
is refused there (RUN-1). Its gates run, and their passes are never reused,
because reuse needs a fingerprint of the repository's files (see
[gates.md](gates.md)). Listing a plan says which gates cannot be reused and why.

**Reason.** Where a gate's directory depended on how the plans were found, it
was not always the same folder. It was the folder above the repositories in one
case, and the root of the repository holding the plans in another. A gate
written for one layout therefore ran in the wrong folder under the other. In one
checkout of several repositories, a close failed because `dir` resolved inside
the plans repository. When the directory depends only on the named repository, a
gate has one meaning.

A repository maps to a root because the fingerprint, the commit, the scope check
and the container's mounts all cover a whole work tree. With a subfolder, each
would need its own rule for the files outside it. The cost is longer paths in
`files` for a project inside a large repository.

A directory outside git is allowed in a session because a gate there still
proves something each time it runs. It loses only reuse, which saves time and
never decides a close. A run needs git to find what the executor changed, and
creating a repository is cheap.

**Acceptance.**
- One plan and one workspace file give the same gate directory under
  `--plan`, under `--dir`, and from the workspace's `plans`, run from three
  different working directories.
- A plan naming `repos: [api, web]` in a workspace mapping only `api` lists
  normally, lets a todo in a `web` step be started, and refuses that step's
  close, naming `web` and the workspace file.
- `dir: ../web` on an `api` gate is refused.
- A gate with `dir: build` that the step creates passes `ratchet check` before
  the step starts, and runs once the folder exists. Run before then, it fails
  naming `build` and the repository.
- A gate in a plan with no workspace file is refused at close, naming the
  command that writes one. Listing and starting todos in that plan succeed.
- `{"app": "backend"}`, where `backend` is a subfolder of a git work tree, is
  refused by `ratchet workspace map` and reported by `ratchet check`, naming the
  root.
- A run on a plan whose repository maps to a folder outside git, or to a
  repository with no commit, is refused as `not-in-git`.
- A gate whose repository maps to a folder outside git runs on every close,
  and listing the plan says its pass will not be reused.

**Rejected.** Refusing a mapped directory outside git in a session: the user
would learn of the problem when writing the workspace file instead of at the
first close, but Ratchet would refuse a gate that works, only to protect an
optimization.

### DIS-7. A command writes the workspace file, and checks it

**Requirement.** These commands write settings files:

| Command | Writes |
| --- | --- |
| `ratchet workspace init` | A new workspace file |
| `ratchet workspace map <repo> <dir>` | A repository mapping, added or changed |
| `ratchet workspace plans <folder>` | A plans folder |
| `ratchet workspace commits <user\|agent>` | `commits` |
| `ratchet workspace approval <eyeball\|none>` | `approval` |

The last two write the workspace file. With `--global` they write the user's
file instead, and create it when it is missing (DIS-4).

Each command checks what it writes:
- Each mapped directory and each plans folder must exist.
- A mapped directory inside a git work tree must be its root (DIS-6).
- A mapped directory outside git gets a warning that its gate passes will not be
  reused and that a run will be refused.

None of them writes a `ratchet.json` that git tracks. Asked to, the command
refuses. It prints the change for the user to commit, and names the folder
above as the place for a `workspace` object that is not meant to be
committed.

When `ratchet workspace init` would put the file inside a git work tree, it
says the file will show as untracked. It prints the line that would keep the
file out of `git status`, and does not write that line.

`ratchet check` reports every problem in an existing workspace file, and
changes nothing. It also reports a `logs` folder inside a git work tree that
git does not ignore.

**Reason.** One earlier scope file had no command to write it. In nine projects
it was typed by hand, and each one also needed its own git exclusion for it, so
a fresh clone did not have it. With a command that writes and checks the file,
nobody has to remember the format, and a mistake gives a clear error.

The file is usually not committed, because its paths are right on only one
machine. The repository's owner decides whether to keep it out of the
repository's status, so Ratchet prints the line and does not change the
repository.

**Acceptance.**
- The creating command, run in an empty folder, writes a file that a check
  then passes.
- Adding a mapping to a missing directory is refused, and the file is unchanged.
- The check command on a file with two bad mappings reports both.
- Creating the file inside a git work tree prints the exclusion line and
  leaves `.git/info/exclude` unchanged.
- Adding a mapping to a tracked `ratchet.json` is refused, prints the change,
  and leaves the file unchanged.
- A check of a file whose `logs` is a folder inside a repository that git
  does not ignore reports it.

**Rejected.** Requiring a tracked workspace file in each repository: every
repository that uses Ratchet would get a change nobody asked for, and absolute
paths in the file would be wrong on every other machine. A repository may still
commit one by choice (DIS-4), and its owner then edits it like any other
committed file.

## What follows from this

- The same plan file read from two workspaces has the same IDs, because IDs
  depend only on the plan ID and the text (see [ids.md](ids.md)).
- A plan whose `depends_on` names another plan is resolved within the scope.
  With `--plan`, that scope is the workspace's `plans` folders when a workspace
  file lists any, and else the plan's own folder. Neither is read for a plan
  with no `depends_on` entry (see
  [ordering.md](ordering.md)). The other plans are read only for this: no name
  reaches them. One with the ID of the plan `--plan` names is left out, since it
  is likely the same plan in another checkout. A folder or a file among them
  that cannot be read is a warning, and a missing `plans` folder is still an
  error.
- A workspace cannot declare that its branches already contain other plans'
  unmerged work. It does not need to, because a dependency is met once its work
  is done, merged or not (ORD-9).
- Ratchet keeps no state outside the plan files, the run logs and gate logs in
  `logs`, and lock files in the machine state folder
  ([concurrency.md](concurrency.md), CON-8). The user's `ratchet.json` holds
  settings only. The one thing in Ratchet's data folder is the Claude Code
  plugin that `ratchet install` writes (AGC-18), which holds no state. A folder
  of plans with nothing set up works for everything except gates.
