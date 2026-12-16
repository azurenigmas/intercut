#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOWORK=off

unformatted=$(gofmt -l cmd internal scripts/pip-eval scripts/relay-corpus)
if [[ -n "$unformatted" ]]; then
  printf 'Run gofmt -w on these files:\n%s\n' "$unformatted" >&2
  exit 1
fi
go mod tidy -diff
go mod verify
go build ./...
go vet ./...
go test -count=1 ./...
