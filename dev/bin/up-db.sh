#!/bin/bash

set -eu

db=$1
image=$2
password=$3
shift 3

if running=$(docker container inspect --format '{{.State.Running}}' "$db" 2>/dev/null); then
    if [ "$running" != "true" ]; then
        docker start "$db"
    fi
else
    docker run --detach --name "$db" "$@" \
        -e MARIADB_ROOT_PASSWORD="$password" -e MARIADB_DATABASE=traq -e MARIADB_AUTO_UPGRADE=1 \
        "$image" mariadbd --character-set-server=utf8mb4 --collation-server=utf8mb4_general_ci
fi

for ((attempt = 0; attempt < 60; attempt++)); do
    if docker exec "$db" mariadb --host=127.0.0.1 --connect-timeout=1 \
        --user=root --password="$password" --database=traq --execute 'SELECT 1' >/dev/null 2>&1; then
        exit 0
    fi

    sleep 1
done

echo "MariaDB did not become ready in container ${db}." >&2
exit 1
