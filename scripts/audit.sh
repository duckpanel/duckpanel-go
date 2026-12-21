#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
