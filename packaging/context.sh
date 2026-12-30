#!/bin/sh
# The context of packaging/Dockerfile. The caller puts <arch>/adsctl there.
# Usage: context.sh <directory>
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$1/example" "$1/licenses"
cp "$root/docs/example/Tank.tmc" "$root/docs/example/scenario.json" "$1/example/"
cp "$root/LICENSE" "$root/THIRD_PARTY_NOTICES.md" "$1/licenses/"
find "$1" -type f -name adsctl -exec chmod 0555 {} +
find "$1/example" "$1/licenses" -type f -exec chmod 0444 {} +
