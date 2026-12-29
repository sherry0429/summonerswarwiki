#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
ROOT="$PWD"

if ! command -v go >/dev/null 2>&1; then
  echo "未找到 Go（需要 Go 1.21+）。请安装 Go 后重试。" >&2
  exit 1
fi

if [ ! -f "src/db/summonerswar.db" ]; then
  if ! command -v python3 >/dev/null 2>&1; then
    echo "src/db/summonerswar.db 不存在，且未找到 python3 来生成它。" >&2
    exit 1
  fi
  echo "src/db/summonerswar.db 不存在，正在从 bak/ 归档生成种子数据库…"
  mkdir -p src/db
  python3 tools/build_sqlite.py --db src/db/summonerswar.db
fi

OUT="${OUT:-bin/sw-server}"
case "$OUT" in
  /*) OUT_ABS="$OUT" ;;
  *) OUT_ABS="$ROOT/$OUT" ;;
esac
mkdir -p "$(dirname "$OUT_ABS")"

# The server, SQLite driver and image pipeline are pure Go, so a static
# single-file binary can be built without CGO.
cd "$ROOT/src"
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$OUT_ABS" .

ls -lh "$OUT_ABS"
