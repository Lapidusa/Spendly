#!/bin/sh
# The official image may source this file. Keep its shell options local.
(
set -eu

bootstrap_db() {
    APP_DB=$1 APP_ROLE=$2 APP_PASSWORD=$3
    export APP_DB APP_ROLE APP_PASSWORD
    psql -X -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres <<'SQL'
\getenv db APP_DB
\getenv role APP_ROLE
\getenv password APP_PASSWORD
CREATE ROLE :"role" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'password';
CREATE DATABASE :"db";
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"db" TO :"role";
SQL
    psql -X -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$APP_DB" <<'SQL'
\getenv role APP_ROLE
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO :"role";
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO :"role";
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO :"role";
SQL
}

# Check identifiers before issuing any DDL. Keep system databases reserved.
for ident in "$AUTH_DB_NAME" "$LEDGER_DB_NAME" "$AUTH_DB_USER" "$LEDGER_DB_USER"; do
    case "$ident" in ''|[0-9]*|*[!a-z0-9_]*|pg_*|postgres|template0|template1) echo 'Invalid application identifier' >&2; exit 1 ;; esac
    [ "${#ident}" -le 63 ] || exit 1
done
[ "$AUTH_DB_NAME" != "$LEDGER_DB_NAME" ] && [ "$AUTH_DB_USER" != "$LEDGER_DB_USER" ] &&
    [ "$AUTH_DB_USER" != "$POSTGRES_USER" ] && [ "$LEDGER_DB_USER" != "$POSTGRES_USER" ] ||
    { echo 'Database and role identifiers must be distinct within their namespace' >&2; exit 1; }

psql -X -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres <<'SQL'
REVOKE CONNECT, TEMPORARY ON DATABASE postgres FROM PUBLIC;
REVOKE CONNECT, TEMPORARY ON DATABASE template1 FROM PUBLIC;
SQL
bootstrap_db "$AUTH_DB_NAME" "$AUTH_DB_USER" "$AUTH_DB_PASSWORD"
bootstrap_db "$LEDGER_DB_NAME" "$LEDGER_DB_USER" "$LEDGER_DB_PASSWORD"
)
