#!/usr/bin/env sh
# Runs with $PWD = repo root.

: "${HUNKYARD_REVIEW_PATH:?missing HUNKYARD_REVIEW_PATH}"
: "${HUNKYARD_SESSION_KEY:=unknown}"
: "${HUNKYARD_MODE:=}"

log="$HOME/.hunkyard/reviews/approved.log"
mkdir -p "$(dirname "$log")"

ts=$(date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date 2>/dev/null || echo "?")
printf '%s\t%s\t%s\t%s\n' "$ts" "$HUNKYARD_SESSION_KEY" "$HUNKYARD_MODE" "$HUNKYARD_REVIEW_PATH" >>"$log"

echo "hunkyard: logged approval to $log" >&2