#!/bin/sh
# Prove that the newest dump (or the one named) restores: load it into a scratch database, read it
# back, and delete the scratch database. A backup nobody has restored is a hope, not a backup:
# run this on a schedule (daily is right) and alert when it fails.
#
#   ADMIN_DATABASE_URL  a URL of any database on a server where the role may create databases
#   BACKUP_DIR          where backup.sh puts dumps (used when no file is named)
#   EXPECTED_SCHEMA_VERSION  optional: fail unless the dump is at least this migration (the number of
#                       the newest file in internal/store/migrations your running version has)
#   PG_RESTORE, PSQL    the programs to use
#
# usage: restore-check.sh [DUMP_FILE]
set -eu

: "${ADMIN_DATABASE_URL:?set ADMIN_DATABASE_URL to a database on the server used for the check}"
PG_RESTORE="${PG_RESTORE:-pg_restore}"
PSQL="${PSQL:-psql}"

file="${1:-}"
if [ -z "$file" ]; then
  : "${BACKUP_DIR:?name a dump file or set BACKUP_DIR}"
  file=$(find "$BACKUP_DIR" -maxdepth 1 -type f -name 'transform-cp-*.dump' | sort | tail -n 1)
  [ -n "$file" ] || { echo "restore-check: no dump in $BACKUP_DIR" >&2; exit 1; }
fi
[ -f "$file" ] || { echo "restore-check: $file does not exist" >&2; exit 1; }

# The checksum written next to the dump catches a file that rotted or was cut short on the way.
if [ -f "$file.sha256" ]; then
  (cd "$(dirname "$file")" && sha256sum -c "$(basename "$file").sha256" >/dev/null) \
    || { echo "restore-check: $file does not match its checksum" >&2; exit 1; }
fi

scratch="transform_cp_restore_check_$$"
# The scratch database's URL is the admin URL with the database name swapped.
scratch_url=$(printf '%s' "$ADMIN_DATABASE_URL" | sed -E "s#^(postgres(ql)?://[^/]+)/[^?]*#\\1/$scratch#")
[ "$scratch_url" != "$ADMIN_DATABASE_URL" ] || { echo "restore-check: ADMIN_DATABASE_URL must be a postgres:// URL" >&2; exit 2; }

cleanup() { "$PSQL" "$ADMIN_DATABASE_URL" -q -c "drop database if exists $scratch" >/dev/null 2>&1 || true; }
trap cleanup EXIT INT TERM

"$PSQL" "$ADMIN_DATABASE_URL" -q -v ON_ERROR_STOP=1 -c "create database $scratch"
"$PG_RESTORE" --no-owner --no-privileges --exit-on-error --single-transaction --dbname "$scratch_url" "$file"

q() { "$PSQL" "$scratch_url" -qAt -v ON_ERROR_STOP=1 -c "$1"; }

version=$(q "select coalesce(max(version_id), 0) from goose_db_version where is_applied")
if [ -n "${EXPECTED_SCHEMA_VERSION:-}" ] && [ "$version" -lt "$EXPECTED_SCHEMA_VERSION" ]; then
  echo "restore-check: the dump is at migration $version, older than the expected $EXPECTED_SCHEMA_VERSION" >&2
  exit 1
fi

# Counts of the tables a restore must bring back. A dump of an empty database restores fine and is
# useless, so the numbers are printed for a person or a monitor to judge.
echo "restore-check: $(basename "$file") restored; schema version $version"
for t in users orgs projects services service_envs hosts deployments env_vars; do
  echo "  $t: $(q "select count(*) from $t")"
done
echo "restore-check ok"
