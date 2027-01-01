#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
unformatted=$(find . -name '*.go' -not -path './.git/*' -not -path './vendor/*' -exec gofmt -l {} +)
if [ -n "$unformatted" ]; then
  printf '%s\n' "$unformatted" >&2
  exit 1
fi
go test ./...
go vet ./...
bash scripts/test_backup_guard.sh
