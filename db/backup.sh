#!/bin/sh
# Saves the whole database once a day and removes old copies.
set -eu
umask 077
sleep 30 # On a first start the other services are still creating their tables.
while true; do
  file="/backups/roamly-$(date -u +%Y%m%d-%H%M%S).dump"
  # A half-written copy never gets the final name.
  if pg_dump --format=custom --file="$file.part" && mv "$file.part" "$file"; then
    echo "saved $file"
    find /backups -name 'roamly-*.dump' -mtime "+$KEEP_DAYS" -delete
    sleep 86400
  else
    echo "backup failed, trying again in a minute" >&2
    rm -f "$file.part"
    sleep 60
  fi
done
