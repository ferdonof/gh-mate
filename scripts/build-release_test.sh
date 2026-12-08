#!/usr/bin/env bash
# Tests of build-release.sh. It builds two platforms only, to keep the gate fast.
set -uo pipefail
cd "$(dirname "$0")/.."

tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
failures=0
fail() { echo "FAIL: $1" >&2; failures=$((failures + 1)); }

for bad in "" v1 1.2.3 v1.2.3-rc1 v01.2.3 'v1.2.3;echo' '../v1.2.3' $'v1.2.3\nv2.0.0'; do
  out="$tmp/bad"
  if ./scripts/build-release.sh "$bad" "$out" >/dev/null 2>&1; then fail "accepted the tag $(printf %q "$bad")"; fi
  [ -e "$out" ] && fail "a refused tag $(printf %q "$bad") created output"
done

mkdir "$tmp/used" && : >"$tmp/used/old"
if ./scripts/build-release.sh v1.2.3 "$tmp/used" >/dev/null 2>&1; then fail "wrote into a directory that was not empty"; fi

# gh picks an extension's binary by the <os>-<arch> suffix of the asset name.
if PLATFORMS="linux/amd64 windows/arm64" ./scripts/build-release.sh v1.2.3 "$tmp/out" >/dev/null; then
  got="$(ls "$tmp/out" | LC_ALL=C sort | tr '\n' ' ')"
  want="checksums.txt gh-mate_v1.2.3_linux-amd64 gh-mate_v1.2.3_windows-arm64.exe "
  [ "$got" = "$want" ] || fail "assets are '$got', want '$want'"
  (cd "$tmp/out" && sha256sum --quiet -c checksums.txt) || fail "checksums do not match"
else
  fail "a valid build failed"
fi

if PLATFORMS="plan9/nope" ./scripts/build-release.sh v1.2.3 "$tmp/broken" >/dev/null 2>&1; then fail "a failed build reported success"; fi

# CDPATH must not redirect a relative output directory.
repo="$PWD"
mkdir "$tmp/cdp"
(cd "$tmp/cdp" && CDPATH=. PLATFORMS=linux/amd64 "$repo/scripts/build-release.sh" v1.2.3 rel >/dev/null 2>&1)
[ -f "$tmp/cdp/rel/gh-mate_v1.2.3_linux-amd64" ] || fail "CDPATH redirected the output"

# A directory that cannot be listed cannot be known to be empty.
mkdir "$tmp/hidden" && : >"$tmp/hidden/old" && chmod 300 "$tmp/hidden"
PLATFORMS=linux/amd64 ./scripts/build-release.sh v1.2.3 "$tmp/hidden" >/dev/null 2>&1
chmod 700 "$tmp/hidden"
[ "$(ls -A "$tmp/hidden")" = old ] || fail "wrote into a directory it could not list"

[ "$failures" -eq 0 ] || exit 1
echo "build-release: ok"
