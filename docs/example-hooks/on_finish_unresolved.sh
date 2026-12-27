#!/usr/bin/env sh
# Runs with $PWD = the repo root, so $HUNKYARD_FILES_WITH_COMMENTS
# (repo-relative, newline-separated) can be copied directly.

set -eu

: "${HUNKYARD_REVIEW_PATH:?missing HUNKYARD_REVIEW_PATH}"
: "${HUNKYARD_SESSION_KEY:?missing HUNKYARD_SESSION_KEY}"
: "${HUNKYARD_UNRESOLVED_COUNT:=0}"

if [ "$HUNKYARD_UNRESOLVED_COUNT" -eq 0 ]; then
  exit 0
fi

dest="$HOME/.hunkyard/reviews/references/$HUNKYARD_SESSION_KEY"
mkdir -p "$dest"

cp "$HUNKYARD_REVIEW_PATH" "$dest/review.json"

if [ -n "${HUNKYARD_FILES_WITH_COMMENTS:-}" ]; then
  printf '%s\n' "$HUNKYARD_FILES_WITH_COMMENTS" | while IFS= read -r f; do
    [ -n "$f" ] || continue
    [ -f "$f" ] || continue
    mkdir -p "$dest/files/$(dirname "$f")"
    cp "$f" "$dest/files/$f"
  done
else
  if command -v jq >/dev/null 2>&1; then
    jq -r '.files_with_comments[]?' | while IFS= read -r f; do
      [ -n "$f" ] || continue
      [ -f "$f" ] || continue
      mkdir -p "$dest/files/$(dirname "$f")"
      cp "$f" "$dest/files/$f"
    done
  fi
fi

echo "hunkyard: snapshotted $HUNKYARD_UNRESOLVED_COUNT unresolved comment(s) to $dest" >&2