#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
contract=${DUCKPANEL_CONTRACT:-$(./scripts/contract.sh)}

go build -o .cache/adapter ./cmd/conformance-adapter
go build -o .cache/server-adapter ./cmd/server-conformance-adapter

status=0
for adapter in .cache/adapter .cache/server-adapter; do
  node "$contract/dist/cli.js" --adapter "$adapter" || status=1
done
exit "$status"
