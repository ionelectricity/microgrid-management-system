#!/bin/sh
# Starts dc-ems for the Playwright tests with a fresh database. Playwright
# runs it (playwright.config.ts) and stops it after the tests.
set -eu
cd "$(dirname "$0")/../backend"
rm -rf var/e2e
mkdir -p var/e2e
umask 077
printf 'secrets:\n  snmp_ro: e2e-ro\n  webhook_key: e2e-key\nbootstrap_admin:\n  username: admin\n  password: "e2e first admin password"\n' > var/e2e/secrets.yaml
exec go run ./cmd/dc-ems run --config deploy/e2e.yaml
