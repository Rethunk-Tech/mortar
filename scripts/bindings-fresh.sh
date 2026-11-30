#!/usr/bin/env bash
# Generates the bindings the frontend imports but git does not track, unless the Go sources and the generator are
# what the last set came from. The Lingui catalogs are the caller's (`bun run --cwd frontend catalogs`; a frontend
# build compiles them itself).
# A frontend-only change, or a rerun on an unchanged tree, keeps the bindings instead of spending seconds on them.
set -euo pipefail
cd "$(dirname "$0")/.."
stamp=frontend/bindings/.inputs
want=$({
  wails3 version 2>&1
  # ls-files still lists a tracked file deleted in the working tree; hashing only what exists keeps an uncommitted
  # deletion from failing the gate.
  git ls-files -co --exclude-standard -z -- '*.go' go.mod go.sum scripts/erasable-bindings.ts |
    while IFS= read -r -d '' f; do [ -e "$f" ] && printf '%s\0' "$f"; done | xargs -0 sha1sum
} | sha1sum)
if [ "$(cat "$stamp" 2>/dev/null)" = "$want" ]; then
  exit 0
fi
bun run bindings
printf '%s\n' "$want" >"$stamp"
