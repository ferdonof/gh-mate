#!/usr/bin/env bash
# Self-test of scan-secrets.sh. Fake tokens are built at run time so this file
# never contains one. Exit codes under test: 0 clean, 1 secret found, 2 scan error.
set -uo pipefail
# A git hook exports variables that bind git to its repository; the temporary
# repositories below would read and write that one instead.
vars="$(git rev-parse --local-env-vars)" || { echo "FAIL: cannot isolate from the surrounding repository" >&2; exit 1; }
# shellcheck disable=SC2086 # one variable name per word
unset $vars
SCAN="$(cd "$(dirname "$0")" && pwd)/scan-secrets.sh"
TOKEN="ghp_$(printf 'a%.0s' {1..36})"
fails=0

repo() { d="$(mktemp -d)"; git -C "$d" init -q; cd "$d" || exit 1; }
expect() { # name, expected exit code
  "$SCAN" >/dev/null 2>&1; rc=$?
  if [ "$rc" -ne "$2" ]; then echo "FAIL: $1 (expected $2, got $rc)"; fails=$((fails+1)); else echo "ok:   $1"; fi
  cd / && rm -rf "$d"
}

repo; echo hello > a.txt; git add .; expect "clean repository" 0
repo; echo "x=$TOKEN" > a.txt; git add .; expect "secret in a tracked file" 1
repo; echo "x=$TOKEN" > a.txt; git add a.txt; rm a.txt; expect "secret staged and then deleted from the working tree" 1
repo; echo "x=$TOKEN" > a.txt; echo ok > b.txt; git add .; rm b.txt; expect "secret next to a file missing from the working tree (the old xargs fail-open)" 1
repo; echo "x=$TOKEN" > new.txt; expect "secret in an untracked file" 1
repo; echo "x=$TOKEN" > ignored.txt; echo ignored.txt > .gitignore; git add .gitignore; expect "secret only in an ignored file" 0
repo; echo "x=$TOKEN" > a.txt; for i in $(seq 1 3000); do echo "$i" > "f$i.txt"; done; git add .; expect "secret among thousands of files" 1
repo; printf -- '-----BEGIN %s PRIVATE KEY-----\n' RSA > k.txt; git add .; expect "private key" 1
d="$(mktemp -d)"; cd "$d" || exit 1; expect "not a git repository must fail closed" 2

[ "$fails" -eq 0 ] && echo "scan-secrets: all cases passed" || { echo "scan-secrets: $fails case(s) failed"; exit 1; }
