#!/usr/bin/env bash
set -euo pipefail

out=${1:-dist}
mkdir -p "$out"
version=${VERSION:-dev}
commit=${COMMIT:-none}
build_date=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
ldflags="-s -w -X main.version=$version -X main.commit=$commit -X main.buildDate=$build_date"

go build -trimpath -ldflags "$ldflags" -o "$out/bloodthorn-presence" .
go build -trimpath -ldflags "$ldflags -X main.defaultMode=console" -o "$out/bloodthorn-presence-console" .

echo "built $out/bloodthorn-presence (GUI default)"
echo "built $out/bloodthorn-presence-console (console default)"
