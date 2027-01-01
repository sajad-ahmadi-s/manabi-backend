#!/usr/bin/env bash
set -Eeuo pipefail

# This script never chooses a database for you. SOURCE_DATABASE_URL is the
# source to back up, and RESTORE_DATABASE_URL must point to a disposable
# restore target. Do not point it at the live application database.
: "${SOURCE_DATABASE_URL:?Set SOURCE_DATABASE_URL to the database to back up}"
: "${RESTORE_DATABASE_URL:?Set RESTORE_DATABASE_URL to a disposable restore database}"

# The cluster system identifier is shared by replicas. The database OID is
# stable within a cluster, including when URLs use different hosts or users.
database_identity() {
  local identity
  if ! identity="$(psql --no-psqlrc --quiet --tuples-only --no-align \
    --set=ON_ERROR_STOP=1 --dbname="$1" \
    --command="SELECT system_identifier::text || ':' || oid::text FROM pg_control_system(), pg_database WHERE datname = current_database();")"; then
    echo "Cannot verify database identity; backup verification stopped." >&2
    return 1
  fi
  if [[ ! "$identity" =~ ^[0-9]+:[0-9]+$ ]]; then
    echo "Database identity was unavailable or ambiguous; backup verification stopped." >&2
    return 1
  fi
  printf '%s\n' "$identity"
}

verify_distinct_databases() {
  local source_identity restore_identity
  source_identity="$(database_identity "$SOURCE_DATABASE_URL")" || return 1
  restore_identity="$(database_identity "$RESTORE_DATABASE_URL")" || return 1
  if [[ "$source_identity" == "$restore_identity" ]]; then
    echo "Source and restore target identify the same database; refusing to continue." >&2
    return 1
  fi
  if [[ -n "${verified_source_identity:-}" ]] &&
    [[ "$source_identity" != "$verified_source_identity" || "$restore_identity" != "$verified_restore_identity" ]]; then
    echo "A database identity changed between checks; refusing to restore." >&2
    return 1
  fi
  verified_source_identity="$source_identity"
  verified_restore_identity="$restore_identity"
}

verify_distinct_databases

backup_file="${BACKUP_FILE:-./azmoon-saz-$(date -u +%Y%m%dT%H%M%SZ).dump}"
mkdir -p "$(dirname "$backup_file")"

echo "Creating PostgreSQL custom-format backup at $backup_file"
pg_dump --format=custom --no-owner --file="$backup_file" "$SOURCE_DATABASE_URL"

verify_distinct_databases
echo "Restoring into the explicitly supplied disposable target"
pg_restore --clean --if-exists --no-owner --dbname="$RESTORE_DATABASE_URL" "$backup_file"

echo "Verifying restored schema"
tables="$(psql "$RESTORE_DATABASE_URL" --tuples-only --no-align --command "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public';")"
if [[ "${tables//[[:space:]]/}" -lt 1 ]]; then
  echo "restore verification failed: no public tables found" >&2
  exit 1
fi
echo "restore verification passed: ${tables//[[:space:]]/} public tables"
