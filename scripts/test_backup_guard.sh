#!/usr/bin/env bash
set -Eeuo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
test_dir="$(mktemp -d "${TMPDIR:-/tmp}/manabi-backup-guard.XXXXXXXX")"
trap 'rm -rf -- "$test_dir"' EXIT
mkdir -p "$test_dir/bin"

cat > "$test_dir/bin/psql" <<'MOCK'
#!/usr/bin/env bash
set -eu
count_file="$CASE_DIR/count"
count=0
if [[ -f "$count_file" ]]; then read -r count < "$count_file"; fi
count=$((count + 1))
printf '%s\n' "$count" > "$count_file"
if [[ "$*" != *pg_control_system* ]]; then printf '3\n'; exit 0; fi
case "$SCENARIO:$count" in
  same:*) printf '100:42\n' ;;
  unavailable:2) exit 1 ;;
  malformed:2) printf 'unexpected\n' ;;
  rerouted:4) printf '100:44\n' ;;
  *:1|*:3) printf '100:42\n' ;;
  *) printf '100:43\n' ;;
esac
MOCK
cat > "$test_dir/bin/pg_dump" <<'MOCK'
#!/usr/bin/env bash
set -eu
touch "$CASE_DIR/dump-called"
MOCK
cat > "$test_dir/bin/pg_restore" <<'MOCK'
#!/usr/bin/env bash
set -eu
touch "$CASE_DIR/restore-called"
MOCK
chmod +x "$test_dir/bin/psql" "$test_dir/bin/pg_dump" "$test_dir/bin/pg_restore"

run_case() {
  local scenario="$1" expected="$2"
  local case_dir="$test_dir/$scenario" status=0
  mkdir -p "$case_dir"
  env PATH="$test_dir/bin:$PATH" CASE_DIR="$case_dir" SCENARIO="$scenario" \
    SOURCE_DATABASE_URL='postgres://source' RESTORE_DATABASE_URL='postgres://target' \
    BACKUP_FILE="$case_dir/backup.dump" \
    bash "$repo_root/docs/scripts/verify_postgres_backup.sh" >"$case_dir/output" 2>&1 || status=$?
  if [[ "$expected" == success ]]; then
    [[ "$status" -eq 0 && -f "$case_dir/dump-called" && -f "$case_dir/restore-called" ]] || {
      echo "FAIL: $scenario should complete backup and restore" >&2; cat "$case_dir/output" >&2; return 1;
    }
  else
    [[ "$status" -ne 0 && ! -f "$case_dir/restore-called" ]] || {
      echo "FAIL: $scenario should stop before restore" >&2; cat "$case_dir/output" >&2; return 1;
    }
    if [[ "$scenario" != rerouted && -f "$case_dir/dump-called" ]]; then
      echo "FAIL: $scenario should stop before backup" >&2; return 1
    fi
    if [[ "$scenario" == rerouted && ! -f "$case_dir/dump-called" ]]; then
      echo "FAIL: rerouted should stop after backup and before restore" >&2; return 1
    fi
  fi
  echo "PASS: $scenario"
}

run_case same failure
run_case unavailable failure
run_case malformed failure
run_case rerouted failure
run_case distinct success
