#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p data/work data/output/replay
name=replay
silent_suffix=
review_args=()
for arg in "$@"; do
  if [[ "$arg" == "-no-official" ]]; then
    name=replay-no-official
    review_args+=("-no-official")
  fi
  if [[ "$arg" == "-silent" ]]; then
    silent_suffix=-silent
    review_args+=("-silent")
  fi
done
trace="data/output/replay/$name$silent_suffix.jsonl"
CGO_ENABLED=0 go build -o data/work/intercut-review.exe ./cmd/intercut-review
CGO_ENABLED=0 go build -o data/work/intercut-replay.exe ./cmd/intercut
data/work/intercut-replay.exe -config configs/kpl.samples.json -replay -trace "$trace" "$@"
data/work/intercut-review.exe -trace "$trace" -strict "${review_args[@]}"
