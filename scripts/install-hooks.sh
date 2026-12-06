#!/usr/bin/env bash
# Points git at the versioned hooks, so the security gate runs on every
# commit and push of this clone. Run it once after cloning.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
git config --local core.hooksPath .githooks
echo "Hooks installed: scripts/check.sh now runs before every commit and push."
