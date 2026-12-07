#!/bin/sh
# Prints release notes for a tag: the commits since the previous tag, grouped by Conventional Commits type.
# Usage: scripts/release-notes.sh <tag>
set -eu

tag=${1:?usage: scripts/release-notes.sh <tag>}
previous=$(git describe --tags --abbrev=0 "$tag^" 2>/dev/null || true)
if [ -n "$previous" ]; then range="$previous..$tag"; else range=$tag; fi

# "feat(client): add x" becomes "client: add x"; a subject without a scope keeps only its description.
subjects() {
  git log --reverse --format=%s "$range" | grep -E "$1" | sed -E 's/^[a-z]+(\(([^)]*)\))?!?: (.*)$/\2: \3/; s/^: //; s/^/- /' || true
}

section() {
  lines=$(subjects "$2")
  [ -n "$lines" ] && printf '### %s\n\n%s\n\n' "$1" "$lines"
  return 0
}

section Features '^feat(\(|!|:)'
section Fixes '^fix(\(|!|:)'
section Documentation '^docs(\(|!|:)'
section Other '^(refactor|perf|style|test|build|ci|chore)(\(|!|:)'
if [ -n "$previous" ]; then
  printf '**Full changes**: https://github.com/Woo0ood/claude-code-desktop-remote/compare/%s...%s\n' "$previous" "$tag"
fi
