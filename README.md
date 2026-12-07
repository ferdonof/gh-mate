# gh-flow

`gh flow` is a GitHub CLI extension that guides developers through the Gitflow branch lifecycle.

**Status:** first implementation. The local commands below work. Running `gh flow check` in CI, to enforce the model
on the server, is not implemented yet. GitHub Enterprise and branch protection rules are not verified.

## Install

There are no published releases yet, so build from a clone. It needs the Go version declared in `go.mod`, `git` and
an authenticated `gh`.

```sh
go build -o gh-flow .
gh extension install .
```

`gh flow` pushes with your `git` credentials; `gh auth setup-git` makes `git` use the `gh` session.

## Usage

Register each clone once with the account it must use. Every other command refuses to run until then, and checks on
each run that the active `gh` account is the registered one.

```sh
gh flow init --login <account>
gh flow start feature login --jira PROJ-31
gh flow status
gh flow ready
gh flow finish
```

| Command | What it does |
|---|---|
| `init [--login <account>]` | Registers the clone with its host, repository and account |
| `start <type> <name> [--jira <key>] [--title <title>]` | Creates the branch and its draft PR; types are `feature`, `bugfix`, `chore` and `hotfix` |
| `start release [<service>] <major\|minor\|patch>` | Starts a release, computing the version and the changelog |
| `status` | Shows the branch, its PR, checks, review and position; read only |
| `ready [--pr <n>]` | Marks the draft PR ready for review |
| `check [--pr <n>]` | Validates a PR against the branch model |
| `finish [--pr <n>] [--unreviewed]` | Merges a PR that passes the checks, cleans up and tags releases and hotfixes |
| `tag [--pr <n>]` | Tags a merged release or hotfix, publishes the GitHub Release and opens the sync PR |

`--jira` is required for `feature`, `bugfix` and `hotfix`. Run `gh flow <command> --help` for the details.

## Documents

| Document | English | Spanish |
|---|---|---|
| Tool design | [docs/gh-flow-design.en.md](docs/gh-flow-design.en.md) | [docs/gh-flow-design.es.md](docs/gh-flow-design.es.md) |

## Development

After cloning, enable the security gate once: `scripts/install-hooks.sh`. It runs `scripts/check.sh`
(format, vet, staticcheck, gosec, govulncheck, module verification, secrets scan, race tests) before every commit and
push.
