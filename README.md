# gh-mate

`gh mate` is a GitHub CLI extension that guides developers through the Gitflow branch lifecycle.

**Status:** first implementation. The local commands below work. The GitHub Action that runs `gh mate check` in CI and
branch protection were tried on github.com. GitHub Enterprise is not verified.

## Install

It needs `git` and an authenticated `gh`. Install the binary of the latest release:

```sh
gh extension install ferdonof/gh-mate
gh extension upgrade mate
```

To build from a clone instead, you also need the Go version declared in `go.mod`:

```sh
go build -o gh-mate .
gh extension install .
```

`gh mate` pushes with your `git` credentials; `gh auth setup-git` makes `git` use the `gh` session.

## Usage

Register each clone once with the account it must use. Every other command refuses to run until then, and checks on
each run that the active `gh` account is the registered one.

It also refuses a clone whose `origin` pushes somewhere else than it fetches from. The push URL must name the same
host, owner and repository, so an SSH host alias or `ssh.github.com` as push URL of an HTTPS clone is refused too.

```sh
gh mate init --login <account>
gh mate start feature/create login system
gh mate status
gh mate ready
gh mate finish
```

| Command | What it does |
|---|---|
| `init [--login <account>] [--develop] [--hook] [--conventional] [--ci] [--protect]` | Registers the clone and offers the repository setup |
| `start [<type> <name in words>] [--title <title>] [--branch-only] [--no-interactive] [--dry-run] [--json]` | Creates the branch and its draft PR; types are `feature`, `bugfix`, `chore` and `hotfix` |
| `start hotfix [<service>] <name in words>` | Starts a hotfix and writes its changelog section; the service is for monorepos |
| `start support [<service>] <line>` | Publishes `support/<line>` (a maintenance line, like `1.2`) from the latest tag of that line; it opens no PR and does not touch your clone |
| `start release [<service>] <major\|minor\|patch\|auto>` | Starts a release, computing the version and the changelog; `auto` takes the increment from the merged PRs |
| `update [--rebase\|--merge] [--dry-run] [--json]` | Brings the target branch in: rebase while draft, merge once ready; a conflict only in the changelog section of a release or hotfix is resolved by writing the section again |
| `status [--json]` | Shows the branch, its PR, checks, missing required checks, review and position; read only; `--json` prints it as one JSON document |
| `ready [--pr <n>] [--dry-run] [--json]` | Marks the draft PR ready for review; `--json` prints the result as one JSON document |
| `dashboard` | Lists your branches and PRs with state, checks and review, and runs `ready`, `update`, `finish` or `abort` on them |
| `check [--pr <n>] [--json]` | Validates a PR against the branch model; `--json` prints the result as one JSON document |
| `finish [--pr <n>] [--unreviewed] [--no-checks] [--auto [--timeout <d>]] [--major\|--minor\|--patch\|--no-bump] [--dry-run] [--json]` | Merges a PR that passes the checks, cleans up and tags releases and hotfixes; `--auto` waits for them first; the other flags say how much the merge moves the version; `--json` prints what was done as one JSON document |
| `abort [--yes] [--dry-run] [--json]` | Closes the PR and deletes the current branch, after asking; `--json` prints what was done as one JSON document |
| `cleanup [--yes] [--dry-run] [--json]` | Deletes local branches whose PR is merged or closed, after asking; `--json` prints what was deleted and kept as one JSON document |
| `tag [--pr <n>] [--dry-run] [--json]` | Tags a merged release or hotfix, publishes the GitHub Release and opens the sync PR; `--json` prints what was done as one JSON document |
| `commands [action] [--json]` | Lists every action with its parameters: each flag, its type, default and meaning; `--json` prints the same as one JSON document |
| `commit-msg <file>` | For git's `commit-msg` hook: refuses direct commits on main, master or develop, and applies the commit convention |

Write the name in words: `gh mate start feature/create login system` makes the branch `feature/create-login-system` and a
draft PR titled "Create login system". Accents are dropped from the branch, and a long branch name is cut at a word.
`--branch-only` creates just the local branch; run the same command without it to open the PR. Quote a name that has
characters your shell reads. Run `gh mate <command> --help` for the details.

In a terminal, `gh mate start` asks for what is missing: the type, the name (showing the branch as you type) and, for a
release, the service and the increment (showing the version). For a hotfix in a monorepo it asks the service before the
name. Esc or Ctrl-C cancels and changes nothing. With `--no-interactive`, or outside a terminal, a missing argument is
an error.

A branch that another git worktree has checked out cannot be switched to or deleted. `start` and `abort` refuse before
they change anything and say which worktree holds the branch; `cleanup` keeps such a branch and deletes the rest; `finish`
leaves the clone where it is, or keeps the local branch, and says why. A new branch always starts from `origin/<base>`.

`--dry-run` shows what `start`, `finish`, `abort`, `cleanup`, `ready`, `update` or `tag` would do. It writes nothing to GitHub or origin and leaves
your branches and files as they are; it may `git fetch`. It stops where the real run would refuse up front, but it never
asks for confirmation, and what only shows while writing is not simulated (building the changelog).

### JSON for scripts, CI and agents

`gh mate status --json`, `gh mate check --json`, `gh mate ready --json`, `gh mate finish --json`, `gh mate abort --json`, `gh mate update --json`, `gh mate tag --json`, `gh mate start --json`, `gh mate cleanup --json` and `gh mate commands --json` print one JSON document on stdout. If anything cannot be read it prints nothing there and exits
with an error, so a half document never passes for a whole one; notes go to stderr. The text of `gh mate status` is the
same as ever.

```json
{
  "schema": 1,
  "branch": { "name": "feature/create-login", "type": "feature", "base": "develop", "target": "develop" },
  "pull_request": { "number": 7, "state": "ready", "url": "https://github.com/acme/demo/pull/7", "base": "develop" },
  "checks": { "passed": 1, "failed": 0, "running": 0, "items": [{ "name": "build", "state": "passed" }], "missing": [] },
  "review": { "approvals": 1, "changes_requested_by": [] },
  "position": { "ahead": 1, "behind": 0 },
  "tag": null,
  "warnings": []
}
```

- `pull_request.state` is `draft`, `ready` or `merged`. `branch.base` is `null` when CI creates the branch.
- A key never disappears: a part that is unknown is `null` (no PR, no fetch, a merged PR has no checks), and the lists are
  empty, never `null`. `tag` is only set for a merged release or hotfix.
- A check's `state` is `passed`, `running` or the conclusion GitHub reported (`failure`, `cancelled`...).
- Text that comes from outside (branch, check names, logins) has its control characters replaced by `?`.
- `schema` changes only when a key is renamed or removed. Adding a key does not change it, so read the keys you need and
  ignore the rest.

`check --json` is the one to use in a script that gates a merge. A rule that fails is a result, not a failed read, so
the document is printed with `"ok": false` **and** the command exits with an error, as the text version does; read the
exit code to gate, and the document to know why. If something cannot be read (the API, `.gh-mate`, the PR) stdout stays
empty and the command fails, so an empty stdout is never an `ok`.

```json
{
  "schema": 1,
  "pull_request": { "number": 7, "head": "release/billing-1.5.0", "base": "main" },
  "ok": false,
  "violations": [{ "rule": "stale-version", "message": "..." }]
}
```

`violations` is `[]` when `ok` is true, and each `rule` is the name `gh mate check` prints in brackets.

`ready --json` says what it did: `{"schema": 1, "pull_request": {"number", "head", "base", "url"}, "action": "marked_ready", "ready": true}`.
`action` is `marked_ready`, `already_ready` or, with `--dry-run`, `would_mark_ready` (and then `ready` is `false`, because nothing
was changed).

`finish --json` keeps stdout for the document and sends the progress text to stderr:

```json
{
  "schema": 1,
  "pull_request": { "number": 7, "head": "release/billing-1.5.0", "base": "main", "url": "https://github.com/..." },
  "merged": true,
  "dry_run": false,
  "merge_method": "merge",
  "release_impact": { "level": null, "label_written": false },
  "remote_branch_deleted": true,
  "tag": "billing/1.5.0",
  "local": { "on_target": true, "branch_deleted": true },
  "warnings": []
}
```

If `finish` stops before the merge (a check is missing, the PR is a draft, a flag contradicts a label) stdout stays empty and
it exits with an error; what is missing is on stderr. Once the PR is merged the document is always printed, because the
merge is never undone: `warnings` says what is left (a remote branch that was kept, for example), and a tag that failed is
also an error, with `tag` as `null` and the command to run in `warnings`. `release_impact.level` is `null` for a release or a hotfix.
With `--dry-run`, `merged` is `false` and `dry_run` is `true`.

`abort --json` and `update --json` follow the same rule as `finish --json`: stdout holds the document, the progress (and the
question of `abort`, which still needs `--yes` without a terminal) goes to stderr, and a failure before anything changed prints nothing.

```json
{ "schema": 1, "dry_run": false, "branch": "feature/login", "base": "develop",
  "pull_request": { "number": 7, "url": "https://github.com/..." }, "pr_closed": true, "unpushed_commits": 0,
  "remote_branch_deleted": true, "local_branch_deleted": true, "warnings": [] }
```

`abort` prints the document above even when a step fails after the PR was closed; then `warnings` says what is left and the
exit code says it failed. `pull_request` is `null` when the branch had no open PR. `update` prints
`{"schema": 1, "dry_run": false, "branch", "target", "action", "unpushed", "warnings"}`, where `action` is `up_to_date`,
`rebased`, `merged`, or `would_rebase` and `would_merge` with `--dry-run`, and `unpushed` says the branch has commits origin
does not. A conflict is an error that says how to go on, with nothing on stdout.

`tag --json` prints `{"schema": 1, "dry_run", "pull_request": {"number", "head", "base", "url"}, "tag", "tag_created",
"github_release", "sync_pr": {"number", "url", "merged"}, "pending", "warnings"}`. `github_release` is `created`, `existed` or
`null`, and `sync_pr` is `null` until that step is reached. With `--dry-run`, `pending` lists what would still be done, in order
(`tag`, `github_release`, `sync_pr`), and nothing is written; after a real run it is `[]`. A step that fails after the tag or the
release was created still prints the document, with the exit code and `warnings` saying how to finish (run `gh mate tag` again).
A PR that is not merged, a stale version and the like print nothing on stdout.

`cleanup --json` prints `{"schema": 1, "dry_run", "branches": [{"branch", "pull_request", "state", "deleted"}], "kept":
[{"branch", "reason"}], "warnings"}`, where `state` is `merged` or `closed`; without a terminal it still needs `--yes`.
`commands --json` prints `{"schema": 1, "actions": [{"name", "usage", "description", "flags": [{"name", "type",
"default", "description"}]}]}`.

`start --json` prints `{"schema": 1, "dry_run", "kind", "branch", "base", "target", "branch_only", "resumed", "pull_request":
{"number", "url", "draft", "created"}, "version", "previous_tag", "service", "auto_reason", "warnings"}`. `resumed` says that
the branch already existed and `pull_request.created` that this run opened the PR; `pull_request` is `null` with `--branch-only`,
in a dry run (where `resumed` is `null` too) and when the PR could not be opened. `version`, `previous_tag`, `service` and
`auto_reason` are for a release or a hotfix and `null` otherwise; `warnings` holds the notes about the changelog. Once the branch
exists the document is printed even if a later step fails, with the exit code saying it failed and `warnings` saying how to
finish (run the same command again); a stop before that prints nothing on stdout. The interactive form, if it asks, asks on stderr.

### Dashboard

`gh mate dashboard` lists the local branches of the model and your open PRs in the repository. It needs a terminal.

| Key | Action |
|---|---|
| up / down, `k` / `j` | Move |
| `r` | `ready` on the selected PR |
| `u` | `update`, only on the checked-out branch |
| `f` | `finish` on the selected PR, after a `y` |
| `a` | `abort`, only on the checked-out branch, after a `y` and the command's own question |
| `g` | Read the list again |
| `q`, Esc, Ctrl-C | Quit |

A key runs the real command, with its checks and output; press Enter to go back to the list. `--unreviewed`,
`--no-checks` and `--yes` are never passed for you. What cannot be read is shown as an error.

### Versions and releases

Each PR says, when it is merged, how much it moves the version of the next release; the release then takes the highest.

| Branch | Moves, unless told otherwise |
|---|---|
| `feature` | minor |
| `bugfix`, `hotfix` | patch |
| `chore` (and documentation, which goes as a chore) | nothing |

- `gh mate finish --major`, `--minor`, `--patch` or `--no-bump` overrides that for a `feature`, `bugfix` or `chore` PR. At most
  one; on a `hotfix` or `release` PR it is an error. The PR gets the label `bump/major`, `bump/minor`, `bump/patch` or
  `bump/none` before it is merged, and nothing is merged if the label cannot be written. A flag that contradicts a `bump/*`
  label the PR already has is refused: remove that label first.
- Without a flag `finish` never fails and writes nothing: it says `Release impact: minor (the default of a feature branch; ...)`,
  and the default is applied when the release is made. A PR merged some other way (the web page) counts the same.
- `gh mate start release [<service>] auto` takes the highest of the PRs merged into `develop` since the latest tag, the ones
  the changelog will list (in a monorepo, those of the service). It says what it decided before it creates anything, for
  example `auto: minor (5 PRs since billing/1.4.0: 0 major, 2 minor, 1 patch, 2 none)`. If nothing moves the version it fails
  and creates nothing. `major`, `minor` and `patch` work as ever, and `--dry-run` shows the version `auto` would make.
- Only the four exact labels count; any other `bump/...` label is ignored, and with several the highest wins.
- A release is a PR: if the increment is not the one you meant, `gh mate abort` closes it and deletes its branch, and you
  run `gh mate start release` again.
- A release PR is titled `RELEASE v1.5.0`, or `RELEASE billing v1.5.0` in a monorepo, unless you pass `--title`.

### Support lines

A `support/<line>` branch (`support/1.2`, or `support/billing-1.2` in a monorepo) keeps an old version alive. `gh mate start support 1.2`
publishes it on origin at the commit of the latest tag `1.2.*` (`billing/1.2.*` for a service) and nothing else: no PR, no local
branch, your clone is not touched. Running it again keeps the branch as it is, as long as it holds that tag. The line is `MAJOR.MINOR`;
without a tag of that line there is nothing to cut it from, and it stops.

A fix for a line is a hotfix started with `--on`: `gh mate start hotfix --on support/1.2 fix totals` is cut from origin's
`support/1.2`, its PR goes into it, and its version is the next patch of that line (`1.2.x`), never of the latest tag of the
repository. If the line does not exist yet, it says how to create it. A hotfix PR into `support/*` is a valid PR for `check`
(only a hotfix may go there, and of the service of that line), and `status`, `update` and `abort` follow the line, not `main`.
`finish` merges the hotfix into the line, stays on the line, and `tag` tags it with the next patch of that line and publishes
its GitHub Release, which does **not** become the latest one of the repository. It opens **no** sync PR: taking the fix to `develop` and `main` is yours, and it says so.

The line carries the CI check of the tag it was cut from. A version older than v0.12.0 rejects a hotfix into a line
(`[target]`): update the pin of the action in the first hotfix PR. `start support` reminds you.

### Changelog and monorepos

There is one `CHANGELOG.md`, at the repository root, with a section per version (`## billing 1.5.0 - 2026-12-06`).
`start release` and `start hotfix` commit it on their branch, so it is reviewed with the PR, and `tag` uses the section
as the release notes.

A monorepo lists its services in `.gh-mate` and can declare the folder of each one:

```ini
[services]
    list = billing mailController

[service "billing"]
    path = services/billing

[service "mailController"]
    path = services/mail
```

- A release of a service lists the PRs that touch its folder, plus those that touch no declared folder. A service with
  no `path` gets every PR.
- A folder is a relative path made of letters, digits, `.`, `_` and `-`, separated by `/`, with no `.` or `..` part and
  no trailing `/`. Each service has at most one.
- A hotfix lists its own PR under the next patch version. A service with no tag yet gets no section.
- With several services, `gh mate start hotfix billing fix totals` labels the PR `service/billing`. `check` requires
  exactly one such label and `tag` reads it.
- GitHub lists at most 3000 files of a PR. A release of a service with a folder stops at such a PR: write the section on
  the release branch, commit it and run the command again.

### Coming from `gh flow`

The extension was called `gh flow`. Nothing of the old name is read, and a leftover configuration is refused rather than
ignored:

- Rename `.gh-flow` to `.gh-mate`, and its `[flow]` section to `[mate]`, in a pull request merged on GitHub: until the
  target branch has the new file, `check` and `finish` refuse it. If the check is required, lift the requirement for it.
- In each clone, run `gh mate init` again, and delete the old `commit-msg` hook before installing the new one.

### Repository setup

After registering, `init` offers each step that is missing. In a terminal it asks; elsewhere pass the flag.

| Flag | What it does |
|---|---|
| `--develop` | Creates `develop` on origin from `main` or `master`. An existing `develop` is never moved |
| `--hook` | Installs the `commit-msg` hook in the clone. Skipped when `core.hooksPath` is set |
| `--conventional` | Requires Conventional Commits, in `.gh-mate` |
| `--ci` | Adds `.github/workflows/gitflow.yml`, pinned to the commit `gh mate` was built from. Not on a public repository while `gh-mate` is private: the check could not run |
| `--protect` | Protects the main branch and `develop` on GitHub: pull request required, administrators included |

The workflow and `.gh-mate` reach the main branch with a release. Until one does, a hotfix pull request into it is not
checked.

`--protect` also requires the check, but only on a branch that already carries the workflow exactly as `init` writes it,
and only if that workflow has already passed in the repository. While `gh-mate` is private, a public repository cannot
use its action, so `init` does not add the workflow there.
A rule is never changed afterwards: once the check passes, require `check` in the rule yourself. Private repositories need a paid GitHub plan; where GitHub refuses, `init` says
the rules are advisory only. Without a protection that requires the check, nothing stops a merge that breaks the model.

An existing hook, workflow or protection rule is never replaced. The files it writes reach the repository through a pull request.

### Conventional Commits (optional)

Declare it in `.gh-mate`:

```ini
[commits]
    convention = conventional
```

- Commits are `type(scope)!: description`, with any type: a feature branch may hold `test:` and `docs:` commits.
- The PR title of a feature, bugfix, chore or hotfix starts with the prefix of its type (`feat`, `fix`, `chore`,
  `fix`). `start` writes it, and `finish` uses the title as the squash message.
- `check` validates the title and the commits of those PRs. Releases and sync PRs are merged, and are not checked.
- Locally, `gh mate init --hook` installs this `commit-msg` hook:

  ```sh
  #!/bin/sh
  exec gh mate commit-msg "$1"
  ```

`finish` merges nothing, and lists what is missing, when the PR is a draft or breaks the branch model, a check failed
or is still running, it has conflicts with its target (solve them with `gh mate update`), somebody requested changes, or:

- the head commit has no check at all, which is also how it looks before CI starts. Pass `--no-checks` if the
  repository has no CI.
- there is no approving review of the head commit by an owner, member or collaborator. An approval given before the
  last push, or by anyone else, does not count. Pass `--unreviewed` if the repository does not require one.

Every check that the target branch requires, by branch protection or by a repository or organization ruleset, must
also be on the head commit and have passed. A required check bound to a GitHub App counts only when that app reports
it, as a check run or as a commit status. If the rules cannot be read, nothing is merged; a private repository whose plan has no branch rules has none.
Required *workflows* of a ruleset are not matched by name: GitHub enforces them. `status` lists the required checks
that are missing or have not passed.

`start` fills the PR with the repository's `pull_request_template.md`, and does not resume a branch that was created
from the other base. A hotfix that another release or hotfix overtook is refused until `start` is run again, which
moves its changelog section to the next version.

`finish --auto` waits while the only things in the way are checks that are running or have not shown up, then finishes
as usual. It stops at once for anything else, and merges nothing if the PR gets a new commit, changes its base or is
closed. It waits in your terminal, at most `--timeout` (30 minutes by default).

Neither flag skips a failed, running or required check, or a requested change.

## Check pull requests in CI

Add a workflow to the repository to validate, and make its job a required check. Pin the action to a full commit SHA.

```yaml
name: gitflow
on:
  pull_request:
    types: [opened, edited, reopened, synchronize, labeled, unlabeled, ready_for_review]

permissions:
  contents: read
  pull-requests: read

jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: ferdonof/gh-mate@<commit-sha>
```

No checkout is needed: the action reads the pull request and `.gh-mate` through the API. While this repository is
private, only private repositories allowed under its Settings → Actions → General → Access can use the action. If the
repository restricts which actions may run, allow the ones created by GitHub: the action uses `actions/setup-go`. A workflow file can be
changed by the pull request it validates; see [design §4](docs/gh-mate-design.en.md#single-source-of-truth).

## Documents

| Document | English | Spanish |
|---|---|---|
| Tool design | [docs/gh-mate-design.en.md](docs/gh-mate-design.en.md) | [docs/gh-mate-design.es.md](docs/gh-mate-design.es.md) |

## Development

After cloning, enable the security gate once: `scripts/install-hooks.sh`. It runs `scripts/check.sh`
(format, vet, staticcheck, gosec, govulncheck, module verification, secrets scan, race tests) before every commit and
push. The `security gate` workflow runs it again on GitHub.

To publish a release, tag a commit of `main` as `vX.Y.Z` and push the tag. The `release` workflow runs the gate,
builds the binaries for Linux, macOS and Windows and creates the GitHub Release.

## License

MIT, see [LICENSE](LICENSE).
