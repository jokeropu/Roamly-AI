#!/bin/sh
# Replaces the whole database with a saved copy: scripts/restore.sh backups/roamly-20270101-000000.dump
set -eu
file=$(realpath "${1:?give the backup file}")
cd "$(dirname "$0")/.."
compose() { docker compose -f compose.yaml -f compose.prod.yaml "$@"; }
printf 'This replaces ALL current data with %s. Type yes to go on: ' "$file"
read -r answer
[ "$answer" = yes ] || { echo "Nothing was changed."; exit 1; }
compose up --detach --wait db
# Whatever happens next, Roamly starts again.
trap 'compose up --detach' EXIT
compose stop api agents tools
# One transaction, so a failed restore leaves the current data as it was.
compose exec -T db pg_restore --username=roamly --dbname=roamly --clean --if-exists --single-transaction < "$file"
echo "Restored."
