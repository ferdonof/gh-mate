#!/usr/bin/env bash
# Runs the secret scanner self-test the way a git hook would: with the variables
# that bind git to one repository set. The self-test creates its own temporary
# repositories and must not touch the surrounding one, played here by a decoy.
set -euo pipefail
cd "$(dirname "$0")/.."

vars="$(git rev-parse --local-env-vars)"
# shellcheck disable=SC2086 # one variable name per word
unset $vars

decoy="$(mktemp -d)"
trap 'rm -rf -- "$decoy"' EXIT
git -C "$decoy" init -q
echo kept >"$decoy/kept.txt"
git -C "$decoy" add kept.txt
state() { sha256sum "$decoy/.git/index" "$decoy/.git/config" "$decoy/.git/HEAD"; }
before="$(state)"

# git commit -a sets the index; a linked worktree sets the repository too.
status=0
GIT_DIR="$decoy/.git" GIT_INDEX_FILE="$decoy/.git/index" ./scripts/scan-secrets_test.sh || status=$?

if [ "$(state)" != "$before" ]; then
  echo "FAIL: the self-test wrote into the surrounding repository" >&2; exit 1
fi
exit "$status"
