#!/usr/bin/env bash
# Builds the binaries of a release, named the way `gh extension install` picks
# them: gh-mate_<tag>_<os>-<arch>[.exe].
#
# Usage: scripts/build-release.sh vX.Y.Z <empty-or-new-directory>
set -euo pipefail
unset CDPATH

tag="${1:-}"
out="${2:-}"
number='(0|[1-9][0-9]*)'
if [[ ! "$tag" =~ ^v${number}\.${number}\.${number}$ ]]; then
  echo "the tag must be vX.Y.Z" >&2; exit 2
fi
refuse_output() { echo "the output directory must be new or empty" >&2; exit 2; }
[ -n "$out" ] || refuse_output
if [ -e "$out" ]; then
  listing="$(ls -A -- "$out")" || refuse_output # unreadable is not empty
  [ -z "$listing" ] || refuse_output
fi
mkdir -p -- "$out"
out="$(cd -- "$out" && pwd)"
cd "$(dirname "$0")/.."

platforms="${PLATFORMS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}"
for platform in $platforms; do
  os="${platform%/*}"
  arch="${platform#*/}"
  ext=""
  [ "$os" = windows ] && ext=".exe"
  echo "building $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath -ldflags '-s -w' \
    -o "$out/gh-mate_${tag}_${os}-${arch}${ext}" .
done

(cd "$out" && sha256sum gh-mate_* >checksums.txt)
