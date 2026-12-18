#!/usr/bin/env bash
#
# Takes a compressed backup of the Locazar Postgres database.
#
# Meant to run from cron every 15 days (see docs/DB_BACKUP.md). It reads the
# same DB_* settings the API uses from the .env file, so it works whether the
# database is on this machine or a managed one.
#
# What it does, in order:
#   1. refuses to start if another backup is still running;
#   2. refuses to start if the disk is short of space (a backup must never be
#      the thing that fills the disk);
#   3. dumps to a ".partial" file, checks the dump can be read back, and only
#      then gives it its final name;
#   4. keeps the newest KEEP backups and deletes older ones (only files this
#      script made: mandi_*.dump).
#
# Every setting can be overridden from the environment:
#   ENV_FILE     path to the .env file         (default: ../.env next to this script)
#   BACKUP_DIR   where backups are stored      (default: $HOME/db_backups)
#   KEEP         how many backups to keep      (default: 4, about 2 months at 15 days)
#   MIN_FREE_MB  free space required to start  (default: 5000)
#   PGSSLMODE    prefer | require | disable... (default: prefer; verify-full when
#                DB_SSL_ROOT_CERT is set in .env, like the API)
#
# Exit code 0 = backup made. Anything else = no new backup; the reason is in
# the log ($BACKUP_DIR/backup.log).

set -euo pipefail
umask 077   # backups hold customer data: readable by the owner only

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${ENV_FILE:-$SCRIPT_DIR/../.env}"
BACKUP_DIR="${BACKUP_DIR:-$HOME/db_backups}"
KEEP="${KEEP:-4}"
MIN_FREE_MB="${MIN_FREE_MB:-5000}"

mkdir -p "$BACKUP_DIR"
LOG="$BACKUP_DIR/backup.log"

log() { printf '%s  %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" | tee -a "$LOG" >&2; }
die() { log "FAILED: $*"; exit 1; }

# Read one value from the .env file without running it as shell code.
env_value() {
  local key="$1" line
  line="$(grep -E "^[[:space:]]*${key}[[:space:]]*=" "$ENV_FILE" 2>/dev/null | tail -1 || true)"
  line="${line#*=}"
  line="${line%$'\r'}"
  # trim surrounding spaces and one pair of quotes
  line="$(printf '%s' "$line" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/")"
  printf '%s' "$line"
}

[ -r "$ENV_FILE" ] || die "cannot read $ENV_FILE (set ENV_FILE=/path/to/.env)"
command -v pg_dump >/dev/null    || die "pg_dump not found (install postgresql-client)"
command -v pg_restore >/dev/null || die "pg_restore not found (install postgresql-client)"
case "$KEEP" in ''|*[!0-9]*) die "KEEP must be a number, got '$KEEP'";; esac
[ "$KEEP" -ge 1 ] || die "KEEP must be at least 1"

DB_HOST="$(env_value DB_HOST)"
DB_PORT="$(env_value DB_PORT)"
DB_NAME="$(env_value DB_NAME)"
DB_USER="$(env_value DB_USER)"
DB_PASSWORD="$(env_value DB_PASSWORD)"
DB_SSL_ROOT_CERT="$(env_value DB_SSL_ROOT_CERT)"
[ -n "$DB_HOST" ] && [ -n "$DB_NAME" ] && [ -n "$DB_USER" ] || die "DB_HOST, DB_NAME and DB_USER must be set in $ENV_FILE"
DB_PORT="${DB_PORT:-5432}"

# 1. One backup at a time. A lock folder is used because mkdir is atomic on
#    every system; a lock left by a crashed run is detected and cleared.
LOCKDIR="$BACKUP_DIR/.backup.lock"
if ! mkdir "$LOCKDIR" 2>/dev/null; then
  old_pid="$(cat "$LOCKDIR/pid" 2>/dev/null || true)"
  if [ -n "$old_pid" ] && kill -0 "$old_pid" 2>/dev/null; then
    die "another backup is still running (pid $old_pid)"
  fi
  log "clearing a stale lock left by pid ${old_pid:-unknown}"
  rm -rf "$LOCKDIR"
  mkdir "$LOCKDIR" 2>/dev/null || die "could not take the lock at $LOCKDIR"
fi
echo "$$" >"$LOCKDIR/pid"
release() { rm -rf "$LOCKDIR"; }
trap release EXIT

# 2. Enough disk space to even start.
free_mb="$(df -Pm "$BACKUP_DIR" | awk 'NR==2 {print $4}')"
[ "${free_mb:-0}" -ge "$MIN_FREE_MB" ] || die "only ${free_mb:-0} MB free in $BACKUP_DIR, need at least $MIN_FREE_MB MB"

# Credentials go to pg_dump through the environment, never the command line
# (a command line is visible to every user via ps).
export PGPASSWORD="$DB_PASSWORD"
if [ -n "$DB_SSL_ROOT_CERT" ]; then
  export PGSSLMODE="verify-full" PGSSLROOTCERT="$DB_SSL_ROOT_CERT"
else
  export PGSSLMODE="${PGSSLMODE:-prefer}"
fi

stamp="$(date '+%Y-%m-%d_%H%M%S')"
final="$BACKUP_DIR/mandi_${stamp}.dump"
partial="$final.partial"
cleanup() { rm -f "$partial"; release; }
trap cleanup EXIT

log "starting backup of $DB_NAME on $DB_HOST:$DB_PORT (pg_dump $(pg_dump --version | awk '{print $3}'))"

# 3. Dump (custom format: compressed, and restorable in whole or in part).
if ! pg_dump --host "$DB_HOST" --port "$DB_PORT" --username "$DB_USER" --dbname "$DB_NAME" \
     --format=custom --compress=6 --no-owner --file "$partial" 2>>"$LOG"; then
  tail -n 6 "$LOG" >&2   # show the cause on screen, not only in the log
  die "pg_dump failed (cause shown above, also in $LOG)"
fi
[ -s "$partial" ] || die "the dump is empty"
# Prove the file can be read back before trusting it.
if ! pg_restore --list "$partial" >/dev/null 2>>"$LOG"; then
  tail -n 4 "$LOG" >&2   # show the cause on screen, not only in the log
  die "the dump could not be read back; it was discarded (pg_dump $(pg_dump --version | awk '{print $3}'), pg_restore $(pg_restore --version | awk '{print $3}'): both must be the same version as the database server, or newer)"
fi

mv "$partial" "$final"
trap release EXIT
size="$(du -h "$final" | cut -f1)"
log "OK: $final ($size)"

# 4. Keep the newest $KEEP, remove older ones. Only this script's own files.
old="$(ls -1t "$BACKUP_DIR"/mandi_*.dump 2>/dev/null | tail -n +"$((KEEP + 1))" || true)"
if [ -n "$old" ]; then
  printf '%s\n' "$old" | while IFS= read -r f; do
    rm -f -- "$f" && log "removed old backup $f"
  done
fi

# Keep the log from growing without end.
if [ -f "$LOG" ] && [ "$(wc -l <"$LOG")" -gt 2000 ]; then
  tail -n 1000 "$LOG" >"$LOG.tmp" && mv "$LOG.tmp" "$LOG"
fi
