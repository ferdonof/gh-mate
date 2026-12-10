# `gh mate`: branch lifecycle tool, design

As of 2026-12-08. **Implemented in part:** the implementation status notes say what is built and what is pending.

## 1. Goal

Give developers one command per step of the Gitflow branch lifecycle: create the branch, open a draft PR,
keep it up to date, merge it and clean up. The tool infers the base branch, PR target, merge strategy and
labels from the **branch type**. The user only provides the type and a name.

**Users:** developers who follow Gitflow on GitHub.

### Non-goals

- **Enforcing the model on its own.** Gitflow is kept in place by two parts, and both are in scope:
    - **`gh mate` (client) guides.** It makes the right path the easy one. It can be bypassed with plain `git`, so on its own it cannot force anything.
    - **GHE (server) enforces.** Rulesets and required checks apply to every developer, whether they use the tool or not.
- **Deploying.** That is the job of each project's deploy workflows. `gh mate` only leaves the tag and the GitHub Release ready as the entry point for the deploy.

## 2. Requirements

| ID | Requirement |
|---|---|
| R1 | Create the branch with a user-given name, push it, and open a **draft PR** in the user's name |
| R2 | Infer the base branch, PR target, merge strategy, labels and PR title prefix from the branch type |
| R3 | Leave the user on the new branch locally, tracking the remote |
| R4 | Manage the whole lifecycle: start, status, update, ready, finish, tag, abort, cleanup |
| R5 | Be idempotent: re-running a command after a partial failure completes it without duplicating anything |
| R6 | Work against any GitHub host (GitHub Enterprise or `github.com`, organization or personal account) with the user's existing `gh` login, and store no credentials |
| R7 | Apply a single Gitflow model, fixed in the code; each repository only sets parameters (§4) |
| R8 | Validate PRs in CI with the same binary (`gh mate check`), so the client and the server never disagree |
| R9 | When a `release/*` or `hotfix/*` finishes, create the semver tag `<service>/<version>` on the commit merged into the main branch, and the GitHub Release, leaving everything ready for the deploy |
| R10 | Keep a `CHANGELOG.md` with the branches that reach production in each version |
| R11 | Register each clone with the GitHub account it must use, and refuse to run if the active `gh` account is not that one, so a user with several accounts is not confused |

## 3. Architecture

- **Form:** a precompiled `gh` CLI extension (`gh mate …`) written in **Go**. GitHub requires the extension repository to be named `gh-mate`.
- **Libraries:**

    | Need | Library |
    |---|---|
    | Subcommands and flags | `spf13/cobra` |
    | GitHub/GHE API, auth and host resolution | [`cli/go-gh`](https://github.com/cli/go-gh), the official GitHub CLI library |
    | Prompts and forms | `charmbracelet/huh` |
    | Full-screen TUI (only `dashboard`) | `charm.land/bubbletea/v2` (the v2 path of `charmbracelet/bubbletea`) |
    | git operations | the `git` executable via `os/exec`, which respects the user's config, signing, credentials and hooks |

- **Everything GitHub-side goes through the API** (PRs, labels, refs, tags, releases), with `go-gh`; the `gh` executable is not invoked for it. That way tests can cover it with an `httptest` server. `git` still goes through `os/exec`.
- **Runtime dependencies on the user's machine:** `git` and `gh` 2.x, the latter only as the extension host and for login (`go-gh` reuses its token). Go is **not** needed: binaries run natively on Windows, Linux and macOS.
- **Authentication:** the user's `gh auth login` against the GHE host, set with `GH_HOST` or `gh` config. Every PR and branch is created under the user's identity. The host comes from the clone's `origin` remote, not from `GH_HOST`, and the account must be the one registered with `gh mate init` (see §5).
- **No local state:** the tool derives everything from the branch name, the configuration and the PR found through the GitHub API. Nothing can go stale.
- **Build and distribution:**
    - CI cross-compiles one binary per OS and architecture with `scripts/build-release.sh` when a `vX.Y.Z` tag of `main` is pushed, and attaches them to a GitHub Release of `gh-mate`. No third-party action takes part in publishing.
    - Users install with `gh extension install <org>/gh-mate`, which downloads the binary for their platform. Updates come with `gh extension upgrade mate`.
- **Portability:**
    - `git` and `gh` are resolved from `PATH`.
    - Messages use `\n` only.
    - Paths are built with `path/filepath`.

## 4. Model and configuration

### Fixed model

The branching model is **not configurable**: it is Gitflow, and it is written in the tool's code.

| Type | Branches from | PR into | Merge | Title prefix | Label |
|---|---|---|---|---|---|
| `feature/*` | `develop` | `develop` | squash | `feat` | |
| `bugfix/*` | `develop` | `develop` | squash | `fix` | |
| `chore/*` | `develop` | `develop` | squash | `chore` | |
| `release/*` | `develop` | main branch | merge | `release` | `release-type/<bump>` |
| `hotfix/*` | main branch | main branch | squash | `fix` | `release-type/patch` |
| `automated/*` | (created by `gh mate tag`) | `develop` | merge | | |

Any PR that is not in this table is invalid, for example a `feature/*` into the main branch. Only `release/*` and
`hotfix/*` enter the main branch: `develop` is never the head of a PR, and its work gets there through a release.

`merge` maps to the `merge_method` parameter of the pull request merge API: `squash` uses `squash`, and `merge`
uses `merge`, which creates a merge commit, the equivalent of `--no-ff`.

Names match `^[a-z0-9][a-z0-9.-]*$`, and the full branch name (`<type>/<name>`) is at most 63 characters
long. Both are **model constants written in the code**: they are not configurable, neither in `.gh-mate` nor
anywhere else.

**Free names:** no task key is required; any name that matches the pattern is valid.

### Per-repository parameters

The `.gh-mate` file at the repository root holds **only what differs from one repository to another**,
never model rules. It uses **git config syntax**, so it is read with `git config -f .gh-mate` and needs no
YAML parser. It is optional: without it, the defaults apply.

```ini
[mate]
    main = main            # or master; defaults to main

[services]                 # monorepos only; without this section, one version for the whole repository
    list = billing mailController reportworker

[service "billing"]        # optional: the folder of a listed service, used by the changelog
    path = services/billing

[commits]                  # optional; without it, commit messages are free
    convention = conventional
```

With `commits.convention`, commits are `type(scope)!: description` with any type, and the title of a squashed PR
(feature, bugfix, chore, hotfix) starts with the prefix of its type. `start` writes the title, `check` validates title
and commits (rules `title` and `commits`), `finish` squashes under that title, and `gh mate commit-msg` applies the
same rule from git's hook, where it also refuses any commit on `main`, `master`, the configured main branch and `develop`, merges included. An unknown value is
an error. Releases and sync PRs are merged and are not checked; a PR with 100 or more commits is an error, not a pass.

A `[service "<name>"]` section takes only `path`, once, for a service of the list (compared ignoring case). The path is
relative, at most 200 characters, with parts made of `A-Z a-z 0-9 . _ -` that do not start with `-`, no `.` or `..` part
and no trailing `/`. Anything else in such a section is an error: ignoring it would give the service every PR.

The variations that get defined later are added here as parameters, not as new rules.

### Single source of truth

The rules live in **one place: the `gh mate` binary**.
- **In the developer's terminal**, `gh mate` uses them to guide: it picks the base, the target, the merge strategy and the labels.
- **In CI**, the required check runs the same binary with `gh mate check`, which validates the PR with that same code. The GitHub Action that runs it is published from the `gh-mate` repository.

Changing a rule means releasing a new version of `gh mate`. The tool and the server apply it the same way because they are the same code. Repositories pin the Action version, so a new rule reaches each repository through a reviewed PR, never silently.

- **Security:**
    - `gh mate check` reads `.gh-mate` from the PR's **target branch**, never from its head branch. Otherwise a PR could change the parameters it is validated with.
    - The check must run as an **organization-level required workflow** (a ruleset with "Require workflows to pass"), not as a `.github/workflows/` file in the repository itself. If the workflow lives in the repository, a PR can edit or delete it and the check stops validating. Whether the GHE version supports this feature is still to be verified (§10). Until it is confirmed, the minimum fallback is to protect `.github/workflows/` with `CODEOWNERS`.

## 5. Commands

### `gh mate init [--login <account>] [--develop] [--hook] [--conventional] [--ci] [--protect]`

Registers the clone with the host, the repository and the GitHub account it must use. A user can be logged in
to several accounts in `gh`, and the active account may not be the one that belongs to this repository.

- **Registration:** saves `gh-mate.host`, `gh-mate.login` and `gh-mate.repo` in the clone's **local** configuration (`.git/config`), never in `.gh-mate`, which is committed and shared by the whole team, while the account belongs to each person.
- **No guessing the account:** pass `--login <account>`, or confirm the active account when asked. Without a terminal and without `--login`, it fails. If `--login` is not the active `gh` account on that host, it fails and suggests `gh auth switch --hostname <host> --user <account>`.
- **Mandatory:** every command except `init` and help refuses to run if the clone is not registered.
- **Verification on every run:** before each command it checks that `origin` still points to the registered host and repository, and that the active `gh` account on that host is the registered one (the API is asked who owns the token, so it also covers `GH_TOKEN`). If not, the command does not run and explains what to do.
- **Visible identity:** every command prints `gh mate: <host> · <repo> · as <account>` on stderr.
- **Registering again:** running `init` again replaces the registration.
- **CI:** `gh mate check` in GitHub Actions does not use the registration, because there is no user account there, only the job's token (§5, `check`). It is the only exempt command.

**Repository setup.** After registering, `init` offers each missing step; it asks in a terminal and otherwise needs the
flag. `--develop` creates `develop` on origin from the main branch (`main`, or `master`, which is then declared in
`.gh-mate`) with an empty lease, so an existing one is never moved. `--hook` installs the `commit-msg` hook of the clone,
never replacing one and never writing into a configured `core.hooksPath`. `--conventional` sets `commits.convention`.
`--ci` writes `.github/workflows/gitflow.yml` with the action pinned to the commit the binary was built from; a build
that does not know it exactly writes nothing. The clone is untrusted: nothing is written through a symlink. The written
files reach the repository through a pull request. A public repository gets no workflow while the action repository is
not public, because the check would fail on every PR. The main branch gets the check only once a release brings the
workflow to it: until then a hotfix PR into it is not checked, and `init` says so.
`--protect` protects the main branch and `develop`: pull request required (no approvals), administrators included, no force
push or deletion. The check is required only on a branch that already carries the workflow exactly as written by `init`,
and only if that workflow has already succeeded in the repository, because a check that never reports blocks every PR and
the file alone does not prove it can run. The API replaces the whole rule, so an existing one is never touched. Where plan or permissions refuse,
`init` says the rules are advisory only; any other failure is an error.

### `gh mate start <type> <name in words> [--title <t>] [--branch-only]`

To start a support line, a maintenance branch of an old version: `gh mate start support [<service>] <line>`, where the line is `MAJOR.MINOR` (`1.2`). It publishes `support/<line>` (`support/<service>-<line>` in a monorepo) on `origin` at the commit of the latest tag of the line (`<line>.*`, `<service>/<line>.*`), reading the commit of an annotated tag, not the tag object. It opens no PR and never touches the clone; a branch that exists is kept if it holds that tag and refused otherwise, and a line without a tag is refused. A `support/*` branch is never the head of a PR (`check` says so). A fix for it is a hotfix on that line, started with `--on support/<line>`: the hotfix is cut from origin's support branch, its PR goes into it, and its version is the next patch of that line only (`1.2.x`), never of the latest tag of the repository. `--on` is only for hotfixes, and the line must belong to the service of the hotfix; a line that does not exist on `origin` is refused with the command that creates it. `check` accepts a hotfix PR whose base is a support line (and no other kind of PR; with several services the line must be the one of the service label), and `status`, `update` and `abort` take the line, not the main branch, as the base and target of that hotfix. `finish` leaves you on the line; `tag` tags the merge commit with the next patch of the line (`1.2.x`, from `LatestIn`, never the latest tag of the repository), publishes the GitHub Release without making it the latest one of the repository (`make_latest: false`), and opens no sync PR, because a support line has no automatic way back to `develop` and `main`: it says that taking the fix there is up to you. With `--json`, `tag` adds `sync_by_hand` (true in this case, with `sync_pr` null); the schema stays 1. The line carries the CI check of the tag it was cut from, and the check that runs on a hotfix PR is the one of its merge into the line: a version older than the support lines rejects the hotfix (rule `target`), so `start support` notes it when that workflow uses the action, and the pin is updated in the first hotfix PR. When `update` solves a `CHANGELOG.md` conflict of such a hotfix, the section keeps the next patch of the line.

To start a release: `gh mate start release <service> <major|minor|patch|auto>`. With `auto`, the increment is the highest decision of the PRs merged into `develop` since the latest tag (see `finish`). The PR is titled `RELEASE vX.Y.Z` (`RELEASE <service> vX.Y.Z`) unless `--title` says otherwise.
In a monorepo (several services), a hotfix names its service first: `gh mate start hotfix <service> <name in words>`.

1. **Validate the input:**
    - the type is one of the types in the §4 table;
    - the words yield a name that matches the §4 pattern (see below);
    - the working tree is clean.
2. Run `git fetch origin <base>`.
3. **If the branch already exists** locally or remotely, resume it: check it out, set up tracking, and jump to step 6. The push is idempotent: if the branch was already on the remote it does nothing, and if it was only local it uploads it.
4. Run `git switch -c <type>/<name> origin/<base>`.
5. Create an empty commit, `git commit --allow-empty -m "chore: start <type>/<name>"`, which respects the user's signing configuration. GitHub refuses a PR with no commits between head and base. With a squash merge (`feature`, `bugfix`, `chore`, `hotfix`) this commit disappears. With a `--no-ff` merge (`release`, `automated`) it **stays in the history** of the target branch. This is an accepted cost: it is an empty commit and appears only for those types.
6. Push with `git push -u origin <type>/<name>`.
7. **If no PR exists for the branch**, create it through the API (`POST /repos/{owner}/{repo}/pulls` with `draft: true`, base `<target>` and head `<branch>`). It sets:
    - the title, which is the name as it was typed, or the value of `--title`;
    - the body from the PR template;
    - the type's `label`, if there is one.
8. Print the branch, the PR URL and the next suggested command.

**From text to branch:** `gh mate start feature/create login system` (or `start feature create login system`) creates `feature/create-login-system` and a draft PR titled `Create login system`. The branch is kebab-case with accents dropped; past 63 characters it is cut at a word, and the title stays whole.

**`--branch-only`:** creates only the local branch, with no commit, push or PR. Running the command again without the flag opens the PR. It is not for releases.

**For `release`:**
- The tool reads the latest `<service>/*` tag and computes the next version from the bump. The first version of a service with no tag is an open question (§10).
- The branch is named `release/<service>-<version>`, for example `release/billing-1.5.0`. The service goes **in lowercase** in the name (`release/mailcontroller-1.5.0`), because the §4 pattern does not accept uppercase. In the `<service>/*` tag and in the `.gh-mate` list it keeps its original name (`mailController`), and `check` compares case-insensitively.
- The PR gets the label `release-type/<bump>`.
- **The branch name is informational, not the source of the version.** On merge, CI computes the version from the label and the latest tag, not from the name. If another release lands first, the name goes stale and `gh mate check` fails (see below) instead of letting a version different from the announced one be published.
- Updates `CHANGELOG.md` on the branch with a commit (see *Changelog* below).

**For `hotfix`:**
- With zero or one service it takes no service argument. With several, the PR gets the label `service/<name>` next to `release-type/patch`; the branch name does not carry the service. If the open PR of that branch names another service, `start` stops.
- Once the PR exists, it commits and pushes the `CHANGELOG.md` section of the next patch version (see *Changelog* below).

**JSON output (tested):** `--json` keeps stdout for one document and sends the progress to stderr: `schema` (`1`), `dry_run`, `kind`, `branch`, `base`, `target`, `branch_only`, `resumed` (the branch already existed; `null` in a dry run, except for `support`, which knows), `pull_request` (`number`, `url`, `draft`, `created`; `null` with `--branch-only`, in a dry run and when the PR could not be opened), `version`, `previous_tag`, `service` and `auto_reason` (for a release or a hotfix, else `null`) and `warnings` (the notes about the changelog). A stop before the branch exists prints nothing on stdout; after that the document is printed even if a later step fails, with the exit code and the error saying which command finishes the job.

**Implementation status of `start` (2026-12-06, verified on `github.com`):**
- **Done:** steps 1 to 8 for `feature`, `bugfix`, `chore`, `hotfix` and `release`, idempotent (it resumes a local branch, a remote-only branch, a failed push, a failed PR and a branch without the empty commit). The title is the name the user types (`Create login system`) and `release: <service> <version>`. The PR is always created as a draft, with the type's label.
- **Where it reads `.gh-mate`:** from the `develop` branch, because it is needed before the main branch is known. `check` reads it from the PR's **target** branch; the two copies converge through the `automated/sync-*` PRs.
- **Clean tree:** only changes to **tracked** files count; untracked files do not prevent a branch switch.
- **Release with no previous tag:** it fails and creates nothing, because the first version is an open decision (§10). Create the first tag by hand.
- **Credentials:** `gh mate` uses the `gh` token for the API, but `git push` uses git's own credentials. If it fails, run `gh auth setup-git` or use an SSH remote; the command can be repeated.
- **Interactive form (2026-12-08):** see *Interactive mode*. It only collects the arguments, so validation, `--title`, `--branch-only` and `--dry-run` work as when they are typed. A `--title` that contradicts the type already typed (a `fix:` title on a feature) is refused before the form opens, since no name could satisfy it.
- **PR template (2026-12-08, tests only):** the first `pull_request_template.md` (or its uppercase name) in `.github/`, the root or `docs/` of the target branch is the body of the PR; a release keeps its version line above it. A template that cannot be read stops before anything is written. The `PULL_REQUEST_TEMPLATE/` folder of several templates is not read.
- **Wrong base (2026-12-08, tests only):** an existing branch that carries commits of the other base (`develop` for a hotfix, the main branch for the rest) that its own base lacks is not resumed; the error says whether the local copy or the copy on origin carries them. A feature that merged the main branch before the sync reached `develop` is refused too. A release is not checked: `update` merges the main branch into it.
- **Pending:** if the `release-type/*` label does not exist in the repository, what GitHub does when it is added is not verified.

### `gh mate status`

Shows, for the current branch:
- the type, base and target;
- the PR number, state (draft or ready) and URL;
- the checks summary, the required checks that are missing or have not passed, and the review decision;
- the commits ahead and behind `origin/<target>`;
- a warning if the PR is an already-merged `release/*` or `hotfix/*` whose tag does not exist yet.

**JSON output (tested):** `--json` prints the same facts as one document on stdout. `schema` is `1`; the keys are `branch`, `pull_request`, `checks`, `review`, `position`, `tag` and `warnings`. A key never disappears (an unknown part is `null`, the lists are empty), and adding a key does not change `schema`; renaming or removing one does. If anything cannot be read, stdout stays empty and the command fails. Text from outside goes through the same cleaning as the text output before it is encoded, because `encoding/json` leaves some control characters (U+0080 to U+009F) as they are. The other commands do not have `--json` yet.

**Implementation status of `status` and `ready` (2026-12-06, tested on real GitHub):**
- **`status`** only reads. It shows the type, base and target (a shared branch, `develop` or `support/*`, has none of the two: the text says so, `--json` gives `null` and no position is compared); the PR (draft, ready or merged) with its URL; the checks (`N passed, N failed, N running`, counting check runs and commit statuses) and, below, each required check of the PR's target that is missing or has not passed (as in `finish`); the review decision; and the commits ahead of and behind `origin/<target>` (it fetches the target; if that fails it says so and goes on). The commits are also shown for a merged PR, and when the checks, rules or review queries fail (it then exits with an error). On a branch outside the model it explains the `<type>/<name>` form. If the PR is an already merged `release/*` or `hotfix/*`, it warns while the tag does not exist and says what to run.
- **`ready`** uses the GraphQL mutation with the same token that proved the account; the PR id travels as a variable, never inside the query text. A PR that is already ready is left alone. The draft hint of `gh mate finish` now says to mark it ready, not to run a command that did not exist.
- **Each check (2026-12-08, tests only):** below the count, `status` lists every check run and commit status with how it ended (`passed`, the conclusion, or `running`). It does not list all of the user's PRs (that is `gh mate dashboard`).

### `gh mate update [--rebase|--merge]`

Brings the latest `origin/<target>` into the branch.

- **Default:** rebase while the PR is a draft, then merge once it is ready for review, so reviewers' context is not rewritten.
- **After a rebase:** the tool pushes with `--force-with-lease`, and only to the branch's own name. It never force-pushes to `develop` or `main`.
- **On a conflict:** it stops and explains how to continue (`git rebase --continue`) or abort.

**JSON output (tested):** `--json` keeps stdout for one document and sends the progress to stderr: `schema` (`1`), `dry_run`, `branch`, `target`, `action` (`up_to_date`, `rebased`, `merged`, `would_rebase`, `would_merge`), `unpushed` (commits origin does not have) and `warnings`. Any failure, a conflict included, prints nothing on stdout: the error already says how to go on.

**Implementation status (tested):** it needs an open PR that goes into the target of its type. If the branch on `origin` has commits the clone lacks, it stops without changing anything. The merge uses the message `chore: merge <target> into <branch>`. A release is always updated with a merge, and a branch with merge commits is never rebased. It refuses on `develop`, with uncommitted changes or with a rebase or merge in progress.

### `gh mate ready`

Marks the draft PR ready for review. The REST API does not allow it; it uses the GraphQL mutation `markPullRequestReadyForReview`.

**JSON output (tested):** `--json` prints `schema` (`1`), `pull_request` (`number`, `head`, `base`, `url`), `action` (`marked_ready`, `already_ready` or, with `--dry-run`, `would_mark_ready`) and `ready` (`false` after a dry run). As in `check`, a failed read prints nothing on stdout and exits with an error, and text that comes from outside goes through `Sanitize`.

### `gh mate dashboard`

A screen with the local branches of the model and the registered account's open PRs in this repository: for each one, its state (no open PR, draft or ready), its checks, with the required ones that are not met, and its review. Keys run `ready`, `update`, `finish` and `abort`.

| Key | Action |
|---|---|
| up / down, `k` / `j` | Move |
| `r` | `ready --pr <n>` |
| `u` | `update`, only on the checked-out branch |
| `f` | `finish --pr <n>`, after a `y` |
| `a` | `abort`, only on the checked-out branch, after a `y` |
| `g` | Read the list again |
| `q`, Esc, Ctrl-C | Quit |

**Implementation status (2026-12-08, tested with a fake API, not yet on `github.com`):**
- **Same code path:** a key closes the screen and runs the command as if it had been typed, so the account is verified again and the guards and output are the command's. After Enter the screen comes back and reads again.
- **Confirmation:** only `y` goes on; any other key cancels. `--unreviewed`, `--no-checks` and `--yes` are never passed, so `abort` still says what would be lost and asks its own question.
- **Checked-out branch:** `update` and `abort` are refused on another row, with the `git switch` to run; the dashboard does not switch for them. If the branch changed after the list was read, nothing runs. `finish` moves the clone to the target as it always does.
- **List:** a local branch shows its open PR even if somebody else opened it. Your PRs whose branch is not in the clone, or lives in a fork, are listed too. Merged and closed PRs are not looked up.
- **Failed reads:** shown as errors; if the PR list cannot be read, the local branches say `PR unknown`. More than 1000 open PRs is an error.
- **Terminal:** stdin and stdout must be a terminal; otherwise it fails and points to `status`.
- **Hostile text:** unprintable characters from the API or the repository are replaced and long texts are cut.

### `gh mate finish`

1. Checks that the PR is not a draft, that the checks are green and that the review is approved. If not, it stops and lists what is missing.
2. Merges the PR through the API with the type's `merge_method` and deletes the remote branch. The server rules still apply.
3. Switches to `<target>` and fast-forwards it, or to `develop` for a hotfix, then deletes the local branch.
4. For `release` and `hotfix`, runs `gh mate tag` automatically. If it fails, the merge is already done: it reports it and the user re-runs `gh mate tag`.

**Implementation status of `finish` (2026-12-06, tested, also against real GitHub):**
- **Before merging** it validates the model rules (the same as `check`), that the PR is not a draft, that no check failed or is still running (check runs and commit statuses), that nobody requested changes and that there is an approval of the head commit by an owner, member or collaborator (an approval of an earlier commit, or by anyone else, does not count; a requested change blocks whoever asked). If anything is missing it lists it and **writes nothing**. A list of checks or reviews that does not fit in one page is an error, never a pass.
- **A PR with conflicts** is reported as such, with `gh mate update` as the way out. GitHub runs no CI for it, so `finish` does not say to wait for one. While GitHub has not computed the state, nothing is assumed.
- **A commit with no check at all stops the merge:** CI may simply not have registered them yet. `--no-checks` allows it, for repositories without CI; it never skips a failed, running or required check. A check that is not required and registers late, after others already passed, is not detected.
- **`--unreviewed`** allows a merge with no approval, for repositories that do not require one. It never skips a requested change. This is my decision, still to confirm: the design says "the review is approved" and this keeps that as the default.
- **The merge is pinned to the checked commit** (the head `sha`). If the branch moved after the checks, GitHub refuses.
- **Only branches of the repository itself:** a PR from a fork is refused, and `develop` is never merged or deleted.
- **Version impact (tested):** `--major`, `--minor`, `--patch` and `--no-bump` say how much the merge moves the next release. At most one; only for a `feature`, `bugfix` or `chore` PR (on a `hotfix` or `release` PR it is an error). The default follows the branch type: `feature` minor, `bugfix` and `hotfix` patch, `chore` nothing (there is no `docs` type; documentation goes as a `chore`). With a flag, the PR gets the label `bump/<level>` before the merge and nothing is merged if the label cannot be written; a flag that contradicts a `bump/*` label the PR already has is refused, because the highest label would win. Without a flag nothing is written: `finish` says `Release impact: ...` and the default is applied when the release is made, so a call without flags makes no new request. `start release ... auto` takes the highest decision of the PRs since the latest tag (the changelog's own set, read from `origin/<base>`); only the four exact labels count, any other is ignored. A release is a PR that `abort` can close, so a wrong increment costs one command.
- **JSON output (tested):** `--json` keeps stdout for one document and sends the progress text to stderr: `schema` (`1`), `pull_request` (`number`, `head`, `base`, `url`), `merged`, `dry_run`, `merge_method`, `release_impact` (`level`, `label_written`), `remote_branch_deleted`, `tag`, `local` (`on_target`, `branch_deleted`) and `warnings`. A stop before the merge prints nothing on stdout and exits with an error, as in `check`. After the merge the document is always printed, because nothing is undone: the warnings (those that go to stderr) are in `warnings`, and a failed tag is also an error, with `tag` as `null`. Text that comes from outside goes through `Sanitize`.
- **One repository:** every command refuses a clone whose `origin` pushes to another repository.
- **Once merged, nothing is undone.** The remote branch is deleted with `--force-with-lease` on the merged commit: if somebody pushed to it afterwards it is kept. A failure deleting it is a warning. If `tag` fails, the error says it is merged and to run `gh mate tag --pr <n>`.
- **Local:** if the clone is on that branch and clean, it switches to the target (`develop` after a hotfix) and fast-forwards it with `--ff-only`; with uncommitted changes it stays on the branch and warns. From another branch it does not move. In both cases it deletes the local copy, but only if its tip is the one that was merged; with unmerged commits it keeps the branch and warns.
- **Required checks:** besides blocking on any failed or running check, every check that the target branch requires must be on the head commit and have passed (`success`, `neutral` or `skipped`); each one that does not is named, also with `--dry-run`, and no flag skips it.
    - **Where they are read,** both without admin rights: `repos/{owner}/{repo}/branches/{branch}` (`protection.required_status_checks`, classic protection; the `/protection` endpoint needs administration rights and is not used) and `repos/{owner}/{repo}/rules/branches/{branch}` (active repository and organization rulesets).
    - **App binding:** a requirement bound to a GitHub App is met by a check run of that App with that name, or by a commit status its bot account posted (`<slug>[bot]` in the list of statuses, matched against `apps/<slug>`). A status posted by anyone else does not count, and a failed read of the poster is an error.
    - **It fails closed:** an error, an answer without the expected fields or 100 or more rules stops the command. The one exception is the 403 "Upgrade to GitHub Pro or make this repository public to enable this feature" of the rulesets read: that plan has no rules. A server without the rulesets endpoint (404) is an error.
    - **Not covered:** rules that require something else than a named status check (required workflows, code scanning, deployments). GitHub enforces them at merge, unless the account bypasses the ruleset.
- **`--auto`** (2026-12-08, tests only): waits in the terminal and then finishes as usual. It was chosen over GitHub's auto-merge, which only waits for what the branch protection requires, does not tag, and does not exist on private repositories of the Free plan.
    - **What it waits for:** only checks that are running, a required check that is not there yet, or a commit with no check yet. Anything else (a failed check, a missing approval, a requested change, a draft, conflicts, a broken model rule) stops it at once.
    - **What it merges:** only the commit it first looked at. A new commit, a new base or a closed PR ends the wait with nothing merged. Every guard is read again each time, every 20 seconds.
    - **Late jobs:** after waiting, the checks must be seen passing twice before the merge. As without `--auto`, a check that is not required and registers after that is not detected.
    - **Limits:** `--timeout` (30 minutes by default) is time on the clock; no new wait starts after it, though checks that have just passed still get their confirming read. A PR that somebody else merges meanwhile is reported as such. A failed API read ends the command; run it again. Closing the terminal or Ctrl-C merges nothing. With `--dry-run` it does not wait.

### `gh mate tag [--pr <number>]`

Creates the tag and the GitHub Release of a `release/*` or `hotfix/*` already merged into the main branch.
`finish` runs it automatically. It can also be run by hand, for example if the PR was merged from the GitHub web UI.

1. **Validates** that the PR is merged into the main branch and is a `release/*` or `hotfix/*`. Without `--pr`, it uses the current branch's PR.
2. **Determines the version:** on a `release/*`, the one in the branch name (`release/billing-1.5.0` → `1.5.0`). On a `hotfix/*`, the latest `<service>/*` tag with `patch` incremented.
3. **Checks that it is the next one** after the latest `<service>/*` tag according to the `release-type/*` label. If it is not (another release landed first), it stops without creating anything and explains why.
4. **Creates the tag** `<service>/<version>` through the API on the PR's `merge_commit_sha`, never on the PR branch: with squash, the branch commits are not in the history of `main`.
5. **Creates the GitHub Release** with that version's section of `CHANGELOG.md` as notes.
6. **Opens the sync PR** `automated/sync-<service>-<version>` from the main branch to `develop`.

**JSON output (tested):** `--json` keeps stdout for one document and sends the progress to stderr: `schema` (`1`), `dry_run`, `pull_request` (`number`, `head`, `base`, `url`), `tag`, `tag_created`, `github_release` (`created`, `existed` or `null`), `sync_pr` (`number`, `url`, `merged`, or `null`), `pending` (what a dry run would still do: `tag`, `github_release`, `sync_pr`) and `warnings`. A stop before anything was written prints nothing on stdout; once the tag or the release was created the document is printed even if a later step fails, with the exit code and `warnings` saying how to finish.

It is idempotent: if the tag already exists on that same commit, it skips that step and continues with the next
ones; if it exists on another commit, it stops with an error. After this, the deploy starts from the tag and is
not part of `gh mate`.

**Implementation status of `tag` (2026-12-06, verified on `github.com`):**
- **Done:** steps 1 to 6, idempotent, for `release/*` and `hotfix/*`. The tag goes on `merge_commit_sha`: with a merge commit it is the tip of `main` (2 parents); with squash it is the squash commit (1 parent, the branch is not reachable). Without `--pr` it looks for the **merged** PR of the current branch.
- **Rules that stop it before creating anything:** the PR is not merged, it was merged into a branch that is not the main one, it is neither `release/*` nor `hotfix/*`, a `check` rule fails (including `stale-version`), or the tag already exists on **another** commit (`gh mate` never moves a tag).
- **Repeating it:** a tag already on that commit is kept; the other steps are created only if missing. A repeated hotfix finds its own tag instead of incrementing again.
- **Hotfix:** with zero or one service in `.gh-mate` there is nothing to choose. With several (2026-12-08), the service is the one named by the PR's `service/<name>` label; without exactly one such label naming a listed service it stops (rule `service-label`).
- **Sync PR:** `automated/sync-<service>-<version>` is created at the merge commit and the PR is opened ready for review, into `develop`.
- **Release notes:** they come from `CHANGELOG.md` (see *Changelog*). `finish` calls `tag` automatically. Repeating `tag` after the sync PR was merged reports it and creates nothing, as long as that PR carried the release commit; one closed without merging is opened again.

### `gh mate abort [--yes]`

Closes the PR, deletes the remote and local branches, and switches back to the base branch. It asks for
confirmation unless `--yes` is passed, because unpushed local commits would be lost.

**JSON output (tested):** `--json` keeps stdout for one document and sends the progress, and the question, to stderr (without a terminal `--yes` is still needed): `schema` (`1`), `dry_run`, `branch`, `base`, `pull_request` (`number`, `url`, or `null`), `pr_closed`, `unpushed_commits`, `remote_branch_deleted`, `local_branch_deleted` and `warnings`. A stop before anything changed prints nothing on stdout; once the PR is closed the document is printed even if a later step fails, with the exit code and `warnings` saying what is left.

**Implementation status (tested):** it only acts on the current branch. It refuses when the PR is already merged, with uncommitted changes or when the branch on `origin` has commits the clone lacks, even with `--yes`. Before asking it says how many unpushed commits would be lost. The remote branch is deleted with `--force-with-lease`: if somebody pushes in the meantime, it is kept. If a remote step fails it can be run again.

### `gh mate cleanup`

Deletes local branches whose PR is merged or closed. It lists them first and asks for confirmation.

**Implementation status (tested):** it only deletes a branch whose PR is merged or closed, with no other one open and with all its commits in that PR; the others are kept, and it says why. It never deletes the current branch, `develop`, the main one or branches outside the model. It confirms with `y/N` or `--yes`; the multi-select of the TUI is not implemented.

**Worktrees (tested):** a branch that another worktree has checked out cannot be switched to or deleted. `start` and `abort` refuse before they change anything, naming the branch and the worktree; `cleanup` keeps such a branch (`Kept <branch>: checked out in another worktree (<path>)`) and deletes the rest without failing; `finish`, once the merge is done, leaves the clone where it is or keeps the local branch and says which worktree holds it. `start` and `update` always take the base from `origin/<base>`, never from a local copy that is behind.

### `gh mate check [--pr <number>]`

Validates a PR against the model in §4: the branch type exists, the target matches that type, the name
matches the pattern and length, the required labels are present and, on a `release/*`, the version in the name
is the next one according to the latest `<service>/*` tag and the `release-type/*` label. It exits with a non-zero code and
explains which rule fails.

**JSON output (tested):** `--json` prints `schema` (`1`), `pull_request` (`number`, `head`, `base`), `ok` and `violations` (`[{rule, message}]`, empty when `ok`). Unlike `status --json`, a failed rule is a *result*: the document is printed with `"ok": false` and the command still exits non-zero, so the CI gate does not change. Only a failed read (API, `.gh-mate`, PR) leaves stdout empty, so an empty stdout is never read as `ok`. The text and the exit codes without `--json` are unchanged. Text from outside goes through `Sanitize` before it is encoded.

- **In CI:** the `gh-mate` GitHub Action runs it as a required check. It takes the `.gh-mate` parameters from the target branch.
- **Locally:** without `--pr`, it validates the current branch's PR, so the developer sees the result before CI does.
- **Rules** (each named in the output): `branch-name` (valid type and name); `target` (the PR targets the type's target, with the main branch taken from `.gh-mate`); `label` (`release` carries exactly one `release-type/{major,minor,patch}`; `hotfix` exactly `release-type/patch`); `service-label` (with several services, a `hotfix` carries exactly one `service/<name>` label naming one of them); `release-name` (`release/<service>-<version>` with a service from `.gh-mate`); `stale-version` (the version is the next one after the latest `<service>/*` tag for the label). `changelog` (the `CHANGELOG.md` of an open hotfix does not list it under a version already tagged).
- **Assumption, to confirm:** without a `[services]` section, the release branch is `release/<version>` and the tags are plain `<version>`. The design did not define it.
- **Open PRs only:** on an already merged or closed PR, `check` ends with a clear error. It used to re-evaluate it against the current tags and fail with `stale-version` once the tag existed.
- **Tags:** `git/matching-refs` returns **every** tag in a single response and ignores `page` and `per_page` (measured with 130 tags on `github.com`), so there is exactly one request, with a 10,000 limit that errors and never truncates.
- **With no previous tag,** `stale-version` cannot be checked and does not fail: the first version is an open decision.
- **Fails closed:** if the API fails while reading the PR, `.gh-mate` or the tags, the command ends with an error, never with "all good". Service names from `.gh-mate` are validated, because they end up in API paths.
- **CI mode:** with `GITHUB_ACTIONS=true`, `check` needs no clone and no `gh mate init`. It takes the host from `GITHUB_SERVER_URL` (only `https://<host>`), the repository from `GITHUB_REPOSITORY` and the token from `GH_TOKEN` or `GITHUB_TOKEN`; `--pr` is required. The token is only sent to the runner's server: the machine's `gh` configuration (`api_host`, `http_unix_socket`) is ignored. If anything is missing or odd it fails before the first request. The token needs `contents: read` and `pull-requests: read`. Covered by tests and tried on a `github.com` runner (2026-12-07): a valid PR passed and a `chore/*` into `main` failed with `[target]`. The Action (`action.yml`) builds the binary from its own pinned source and needs no checkout; the `security gate` workflow runs `scripts/check.sh` on every PR and on `main`.

### Changelog (`CHANGELOG.md`)

Records which branches reach production in each version.

- **One file:** at the repository root, also for a monorepo, wherever in the clone the command runs.
- **Who writes it:** `gh mate start release` and `gh mate start hotfix` update it on their branch with a commit, so it goes through PR review like any other change.
- **Where it comes from:** for a release, the PRs merged into `develop` since the service's latest tag, queried through the API; for a hotfix, its own PR. Only the name of each PR's branch is used (`head.ref`).
- **Format:** one section per version (`## billing 1.5.0 - 2026-12-06`), with one line per PR grouped by type: `feature/create-login-system (#123)`.
- **Release notes:** `gh mate tag` uses that version's section as the GitHub Release notes.
- **Implemented (2026-12-06, verified on `github.com`):** a release's content is what is in the release branch and **not** in the latest tag (`git rev-list <tag>..<branch>`, without the tool's own `chore: start` commit). Each commit is resolved to its PR through the API (`commits/{sha}/pulls`); `automated/*` PRs and PRs not merged into `develop` are dropped. Dates are not used, because they would leave out PRs merged while the release was stabilizing. A commit with no PR (a direct push) is reported on stderr with its count, not hidden. More than 500 commits is an error, never a partial list.
- **Actual format:** `## <service> <version> - <UTC date>`, and below it `### Features`, `### Fixes` and `### Other` by branch type; one line per PR, `feature/alpha (#13)`, reduced to a single line of at most 150 characters.
- **Security:** if `CHANGELOG.md` is a symlink, `start` refuses to write (a hostile clone could point it at another file). A branch name cannot inject headings or escape sequences.
- **Idempotent:** if the section for that version already exists, it is not rewritten. A local tag with the same name pointing at another commit than `origin`'s makes the command fail with an explanation; `gh mate` never moves a tag.
- **Release notes:** `gh mate tag` uses the body of that section. If the file or the section is missing, it uses `Release <tag>` and warns; if the file cannot be read, it fails and publishes nothing.
- **Monorepo (2026-12-08, tested, not yet on `github.com`):** a release of a service with a `path` lists the PRs that touch its folder, plus those that touch no declared folder; a service without one gets every PR. The files of each PR are read from `pulls/{n}/files`, 100 per page, counting both names of a rename. A failed page is an error, and so are 3000 files, where GitHub stops without saying so: nothing is written. A section written and committed by hand is kept.
- **Hotfix (2026-12-08):** `.gh-mate` must list the same services on the main branch and `develop` (two lists of several services may differ, such as a service added on `develop` and not released yet, as long as the main branch lists the service of the hotfix), and an untracked `CHANGELOG.md` stops it before anything is written. once its PR exists, the section of the next patch version lists that PR. The tags are read before anything is written; with no tag yet there is no section, and it says so. If the version already has a section that does not list the PR, it is left as it is and `start` says so.
- **A hotfix overtaken (2026-12-08, tests only):** if another release or hotfix of the service is tagged first, `check` and `finish` refuse the PR (rule `changelog`) while its section stays under that version, and running the same `start` again moves the PR to a section of the next patch. A section edited by hand without the line of the PR is not detected. If the next version already has the section of another hotfix, nothing is moved and `start` says to do it by hand. A new section goes below the introduction of the file. Moving takes out only the line of the PR from the old section; the section goes whole when nothing but headings is left, and any text added by hand stays under its version.
- **Verified on `github.com` (2026-12-06):** the PR keeps `head.ref` after a squash merge and branch deletion. Still to verify on GHE.

### Interactive mode (TUI)

**Rule:** interactive screens appear only when stdin and stdout are a terminal and required arguments are
missing. With full arguments, or with `--no-interactive`, or outside a terminal, every command runs without
prompts, so it can be scripted.

| Case | Interaction |
|---|---|
| `gh mate start` without arguments | `huh` form with three steps: the type; the name, validated as it is typed, with the resulting branch shown live; and, for a release, the service and the bump with the computed version. A hotfix in a monorepo asks the service before the name |
| `gh mate cleanup` | Multi-select of merged or closed branches, all preselected |
| `abort` / `cleanup` confirmation | `huh` confirm |

**Implementation status of the `start` form (2026-12-08):**
- **When:** also when only part is missing (`start feature`, `start release billing`); only the missing steps are asked. The type also offers `support`, which asks the service (in a monorepo) and the line, and shows the branch and the tag it would be cut from. A release also offers `auto`, last so that it is never the default; its version is decided by `start` on submit.
- **Preview:** the branch follows each key of the name; for a release, the version and branch follow the highlighted option. A name the model refuses is explained and cannot be submitted. If the version cannot be computed (no tag yet), the reason is shown and submitting fails with the usual error. The tags are read in the background and a key waits for them at most 150 ms ("still reading the tags"), so a slow API delays Esc by a fraction of a second at most; the result shows on a later key, and the name field refuses to submit until the tags are read.
- **Cancel:** Esc or Ctrl-C ends with `start cancelled: nothing was changed` and a non-zero exit.
- **`--branch-only`:** `release` and `support` are not offered.
- **`--no-interactive`:** only `start` has the flag so far.
- **Library:** `charm.land/huh/v2` (the v2 path of `charmbracelet/huh`). Its accessible mode is not used: it drops field errors, cannot be cancelled and accepts an invalid answer when the input ends. The forms are tested with simulated key input.

## 6. Errors and idempotency

| Failure | Behavior |
|---|---|
| Push fails (network, permissions) | The local branch stays. Re-running `start` resumes at the push. |
| PR creation fails | The branch stays pushed. Re-running `start` creates only the PR. |
| The branch exists with another base | Stop and show the difference. Never reset it. |
| Dirty working tree | Stop before switching branches. Never stash automatically. |
| Unknown branch type in `status`/`finish` | Explain the expected `<type>/<name>` form |
| `gh mate tag` fails after the merge | The merge is already done and is not reverted. `finish` reports it and `gh mate tag` is re-run without duplicating anything. `status` warns while the tag is missing. |

## 7. Security

- **Credentials:** none stored. Everything goes through `gh`'s authentication and git's configured remote.
- **Trusted hosts:** credentials are only sent to `github.com`, to `<name>.ghe.com` and to the hosts `gh` already knows (`hosts.yml` or `GH_HOST`). The host comes from `origin`, which a foreign repository controls, and `go-gh` hands out `GH_ENTERPRISE_TOKEN` for any host that is not `github.com`. Matching is exact: `*.github.com` is not treated as `github.com`.
- **Everything from outside is hostile:** the host, owner and repository name (from `origin`) and the login (from the API) are checked against strict patterns before they reach `git` or the terminal. So a value that starts with `-` is not read as an option (`git config` does that), and escape sequences cannot be printed. `git config` is also called with `--`.
- **Timeouts:** API requests have a 15-second limit.
- **Security gate:** `scripts/check.sh` runs before every commit and push (hooks in `.githooks/`, enabled with `scripts/install-hooks.sh`): `gofmt`, `go vet`, `staticcheck`, `gosec`, `govulncheck`, `go mod verify`, a secrets scan (over the staged blobs and the working tree, with a self-test, failing closed if the scan itself fails), pinned tool versions and tests with the race detector. `--no-verify` skips it, so CI must run it too.
- **Wrong account:** the per-clone registration (`gh mate init`) and its verification on every run prevent creating branches, PRs or tags with an account that does not belong. The only thing stored is the account name, in `.git/config`.
- **Force pushes:** only `--force-with-lease`, only on the user's own topic branch, never on `develop` or `main`.
- **Input validation:** the user's name goes through the name regex before it reaches `git` or the API. Processes are started with argument lists (`exec.Command`), never through a shell.
- **Destructive commands:** `abort` and `cleanup` ask for confirmation. Every `y/N` question first drops what was typed before it appeared, so a double tap on an earlier screen cannot answer it. `cleanup --json` prints `schema` (`1`), `dry_run`, `branches` (`branch`, `pull_request`, `state`, `deleted`), `kept` (`branch`, `reason`) and `warnings`; the progress and the question go to stderr, nothing is printed on stdout when it stops before deleting, and the document is printed even if a delete fails.

## 8. Testing

- **Runner:** `go test`.
- **Unit tests:**
    - name validation;
    - the model table: every type and target combination, valid and invalid;
    - parsing of the `.gh-mate` parameters, with and without the file;
    - computing the next version from tags.
- **Integration tests:**
    - each test creates a bare repository as `origin` in `t.TempDir()` and runs the real `git`;
    - the GitHub API is an `httptest` server, so no network or GHE is needed;
    - `go-gh` is pointed at it through an injected HTTP client.
- **TUI tests:** the `huh` forms are tested through their accessible mode or with simulated input. Non-interactive behavior is covered by the integration tests. The `dashboard` is tested by sending messages to its model and, once, simulated input to the real program; `teatest` is not used, to avoid another dependency.
- **Cases:**
    - `start` for every type;
    - re-running after a failed push and after a failed PR creation;
    - invalid names and names that are too long;
    - `check` on a `release/*` whose version went stale;
    - `tag` after a squash merge and after a merge commit: the tag points to `merge_commit_sha`;
    - `tag` re-run (same commit) and with an existing tag on another commit;
    - `tag` with a version that is no longer the next one;
    - `CHANGELOG.md` generation with the branch of each PR;
    - a dirty working tree;
    - `update` with a conflict;
    - `finish` with failing checks;
    - `abort` and `cleanup` confirmation;
    - `--no-interactive` with missing arguments.
- **CI matrix:** Windows, Linux and macOS.
- **Manual smoke test:** a sandbox repository on GHE before rolling the tool out.

## 9. Candidate capabilities (not committed)

**None of these ideas is part of the scope.** The priority is what we need to keep the Gitflow model in place. Each idea
below gets in only if it serves that goal.

| Capability | Possible use in `gh mate` |
|---|---|
| Dashboard (**built**: `gh mate dashboard`, §5) | `bubbletea` screen with the user's branches and PRs, their state, checks and review; keys run `ready`, `update`, `finish` and `abort` |
| Simulation (**built**: `--dry-run`) | Show what `start`, `finish`, `abort`, `cleanup`, `ready`, `update` and `tag` would do without pushing, merging or deleting anything. The up-front checks of the real run, no prompts, a read-only API client; it may `git fetch`. The changelog is not built; for a hotfix it says which version it would add |
| JSON output (**started**: `status --json`, `check --json`, `ready --json`, `finish --json`, `abort --json`, `update --json`, `tag --json`, `start --json`, `cleanup --json`, `commands --json`) | Scripts, CI and agents. `init`, `dashboard` and `commit-msg` have none on purpose: a one-time setup, an interactive screen and a git hook |
| Create the PR ready for review | Opt out of the draft default when needed |
| Exact branch name | Override the generated name, still validated against the §4 pattern |
| PR text | Override the generated title and body |
| Extra PR metadata | Added on top of the type's `label` |
| Behavior on an existing branch | Make the `start` resume behavior explicit and optional |
| Skip the fetch | Work offline or with a recent fetch |
| Worktrees | Open a hotfix without leaving the current feature (future improvement) |
| Task reference | Out of scope: the user types the name, and `gh mate` connects to no task manager |

**Discarded:**
- **The issue-driven model.** `gh mate` works from the branch type.
- **Inferring the type from labels**. In `gh mate` the type is always explicit.
- **User-global configuration.** Parameters belong to each repository, so they stay in `.gh-mate`.
- **Fork support.** The intended workflow does not need it.
- **Closing issues on merge.** It is not part of Gitflow.

## 10. Open questions

- [ ] **Blocking:** are draft PRs available on the organization's GHE plan? Without them R1 cannot be met. Confirm before implementing.
- [ ] **Blocking:** does the GHE version support organization-level required workflows (§4, Security)? If not, the check depends on `CODEOWNERS` over `.github/workflows/`.
- [x] ~~Should a release branch name carry the version, with CI taking it from there?~~ Resolved as a proposal: the name carries the version, CI computes it from the label and the latest tag, and `check` fails if they differ (§5, `start`).
- [x] ~~Does the PR title follow Conventional Commits?~~ Resolved: it is the name the user types; only with `commits.convention` does it get the prefix of the branch type (§4).
- [x] ~~Is the Jira key mandatory?~~ Resolved: no. The name is free.
- [ ] Which variations of the model must be supported, and which can be handled as `.gh-mate` parameters?
- [ ] Is `chore/` the only extra type needed, or is `docs/` needed too? Today `docs/` is not in the §4 table.
- [x] ~~Should PR operations go through the API or through the `gh` executable?~~ Resolved: through the API with `go-gh` (§3).
- [ ] What is the first version of a service with no tags?
- [x] ~~In a monorepo, is `CHANGELOG.md` one per service or a single one?~~ Resolved: a single one at the root; PRs are attributed by the folders declared in `.gh-mate` (§5, *Changelog*).
- [x] ~~In a monorepo, how does `gh mate tag` know the service of a `hotfix/*`, whose name does not carry it?~~ Resolved: from the PR's `service/<name>` label, set by `start`.
- [x] ~~How does a `hotfix/*` get into `CHANGELOG.md`, if there is no release branch to commit it on?~~ Resolved: `start hotfix` commits its section on the hotfix branch once the PR exists.
- [ ] Do the GHE rulesets let developers create `<service>/*` tags? If they restrict them, `gh mate tag` fails on permissions.
- [ ] Should `gh mate check` in CI verify something equivalent to the registration, for example that the Action's actor is the expected one? Today it is exempt.
- [ ] Should `init` be able to register several repositories at once (for example every clone in a directory)? Today it is one per clone.

## 11. Implementation order

1. **`check`, `start` and `tag`.** They deliver almost all the value (R1, R2, R3, R8) and validate the architecture end to end.
2. **`status`, `update`, `ready`, `finish`, `abort`, `cleanup`** (R4).
3. **Candidate capabilities from §9**, only if they still serve the model (the `dashboard` is built).

## 12. Findings of the end-to-end verification (2026-12-09)

- **Parallel hotfixes and releases:** two PRs in flight write their `CHANGELOG.md` section at the same place, so the second to land used to conflict. `gh mate update` now handles it when `CHANGELOG.md` is the only file in conflict and the PR is a release or hotfix whose section it can write again (same branch name, same label): it takes the target's copy of the file, writes the section of this PR again (a hotfix gets the next patch, as at `start`), merges and pushes. The merge is pushed before the section is written, because a release lists its PRs by asking GitHub about each commit. `update` ignores the user's `rerere` settings, so a conflict git would resolve from a recorded resolution is still recognised. Any other conflict, or one it cannot be sure about, stops as before and leaves the merge in progress for a person.
- **`status`** warns when the PR goes into a branch other than the one its type requires, as `check` and `finish` already refuse.
- **`init --conventional`** says so when `.gh-mate` already requires Conventional Commits.
- **`--dry-run`** also on `ready`, `update` and `tag`: each says its steps and writes nothing.
- **`gh mate commands [action]`** lists every action with its usage and each flag (type, default, meaning). It is read from the command tree, so it cannot differ from `--help`, and it needs no registered account. With `--json`: `schema` (`1`) and `actions` (`name`, `usage`, `description`, `flags` with `name`, `type`, `default`, `description`).
