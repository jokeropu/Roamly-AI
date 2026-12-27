#!/bin/sh
# Runs once, when the database is first created. The agent service gets its own
# login that can reach only the "agent" schema.
set -eu
psql -v ON_ERROR_STOP=1 -v pw="$AGENT_DB_PASSWORD" -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<'SQL'
CREATE ROLE roamly_agent LOGIN PASSWORD :'pw';
CREATE SCHEMA agent AUTHORIZATION roamly_agent;
SQL
