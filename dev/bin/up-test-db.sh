#!/bin/bash

set -eu

bash "$(dirname "$0")/up-db.sh" traq-test-db \
    mariadb:10.6.4@sha256:c014ba1efc5dbd711d0520c7762d57807f35549de3414eb31e942a420c8a2ed2 \
    password --publish "${TEST_DB_PORT:-3100}:3306"
