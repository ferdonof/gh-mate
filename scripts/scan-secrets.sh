#!/usr/bin/env bash
# Looks for credentials in what is about to be committed. It reads the staged
# blobs (the index) AND the working tree, so a secret that was staged and then
# removed from disk is still caught. Exit codes: 0 clean, 1 secret found,
# 2 the scan itself failed. A failed scan never counts as clean.
set -uo pipefail

patterns='gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|-----BEGIN [A-Z ]*PRIVATE KEY-----|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|[Aa]uthorization: *[Bb]earer +[A-Za-z0-9._-]{20,}'
# These files describe the patterns, so they would match themselves.
excludes=(':!scripts/check.sh' ':!scripts/scan-secrets.sh' ':!scripts/scan-secrets_test.sh')

found=0
scan() {
  local out rc
  out="$(git grep "$@" -InE "$patterns" -- . "${excludes[@]}")"
  rc=$?
  case "$rc" in
    0) printf '%s\n' "$out"; found=1 ;;
    1) ;;
    *) echo "secret scan failed (git grep exit $rc)" >&2; exit 2 ;;
  esac
}

scan --cached                              # staged blobs
scan --no-index --exclude-standard         # working tree, honoring .gitignore

if [ "$found" -eq 1 ]; then echo "possible secret found above" >&2; exit 1; fi
