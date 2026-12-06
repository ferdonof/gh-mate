# gh-flow

`gh flow` is a GitHub CLI extension that guides developers through the Gitflow branch lifecycle and, with
`gh flow check` in CI, enforces the same model on the server.

**Status:** design draft, not implemented.

## Documents

| Document | English | Spanish |
|---|---|---|
| Tool design | [docs/gh-flow-design.en.md](docs/gh-flow-design.en.md) | [docs/gh-flow-design.es.md](docs/gh-flow-design.es.md) |

## Development

After cloning, enable the security gate once: `scripts/install-hooks.sh`. It runs `scripts/check.sh`
(format, vet, staticcheck, gosec, govulncheck, secrets scan, race tests) before every commit and push.
