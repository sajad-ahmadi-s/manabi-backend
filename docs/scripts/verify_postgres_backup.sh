#!/usr/bin/env bash
set -Eeuo pipefail

# This script never chooses a database for you. SOURCE_DATABASE_URL is the
# source to back up, and RESTORE_DATABASE_URL must point to a disposable
# restore target. Do not point it at the live application database.
: "${SOURCE_DATABASE_URL:?Set SOURCE_DATABASE_URL to the database to back up}"
: "${RESTORE_DATABASE_URL:?Set RESTORE_DATABASE_URL to a disposable restore database}"

backup_file="${BACKUP_FILE:-./azmoon-saz-$(date -u +%Y%m%dT%H%M%SZ).dump}"
mkdir -p "$(dirname "$backup_file")"

echo "Creating PostgreSQL custom-format backup at $backup_file"
pg_dump --format=custom --no-owner --file="$backup_file" "$SOURCE_DATABASE_URL"

echo "Restoring into the explicitly supplied disposable target"
pg_restore --clean --if-exists --no-owner --dbname="$RESTORE_DATABASE_URL" "$backup_file"

echo "Verifying restored schema"
tables="$(psql "$RESTORE_DATABASE_URL" --tuples-only --no-align --command "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public';")"
if [[ "${tables//[[:space:]]/}" -lt 1 ]]; then
  echo "restore verification failed: no public tables found" >&2
  exit 1
fi
echo "restore verification passed: ${tables//[[:space:]]/} public tables"
