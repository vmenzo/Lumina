#!/usr/bin/env bash
# Regenerate every Lumina icon from the vector source in icons.py.
# Requires python3 and the web app's node_modules (for sharp): cd apps/web && npm ci
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
python3 "$root/scripts/brand/icons.py" "$work"
export NODE_PATH="$root/apps/web/node_modules"
node "$root/scripts/brand/raster.js" "$work" "$root/apps/web/public" "$root/extensions/chrome-extension"
node "$root/scripts/brand/splash.js" "$root/apps/web/public/icon.svg" "$root/apps/web/public/splash" >/dev/null
echo "Icons regenerated."
