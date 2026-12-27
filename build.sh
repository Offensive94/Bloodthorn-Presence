#!/usr/bin/env bash
# Собирает два бинарника Bloodthorn Presence в каталог out (по умолчанию dist):
#   bloodthorn-presence         — GUI по умолчанию (Windows: подсистема GUI)
#   bloodthorn-presence-console — консольный вариант (defaultMode=console)
# Целевая ОС/архитектура берутся из GOOS/GOARCH (по умолчанию — текущая).
set -euo pipefail

out=${1:-dist}
mkdir -p "$out"
version=${VERSION:-dev}
commit=${COMMIT:-none}
build_date=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}

goos=${GOOS:-$(go env GOOS)}
goarch=${GOARCH:-$(go env GOARCH)}
ext=""
base_ldflags="-s -w -X main.version=$version -X main.commit=$commit -X main.buildDate=$build_date"
gui_ldflags="$base_ldflags"
if [ "$goos" = "windows" ]; then
  ext=".exe"
  # GUI-бинарник для Windows не должен открывать консольное окно.
  # Консольный бинарник остаётся в подсистеме консоли.
  gui_ldflags="$gui_ldflags -H=windowsgui"
fi
console_ldflags="$base_ldflags -X main.defaultMode=console"

CGO_ENABLED=0 go build -trimpath -ldflags "$gui_ldflags" \
  -o "$out/bloodthorn-presence${ext}" .
CGO_ENABLED=0 go build -trimpath -ldflags "$console_ldflags" \
  -o "$out/bloodthorn-presence-console${ext}" .

echo "built $out/bloodthorn-presence${ext} (GUI default, $goos/$goarch)"
echo "built $out/bloodthorn-presence-console${ext} (console default, $goos/$goarch)"
