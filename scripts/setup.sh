#!/bin/sh
# Creates .env with random secrets. It never overwrites an existing file.
set -eu
cd "$(dirname "$0")/.."
if [ -e .env ]; then
  echo ".env already exists, so nothing was changed."
  exit 0
fi
umask 077
secret() { od -An -tx1 -N24 /dev/urandom | tr -d ' \n'; }
sed -e "s/^POSTGRES_PASSWORD=$/&$(secret)/" -e "s/^AGENT_DB_PASSWORD=$/&$(secret)/" \
    -e "s/^AGENT_TOKEN=$/&$(secret)/" -e "s/^TOOLS_TOKEN=$/&$(secret)/" .env.example > .env
echo "Created .env. Start Roamly with: docker compose up --build"
