#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

DUCKPANEL_CONTRACT=${DUCKPANEL_CONTRACT:-$(./scripts/contract.sh)}
export DUCKPANEL_CONTRACT

status=0
for step in format-check lint test audit conformance; do
  echo "Running $step"
  "./scripts/$step.sh" || status=1
done
exit "$status"
