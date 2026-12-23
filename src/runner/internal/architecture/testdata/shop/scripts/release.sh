#!/usr/bin/env bash
# Build the server for a release.
set -euo pipefail
go build -o dist/shopd ./cmd/shopd
