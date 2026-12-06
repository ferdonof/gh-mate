#!/usr/bin/env bash
# Security and quality gate. It runs before every commit and push (see
# scripts/install-hooks.sh). Nothing is committed or pushed if a step fails.
#
# Tools (install once, no sudo):
#   go install golang.org/x/vuln/cmd/govulncheck@latest
#   go install github.com/securego/gosec/v2/cmd/gosec@latest
#   go install honnef.co/go/tools/cmd/staticcheck@latest
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
export PATH="$(go env GOBIN):$(go env GOPATH)/bin:$PATH"

step() { printf '\n== %s\n' "$1"; }
need() { command -v "$1" >/dev/null || { echo "missing tool: $1 (install commands are in the header of scripts/check.sh)" >&2; exit 1; }; }
for t in govulncheck gosec staticcheck; do need "$t"; done

step "gofmt"
unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then echo "not formatted:" >&2; echo "$unformatted" >&2; exit 1; fi

step "go vet"
go vet ./...

step "go mod verify (dependency checksums)"
go mod verify

step "staticcheck"
staticcheck ./...

step "gosec (security analyzer)"
gosec -quiet -severity low -confidence low ./...

step "govulncheck (known vulnerabilities in dependencies and the standard library)"
govulncheck ./...

step "secrets in tracked and staged files"
patterns='gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|-----BEGIN [A-Z ]*PRIVATE KEY-----|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|[Aa]uthorization: *[Bb]earer +[A-Za-z0-9._-]{20,}'
if git ls-files -z --cached --others --exclude-standard | grep -zv '^scripts/check.sh$' | xargs -0 -r grep -InE "$patterns" ; then
  echo "possible secret found above" >&2; exit 1
fi
if git ls-files --cached --others --exclude-standard | grep -E '(^|/)(\.env[^/]*|.*\.pem|.*\.key|id_rsa.*|hosts\.yml)$'; then
  echo "file that usually holds credentials is tracked or about to be" >&2; exit 1
fi

step "tests with the race detector"
go test -race -count=1 ./...

printf '\nAll checks passed.\n'
