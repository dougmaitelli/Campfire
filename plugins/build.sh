#!/bin/sh
# Compile only the selected Go package; package its manifest and optional assets.
set -eu
if [ "$#" -ne 2 ]; then
  echo "Usage: $0 SOURCE_DIR OUTPUT.campfire-plugin" >&2
  exit 2
fi
root=$(cd "$(dirname "$0")" && pwd -P)
source_dir=$(cd "$1" && pwd -P)
output=$2
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT

set -- build -target=wasm-unknown -no-debug -panic=trap
if [ -n "${TINYGO:-}" ]; then
  (cd "$source_dir" && "$TINYGO" "$@" -o "$stage/plugin.wasm" .)
else
  case "$source_dir" in
    "$root"/*) package=${source_dir#"$root"/} ;;
    *) echo "Use a package under $root or set TINYGO to a local compiler" >&2; exit 2 ;;
  esac
  docker run --rm --network none --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$root:/plugins:ro" -v "$stage:/out" -w "/plugins/$package" \
    tinygo/tinygo:0.45.0 tinygo "$@" -o /out/plugin.wasm .
fi

set -- manifest.json plugin.wasm
cp "$source_dir/manifest.json" "$stage/manifest.json"
for file in icon.png LICENSE; do
  if [ -f "$source_dir/$file" ]; then
    cp "$source_dir/$file" "$stage/$file"
    set -- "$@" "$file"
  fi
done
(
  cd "$stage"
  export TZ=UTC
  unset ZIP ZIPOPT
  chmod 644 "$@"
  touch -t 198001010000 "$@"
  zip -q -X -0 package.zip "$@"
)
mkdir -p "$(dirname "$output")"
mv "$stage/package.zip" "$output"
