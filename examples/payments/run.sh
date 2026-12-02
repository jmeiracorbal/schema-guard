#!/usr/bin/env bash
# Walks through the whole schema-guard workflow against a throwaway PostgreSQL.
# Requires docker and go. Run it from anywhere: ./examples/payments/run.sh
set -uo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
name="schema-guard-example-$$"
port="${PORT:-55432}"
export SCHEMA_GUARD_DSN="postgres://example:example@127.0.0.1:$port/example?sslmode=disable"

cleanup() { docker rm -f "$name" >/dev/null 2>&1; rm -rf "$work"; }
trap cleanup EXIT

step() { printf '\n\033[1m== %s\033[0m\n' "$*"; }
# show runs schema-guard, prints the command line, and reports its exit status.
show() { printf '$ schema-guard %s\n' "$*"; sg "$@"; printf '(exit %s)\n' "$?"; }
sql() { docker exec -i "$name" psql -q -v ON_ERROR_STOP=1 -U example example "$@"; }
sg() { "$work/schema-guard" "$@"; }
engine=(--engine postgresql --schema public)

step "Build schema-guard and start a throwaway PostgreSQL"
cp -R "$here/audit" "$work/audit" && cd "$work" || exit 1
(cd "$here/../.." && go build -o "$work/schema-guard" ./cmd/schema-guard) || exit 1
docker run -d --name "$name" -p "$port:5432" -e POSTGRES_USER=example -e POSTGRES_PASSWORD=example \
  -e POSTGRES_DB=example postgres:16-alpine >/dev/null || exit 1
until docker exec "$name" pg_isready -h 127.0.0.1 -U example >/dev/null 2>&1; do sleep 0.5; done

step "1. Apply the first migration and capture the approved snapshot"
sql < "$here/migrations/001_payments.sql" && sql < "$here/seed.sql"
show snapshot "${engine[@]}" --output expected.json

step "2. check: nothing changed since the snapshot"
show check "${engine[@]}" --expected expected.json

step "3. audit: the data satisfies the project rules (the cash payment is only a warning)"
show audit "${engine[@]}" --rules audit/rules.yml --allow-data

step "4. A new migration: check reports it until the snapshot is approved again"
sql < "$here/migrations/002_payments_currency.sql"
show check "${engine[@]}" --expected expected.json
show snapshot "${engine[@]}" --output expected.json
show check "${engine[@]}" --expected expected.json

step "5. Someone disables the guard trigger and inserts a payment without subtype"
sql -c "ALTER TABLE payments DISABLE TRIGGER payments_has_subtype" \
    -c "INSERT INTO payments (id, kind, amount) VALUES (4, 'card', 5.00)"
echo "-- check sees the disabled trigger:"
show check "${engine[@]}" --expected expected.json
echo "-- audit sees the orphan row:"
show audit "${engine[@]}" --rules audit/rules.yml --allow-data

step "6. Someone drops the cascade: the foreign key is replaced by one without ON DELETE CASCADE"
sql -c "ALTER TABLE payments ENABLE TRIGGER payments_has_subtype" -c "DELETE FROM payments WHERE id = 4" \
    -c "ALTER TABLE payments_card DROP CONSTRAINT payments_card_id_kind_fkey" \
    -c "ALTER TABLE payments_card ADD CONSTRAINT payments_card_id_kind_fkey FOREIGN KEY (id, kind) REFERENCES payments (id, kind)"
echo "-- check sees the changed constraint:"
show check "${engine[@]}" --expected expected.json
echo "-- audit sees the broken hierarchy:"
show audit "${engine[@]}" --rules audit/rules.yml --format json --allow-data
