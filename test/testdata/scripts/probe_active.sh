#!/usr/bin/env bash
set -euo pipefail

NAME="${1:-unknown}"
DIR="/tmp/${NAME}"
FILE=${DIR}"/"${NAME}"_start.signal"

sleep 1

if [[ -f "$FILE" ]]; then
  echo "file $FILE found"
  exit 0
else
  echo "file $FILE not found"
  exit 1
fi