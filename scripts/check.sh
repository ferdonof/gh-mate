#!/usr/bin/env bash
# Security and quality gate. It runs before every commit and push (see
# scripts/install-hooks.sh). Nothing is committed or pushed if a step fails.
#
# Tools, pinned to exact versions (install once, no sudo). Bump them on purpose:
#   go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
#   go install github.com/securego/gosec/v2/cmd/gosec@v2.30.0
#   go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
export PATH="$(go env GOBIN):$(go env GOPATH)/bin:$PATH"

step() { printf '\n== %s\n' "$1"; }
need() { command -v "$1" >/dev/null || { echo "missing tool: $1 (install commands are in the header of scripts/check.sh)" >&2; exit 1; }; }
for t in govulncheck gosec staticcheck; do need "$t"; done

pinned() { # binary, expected module version, install path
  got="$(go version -m "$(command -v "$1")" | awk '/^\tmod\t/{print $3}')"
  if [ "$got" != "$2" ]; then echo "$1 is $got but $2 is pinned; run: go install $3@$2" >&2; exit 1; fi
}
step "pinned tool versions"
pinned govulncheck v1.10.0 golang.org/x/vuln/cmd/govulncheck
pinned gosec v2.30.0 github.com/securego/gosec/v2/cmd/gosec
pinned staticcheck v0.8.2 honnef.co/go/tools/cmd/staticcheck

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

step "secret scanner self-test"
./scripts/hook-env_test.sh # runs scan-secrets_test.sh

step "release build self-test"
./scripts/build-release_test.sh

step "secrets in the staged blobs and the working tree"
./scripts/scan-secrets.sh

step "files that usually hold credentials"
if git ls-files --cached --others --exclude-standard | grep -E '(^|/)(\.env[^/]*|.*\.pem|.*\.key|id_rsa.*|hosts\.yml)$'; then
  echo "file that usually holds credentials is tracked or about to be" >&2; exit 1
fi

step "tests with the race detector"
go test -race -count=1 ./...

printf '\nAll checks passed.\n'
