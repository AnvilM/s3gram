#!/bin/sh
set -e
for svc in $(echo "$POSTGRES_SERVICES" | tr ',' ' '); do
  var="DB_PASSWORD_$(echo "$svc" | tr '[:lower:]' '[:upper:]')"
  pass=$(eval echo "\$$var")
  psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<SQL
CREATE ROLE "$svc" LOGIN PASSWORD '$pass';
CREATE DATABASE "$svc" OWNER "$svc";
REVOKE ALL ON DATABASE "$svc" FROM PUBLIC;
GRANT CONNECT ON DATABASE "$svc" TO "$svc";
SQL
done
