#!/bin/sh
# Nightly encrypted Postgres dump. Runs forever inside the backup container.
#
# Output: /backups/wasched-YYYYmmdd-HHMM.dump.age (newest 14 kept).
# The database holds WhatsApp device keys (full account access), so dumps are
# encrypted to BACKUP_AGE_RECIPIENT (an age public key); keep the private key
# OFF the server.
#
# Restore:
#   age -d -i key.txt wasched-YYYYmmdd-HHMM.dump.age > wasched.dump
#   docker compose exec -T db pg_restore -U wasched -d wasched --clean --if-exists < wasched.dump
set -eu

: "${BACKUP_AGE_RECIPIENT:?BACKUP_AGE_RECIPIENT is required}"
: "${POSTGRES_PASSWORD:?POSTGRES_PASSWORD is required}"
KEEP="${BACKUP_KEEP:-14}"
export PGHOST=db PGUSER=wasched PGDATABASE=wasched PGPASSWORD="$POSTGRES_PASSWORD"

backup_once() {
	out="/backups/wasched-$(date +%Y%m%d-%H%M).dump.age"
	tmp="$out.tmp"
	if pg_dump -Fc | age -r "$BACKUP_AGE_RECIPIENT" >"$tmp"; then
		mv "$tmp" "$out"
		echo "backup written: $out"
	else
		rm -f "$tmp"
		echo "backup FAILED" >&2
		return 1
	fi
	# prune: keep newest $KEEP
	ls -1t /backups/wasched-*.dump.age 2>/dev/null | tail -n +"$((KEEP + 1))" | while read -r f; do rm -f "$f"; done
}

if [ "${1:-}" = "--once" ]; then
	backup_once
	exit $?
fi

while true; do
	now=$(date +%s)
	next=$(date -d "today 03:00" +%s)
	[ "$next" -le "$now" ] && next=$(date -d "tomorrow 03:00" +%s)
	echo "next backup at $(date -d "@$next")"
	sleep "$((next - now))"
	backup_once || true
done
