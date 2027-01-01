#!/bin/sh
# Runs inside the backup container:
#   daily         a backup whenever the newest is a day old
#   now           a backup straight away
#   recent        fails when the newest is older than 26 hours
#   load FILE DB  puts a backup into a new database
#   swap DB       makes that database the live one and keeps the old one
set -eu
umask 077
dir=/backups

say() { echo "$(date -u '+%Y-%m-%d %H:%M:%S') $*"; }
sql() { psql -X -q -v ON_ERROR_STOP=1 -d postgres "$@"; }
free() { df -Pk "$dir" | awk 'NR==2 {print $4}'; } # in KB
newer_than() { [ -n "$(find "$dir" -maxdepth 1 -name 'crewhatch-*.dump' -mmin "-$1")" ]; }

backup() {
	# An empty database is nothing to keep, and must never push out good backups.
	if [ "$(psql -X -Atq -d crewhatch -c 'select exists (select from users)' 2>/dev/null)" != t ]; then
		say "NO BACKUP: there are no accounts yet, or the database can't be read."
		return 1
	fi
	# A full disk would stop the database too, so keep 1 GB free.
	size=$(sql -Atc "select pg_database_size('crewhatch') / 1024")
	if [ "$(free)" -lt $((size + 1048576)) ]; then
		say "NO BACKUP: the disk has too little space left. Make room, or lower BACKUP_DAYS in .env."
		return 1
	fi
	file="$dir/crewhatch-$(date -u +%Y%m%d-%H%M%S).dump"
	part="$file.$$.part"
	# Reading all of it back shows that it is whole.
	if pg_dump -Fc -d crewhatch -f "$part" && pg_restore -f /dev/null "$part"; then
		mv "$part" "$file"
	else
		rm -f "$part"
		say "NO BACKUP: it couldn't be written or read back."
		return 1
	fi
	say "backup ready: backups/${file##*/} ($(du -h "$file" | cut -f1))"
	# Old ones go only after a new one is safe.
	find "$dir" -maxdepth 1 -name 'crewhatch-*.dump' -mtime "+$BACKUP_DAYS" -delete
}

case "${1:-}" in
daily)
	find "$dir" -maxdepth 1 -name 'crewhatch-*.part' -delete # left by a stop halfway
	while :; do
		newer_than 1435 || backup || say "trying again in 10 minutes"
		sleep 600
	done
	;;
now) backup ;;
recent) newer_than 1560 ;;
load)
	file="$dir/$2"
	pg_restore -f /dev/null "$file" || { say "This backup is damaged. Nothing was changed."; exit 1; }
	if [ "$(free)" -lt $(($(du -k "$file" | cut -f1) * 3 + 1048576)) ]; then
		say "The disk has too little space left for this. Nothing was changed."
		exit 1
	fi
	sql -c "create database \"$3\""
	if ! pg_restore --no-owner --exit-on-error --single-transaction -d "$3" "$file" ||
		! psql -X -Atq -v ON_ERROR_STOP=1 -d "$3" -c "select count(*) || ' accounts, ' || (select count(*) from messages) || ' messages in this backup' from users"; then
		sql -c "drop database \"$3\""
		say "This backup couldn't be loaded. Nothing was changed."
		exit 1
	fi
	;;
swap)
	old="crewhatch_before_$(date -u +%Y%m%d_%H%M%S)"
	sql -o /dev/null -c "select pg_terminate_backend(pid) from pg_stat_activity where datname in ('crewhatch', '$2')"
	sql --single-transaction -c "alter database crewhatch rename to \"$old\"" -c "alter database \"$2\" rename to crewhatch"
	echo "$old"
	;;
*)
	echo "use: backup.sh daily | now | recent | load FILE DB | swap DB" >&2
	exit 2
	;;
esac
