#!/bin/bash
# Runs the tool server, the agents and the web server together. If one stops, all stop, so the host restarts them.
set -euo pipefail

: "${DATABASE_URL:?set DATABASE_URL to the address of the database}"
case $DATABASE_URL in *-pooler.*)
  echo "DATABASE_URL must be the direct address. In Neon, turn off Connection pooling and copy it again." >&2
  exit 1 ;;
esac
# Only used inside this container, so new ones on every start are fine.
secret() { od -An -tx1 -N24 /dev/urandom | tr -d ' \n'; }
AGENT_TOKEN=$(secret) TOOLS_TOKEN=$(secret)
export AGENT_TOKEN TOOLS_TOKEN
export AGENT_DATABASE_URL=$DATABASE_URL
export TOOLS_ADDR=127.0.0.1:8090 TOOLS_URL=http://127.0.0.1:8090/mcp AGENT_URL=http://127.0.0.1:8000
# Free hosts stop a server that nobody visits. "always" and "off" work too.
export KEEP_AWAKE="${KEEP_AWAKE:-Mon-Sat 10-20 Asia/Kolkata}"
export API_ADDR=":${PORT:-8080}" PUBLIC_URL="${PUBLIC_URL:-${RENDER_EXTERNAL_URL:-}}"

api=
# The web server stops first, so an interrupted trip goes back to the queue before the parts it uses are gone.
stop() {
  [ -z "$api" ] || { kill "$api" 2>/dev/null && wait "$api" || true; }
  kill $(jobs -p) 2>/dev/null || true
  wait || true
}
trap stop EXIT
trap 'exit 0' TERM INT
api &
api=$!
# It answers visitors at once with a page that says Roamly is waking up, and is ready when the database is.
ready() { { exec 3<>"/dev/tcp/127.0.0.1/${PORT:-8080}" && printf 'GET /readyz HTTP/1.0\r\n\r\n' >&3 && head -n 1 <&3 | grep -q ' 200 '; } 2>/dev/null; }
# The tool server needs the tables that the web server creates.
until (ready); do
  kill -0 "$api" || exit 1
  sleep 1
done
# The agents keep their progress in a schema of their own.
/app/.venv/bin/python -c 'import os, psycopg
with psycopg.connect(os.environ["DATABASE_URL"], autocommit=True) as db: db.execute("CREATE SCHEMA IF NOT EXISTS agent")'
tools &
/app/.venv/bin/uvicorn roamly_agents.app:app --host 127.0.0.1 --port 8000 --no-access-log &
wait -n
exit 1
