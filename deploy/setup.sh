#!/bin/sh
# Writes .env for a server: its https address, new secrets, https and backups on.
# With --own-proxy it leaves https to a reverse proxy you run yourself.
set -eu
cd "$(dirname "$0")/.."
profile=https
if [ "${1:-}" = --own-proxy ]; then
	profile=
	shift
fi
host=${1:-}
case "$host" in
'' | *[!A-Za-z0-9.-]* | .* | *. | -*) bad=1 ;;
*.*) bad= ;;
*) bad=1 ;;
esac
if [ $# -ne 1 ] || [ -n "$bad" ]; then
	echo "use: deploy/setup.sh [--own-proxy] chat.example.com   (your own address, without https://)" >&2
	exit 2
fi
if [ -e .env ]; then
	echo "There is a .env already. It holds secrets, so it stays as it is." >&2
	exit 1
fi
# server.yaml and its COMPOSE_FILE line need Docker Compose 2.
docker compose version >/dev/null 2>&1 || { echo "Install Docker first. See deploy/README.md." >&2; exit 1; }

random() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
umask 077
mkdir -p backups
sed -e "s|^CREWHATCH_URL=.*|CREWHATCH_URL=https://$host|" \
	-e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$(random)|" \
	-e "s|^CREWHATCH_SECRET=.*|CREWHATCH_SECRET=$(random)|" .env.example >.env
cat >>.env <<END

# Switches on what a server needs. See deploy/README.md.
COMPOSE_FILE=compose.yaml:deploy/server.yaml

# https: Caddy runs with Crewhatch and gets the certificate.
# Empty: your own reverse proxy does that, and sends requests to 127.0.0.1:8080.
COMPOSE_PROFILES=$profile

# Which published version to run, such as 0.1.0.
CREWHATCH_VERSION=latest

# Who owns the files in backups/, and for how many days they are kept.
BACKUP_USER=$(id -u):$(id -g)
BACKUP_DAYS=7
END
echo "Wrote .env for https://$host. Keep a copy of it somewhere safe, away from this server."
