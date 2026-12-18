#!/bin/sh
# Back up the control plane's database to a dated file, check that the file can be read, and
# delete dumps older than KEEP_DAYS. Run it from cron or a systemd timer, as often as you can afford to
# lose data (hourly is cheap for a database of this size).
#
#   DATABASE_URL   the control plane's CP_DATABASE_URL (a role that can read every table)
#   BACKUP_DIR     where dumps go (created with mode 700; keep it off the database's own disk)
#   KEEP_DAYS      how long dumps are kept (default 14)
#   BACKUP_UPLOAD_CMD  optional: a program run with the finished dump's path to copy it somewhere else
#                  (aws s3 cp, restic, rclone...). Without one, the dump exists only on this machine.
#   PG_DUMP, PG_RESTORE  the programs to use (default: the ones on PATH)
#
# Put the password in ~/.pgpass or PGPASSFILE rather than in DATABASE_URL: a command line is visible
# to every user of the machine while it runs.
#
# This is only the database. The keys that make it readable are not in it: see docs/runbook.md,
# "What a backup must also contain".
set -eu

: "${DATABASE_URL:?set DATABASE_URL to the control plane's database}"
: "${BACKUP_DIR:?set BACKUP_DIR to the directory that keeps the dumps}"
KEEP_DAYS="${KEEP_DAYS:-14}"
PG_DUMP="${PG_DUMP:-pg_dump}"
PG_RESTORE="${PG_RESTORE:-pg_restore}"

case "$KEEP_DAYS" in
  '' | *[!0-9]*) echo "backup: KEEP_DAYS must be a whole number of days, got '$KEEP_DAYS'" >&2; exit 2 ;;
esac

umask 077
mkdir -p "$BACKUP_DIR"
chmod 700 "$BACKUP_DIR" 2>/dev/null || true

stamp=$(date -u +%Y%m%dT%H%M%SZ)
name="transform-cp-$stamp.dump"
partial="$BACKUP_DIR/.$name.partial"
trap 'rm -f "$partial"' EXIT INT TERM

# A custom-format dump is compressed and lets a restore pick what it needs.
"$PG_DUMP" --format=custom --no-owner --no-privileges --dbname "$DATABASE_URL" --file "$partial"

# A dump that cannot be listed cannot be restored: refuse to keep it.
if ! "$PG_RESTORE" --list "$partial" >/dev/null; then
  echo "backup: the dump cannot be read back; keeping nothing" >&2
  exit 1
fi

mv "$partial" "$BACKUP_DIR/$name"
(cd "$BACKUP_DIR" && sha256sum "$name" > "$name.sha256")
bytes=$(wc -c < "$BACKUP_DIR/$name" | tr -d ' ')

# Delete old dumps, and only ours: files that do not match the pattern are never touched.
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'transform-cp-*.dump' -mtime +"$KEEP_DAYS" | while read -r old; do
  rm -f -- "$old" "$old.sha256"
  echo "backup: removed $(basename "$old") (older than $KEEP_DAYS days)"
done

if [ -n "${BACKUP_UPLOAD_CMD:-}" ]; then
  "$BACKUP_UPLOAD_CMD" "$BACKUP_DIR/$name" || { echo "backup: the upload failed; the dump is still in $BACKUP_DIR" >&2; exit 1; }
fi

echo "backup ok: $BACKUP_DIR/$name ($bytes bytes)"
