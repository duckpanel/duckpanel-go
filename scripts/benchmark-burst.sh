#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

# Count successful snapshots only in the benchmark build.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sed '
/^import ($/a\
    "sync/atomic"
/err = os.Truncate(journalPath(path), 0)/i\
    BurstWrites.Add(1)
' internal/storage.go > "$tmp/storage.go"
grep -q 'BurstWrites.Add' "$tmp/storage.go"
echo 'var BurstWrites atomic.Uint64' >> "$tmp/storage.go"
printf '{"Replace":{"internal/storage.go":"%s/storage.go"}}\n' "$tmp" > "$tmp/overlay.json"
go test -overlay "$tmp/overlay.json" -tags burst -run '^$' -bench '^BenchmarkTrackBurst$' -benchtime=1x
