#!/usr/bin/env bash
set -euo pipefail

NAME="${1:-unknown}"
DIR="/tmp/${NAME}"
mkdir -p ${DIR} | true
FILE=${DIR}"/"${NAME}"_start.signal"

sleep 2

touch "$FILE"

echo "file $FILE created"