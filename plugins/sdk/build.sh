#!/bin/sh
# Build a freestanding C plugin with Clang, wasm-ld and Info-ZIP.
set -eu
if [ "$#" -ne 2 ]; then
  echo "Usage: $0 SOURCE_DIR OUTPUT.campfire-plugin" >&2
  exit 2
fi
sdk=$(dirname "$0")
source_dir=$1
output=$2
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT

clang --target=wasm32-unknown-unknown -std=c11 -Oz -ffreestanding -nostdlib \
  -Wall -Wextra -Werror -I "$sdk" "$source_dir/plugin.c" \
  -Wl,--no-entry,--export=handle,--export-memory,--strip-all,--max-memory=33554432 \
  -o "$stage/plugin.wasm"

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
