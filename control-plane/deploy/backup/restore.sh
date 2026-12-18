#!/bin/sh
# Restore a dump into an EMPTY database (a disaster, or a move to a new server). Stop every role
# (api, worker, edge) first: nothing may write while this runs.
#
#   TARGET_DATABASE_URL  the new, empty database the control plane will use
#   PG_RESTORE, PSQL     the programs to use
#
# usage: restore.sh DUMP_FILE
#
# It refuses a database that already has tables. Restoring over a live system is something to do
# by hand, with a person looking at it.
set -eu

: "${TARGET_DATABASE_URL:?set TARGET_DATABASE_URL to the empty database to restore into}"
PG_RESTORE="${PG_RESTORE:-pg_restore}"
PSQL="${PSQL:-psql}"
file="${1:?usage: restore.sh DUMP_FILE}"
[ -f "$file" ] || { echo "restore: $file does not exist" >&2; exit 1; }

if [ -f "$file.sha256" ]; then
  (cd "$(dirname "$file")" && sha256sum -c "$(basename "$file").sha256" >/dev/null) \
    || { echo "restore: $file does not match its checksum; not restoring" >&2; exit 1; }
fi

tables=$("$PSQL" "$TARGET_DATABASE_URL" -qAt -v ON_ERROR_STOP=1 -c "select count(*) from information_schema.tables where table_schema = 'public'")
if [ "$tables" != "0" ]; then
  echo "restore: the target database already has $tables tables; restore into an empty one" >&2
  exit 1
fi

"$PG_RESTORE" --no-owner --no-privileges --exit-on-error --single-transaction --dbname "$TARGET_DATABASE_URL" "$file"
version=$("$PSQL" "$TARGET_DATABASE_URL" -qAt -c "select coalesce(max(version_id), 0) from goose_db_version where is_applied")
echo "restore ok: schema version $version. Start the roles with CP_AUTO_MIGRATE unset, then run 'transform-cp migrate' if a newer version is deployed."
