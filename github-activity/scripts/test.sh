#!/usr/bin/env bash
# Runs every test, including the database ones, against a throwaway PostgreSQL.
set -euo pipefail
cd "$(dirname "$0")/.."
# The PID in the name lets two runs live side by side.
name="github-activity-test-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1; docker network rm "$name" >/dev/null 2>&1' EXIT
docker network create "$name" >/dev/null
# Data lives in tmpfs: faster, and nothing is left behind.
docker run -d --name "$name" --network "$name" --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_USER=activity_owner -e POSTGRES_DB=activity -e POSTGRES_PASSWORD=test \
  -v "$PWD/migrations:/migrations:ro,z" postgres:17-alpine >/dev/null
# Check over TCP. During init Postgres only listens on the socket, so this
# doesn't pass too early.
until docker exec "$name" pg_isready -q -h 127.0.0.1 -U activity_owner; do sleep 0.5; done
for _ in 1 2; do # Twice: migrations must be idempotent.
  docker exec "$name" sh -ec 'for f in /migrations/*.sql; do
    psql -q -U activity_owner -d activity -v writer_password=test -v reader_password=test -f "$f"; done'
done
# The named volumes cache modules and builds between runs.
docker run --rm --network "$name" -v "$PWD:/src:ro,z" -w /src \
  -v github-activity-gocache:/root/.cache -v github-activity-gomod:/go/pkg/mod \
  -e TEST_WRITER_URL="postgres://activity_writer:test@$name/activity" \
  -e TEST_READER_URL="postgres://activity_reader:test@$name/activity" \
  golang:1.27-alpine sh -c 'go vet ./... && go test -count=1 ./...'
