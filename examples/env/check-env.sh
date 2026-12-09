#!/bin/sh
# Demo check for "ldcli env run". The script checks that the expected
# variables are set and prints only a count, never a value.
set -eu

expected="DATABASE_URL API_KEY LOG_LEVEL"
count=0
for name in $expected; do
  eval "value=\${$name-}"
  if [ -z "$value" ]; then
    echo "MISSING: $name" >&2
    exit 1
  fi
  count=$((count + 1))
done

if [ -n "${LD_ACCESS_TOKEN-}" ]; then
  echo "FAIL: LD_ACCESS_TOKEN is set" >&2
  exit 1
fi

echo "OK: $count values loaded"
