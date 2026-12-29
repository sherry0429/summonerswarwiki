#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

# Local convenience wrapper: rebuild the embedded single-file server and run
# it with the requested flags. For production, copy the binary produced by
# ./build.sh instead.
./build.sh
exec ./bin/sw-server "$@"
