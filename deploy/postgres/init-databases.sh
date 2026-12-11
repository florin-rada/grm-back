#!/bin/sh
# Runs once, when the postgres container initialises an empty data volume.
#
# Creates the two application databases, each owned by its own login role, so
# the public data role cannot read the private (credentials) database and the
# other way round. The superuser (POSTGRES_USER) is only used here.
set -eu

psql -v ON_ERROR_STOP=1 \
  --username "$POSTGRES_USER" --dbname postgres \
  -v public_db="$APP_DB_NAME" -v public_user="$APP_DB_USER" -v public_pass="$APP_DB_PASS" \
  -v tokens_db="$TOKENS_DB_NAME" -v tokens_user="$TOKENS_DB_USER" -v tokens_pass="$TOKENS_DB_PASS" <<'SQL'
CREATE ROLE :"public_user" LOGIN PASSWORD :'public_pass';
CREATE ROLE :"tokens_user" LOGIN PASSWORD :'tokens_pass';

CREATE DATABASE :"public_db" OWNER :"public_user" ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE :"tokens_db" OWNER :"tokens_user" ENCODING 'UTF8' TEMPLATE template0;

REVOKE ALL ON DATABASE :"public_db" FROM PUBLIC;
REVOKE ALL ON DATABASE :"tokens_db" FROM PUBLIC;
SQL
