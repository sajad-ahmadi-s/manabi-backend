#!/usr/bin/env bash

# Small, dependency-free smoke load test for a staging API. It exercises the
# public readiness endpoint so it is safe to run before authentication data is
# prepared. Use a real load-testing tool (k6, vegeta, or Gatling) for capacity
# planning; this script is intended for repeatable release checks.
set -Eeuo pipefail

base_url="${BASE_URL:-http://localhost:8080}"
requests="${REQUESTS:-100}"
concurrency="${CONCURRENCY:-10}"

if ! [[ "$requests" =~ ^[0-9]+$ && "$requests" -gt 0 ]]; then
  echo "REQUESTS must be a positive integer" >&2
  exit 2
fi
if ! [[ "$concurrency" =~ ^[0-9]+$ && "$concurrency" -gt 0 ]]; then
  echo "CONCURRENCY must be a positive integer" >&2
  exit 2
fi

export base_url

run_request() {
  curl --silent --show-error --output /dev/null --write-out '%{http_code}\n' \
    --max-time 10 "$base_url/readyz"
}
export -f run_request

status_file="$(mktemp)"
trap 'rm -f "$status_file"' EXIT
seq "$requests" | xargs -P "$concurrency" -I{} bash -c 'run_request' >"$status_file"

total="$(wc -l <"$status_file" | tr -d ' ')"
success="$(awk '$1 == 200 { count++ } END { print count + 0 }' "$status_file")"
failed=$((total - success))
printf 'readiness load test: total=%s success=%s failed=%s concurrency=%s\n' \
  "$total" "$success" "$failed" "$concurrency"

if [[ "$total" -eq 0 || "$failed" -ne 0 ]]; then
  exit 1
fi
