#!/bin/bash

set -eu

bash "$(dirname "$0")/up-db.sh" traq-test-db "$1" password --publish "${TEST_DB_PORT:-3100}:3306"
