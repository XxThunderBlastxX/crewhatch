#!/bin/sh
# Puts a backup in place of what Crewhatch holds now. What it holds now is kept
# beside it until you delete it.
set -eu
cd "$(dirname "$0")/.."
name=$(basename "${1:-}")
if [ $# -ne 1 ] || [ ! -f "backups/$name" ]; then
	echo "use: deploy/restore.sh backups/crewhatch-….dump" >&2
	exit 2
fi
run() { docker compose exec -T backup sh /backup.sh "$@" </dev/null; }

new="crewhatch_new_$(date -u +%Y%m%d_%H%M%S)"
stopped=
# However this ends, Crewhatch runs again and nothing half done stays behind.
finish() {
	docker compose exec -T db dropdb -U crewhatch --if-exists "$new" </dev/null 2>/dev/null || true
	[ -z "$stopped" ] || docker compose start crewhatch
}
trap finish EXIT
trap 'exit 1' INT TERM HUP

echo "Reading the backup. Crewhatch keeps running."
run load "$name" "$new"

printf 'Replace what Crewhatch holds now with this backup? Type yes: '
read -r answer || answer=
if [ "$answer" != yes ]; then
	echo "Nothing was changed."
	exit 1
fi

stopped=yes
docker compose stop crewhatch
old=$(run swap "$new")
echo
echo "Done. Look around in Crewhatch. When all is well, delete what it held before:"
echo "  docker compose exec db dropdb -U crewhatch $old"
