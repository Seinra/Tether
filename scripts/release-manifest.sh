#!/usr/bin/env bash
# release-manifest.sh — emit tether-pin.json for one release asset.
#
# Usage:
#   scripts/release-manifest.sh <version> <asset-file> <download-url>
#
# Example:
#   scripts/release-manifest.sh v0.8.0 ./tether.exe \
#     https://github.com/Seinra/Tether/releases/download/v0.8.0/tether.exe \
#     > tether-pin.json
#
# The output shape is the pin triple consumers embed
# ({version, url, sha256}) plus asset name and schema_version —
# see CONTRACT.md ("Pin manifest"). Extra fields are safe for
# JSON consumers that decode only the triple.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "usage: $0 <version> <asset-file> <download-url>" >&2
  exit 2
fi

version=$1
asset_file=$2
url=$3
asset_name=$(basename "$asset_file")
# Strip anything non-hex (some Windows bash interop layers inject
# control bytes into pipe output) and require a full SHA-256.
sha=$(sha256sum "$asset_file" | awk '{print $1}' | tr -cd '0-9a-f')
if [ "${#sha}" -ne 64 ]; then
  echo "release-manifest: malformed sha256 for $asset_file" >&2
  exit 1
fi

printf '{\n'
printf '  "schema_version": 1,\n'
printf '  "version": "%s",\n' "$version"
printf '  "asset": "%s",\n' "$asset_name"
printf '  "url": "%s",\n' "$url"
printf '  "sha256": "%s"\n' "$sha"
printf '}\n'
