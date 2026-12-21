#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
files=$(gofmt -l .)
if [ -n "$files" ]; then
  echo "$files" >&2
  exit 1
fi
