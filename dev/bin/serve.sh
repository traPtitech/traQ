#!/bin/bash

set -eu

db=traq-serve-db

bash "$(dirname "$0")/up-db.sh" "$db" "$1" "$TRAQ_MARIADB_PASSWORD" \
    --rm --publish 127.0.0.1::3306 --volume "$db:/var/lib/mysql"

binding=$(docker port "$db" 3306/tcp)
export TRAQ_MARIADB_PORT="${binding##*:}"

mkdir -p "$TRAQ_STORAGE_LOCAL_DIR"
go run -ldflags "$DEV_LDFLAGS" . serve --dev --skip-init-emojis
