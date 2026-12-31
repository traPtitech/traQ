#!/bin/bash

set -eu

containername=traq-test-db
port=${TEST_DB_PORT:-3100}
# renovate:image-full-digest
image="mariadb:12.3.4@sha256:b34e1f2b9d369e43e98f3345357ad009bbbe05ccba97c83f1ee616b6f614d021"

if docker ps | grep ${containername} > /dev/null; then
    exit 0 # 既にテストDBコンテナが起動している
fi

if docker ps --all | grep ${containername} > /dev/null; then
    echo "restart ${containername} docker container"
    docker restart ${containername}
else
    echo "create ${containername} docker container"
    docker run --name ${containername} -p ${port}:3306 -e MARIADB_ROOT_PASSWORD=password -e MARIADB_DATABASE=traq -d "${image}" \
           mariadbd --character-set-server=utf8mb4 --collation-server=utf8mb4_general_ci
fi

