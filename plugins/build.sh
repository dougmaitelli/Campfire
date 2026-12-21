#!/bin/sh
# Compile only the selected Go package; package its manifest and optional assets.
set -eu
export LC_ALL=C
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

if [ -L "$source_dir/ui" ] || { [ -e "$source_dir/ui" ] && [ ! -d "$source_dir/ui" ]; }; then
  echo "ui must be a directory, not a file or symbolic link" >&2
  exit 1
fi
if [ -d "$source_dir/ui" ]; then
  # Check names before using a line-delimited list. Never follow a symlink
  # or copy an arbitrary source file into a package. Sort for stable digests.
  (
    cd "$source_dir"
    find ui ! -type d -exec sh -ec '
      for file do
        case "$file" in
          *[!A-Za-z0-9._/-]*|*/.*) echo "Invalid ui path" >&2; exit 1 ;;
        esac
        if [ ! -f "$file" ] || [ -L "$file" ] || [ "${#file}" -gt 240 ]; then
          echo "Invalid ui file: $file" >&2
          exit 1
        fi
        printf "%s\n" "$file"
      done
    ' sh {} +
  ) > "$stage/ui-files"
  sort -o "$stage/ui-files" "$stage/ui-files"
  count=0
  total=0
  while IFS= read -r file; do
    case "$file" in
      *.html) limit=262144 ;;
      *.js|*.mjs|*.css|*.png|*.jpg|*.jpeg|*.gif|*.webp|*.avif|*.svg|*.woff|*.woff2|*.ttf|*.otf) limit=1048576 ;;
      *) echo "Unsupported ui file: $file" >&2; exit 1 ;;
    esac
    size=$(wc -c < "$source_dir/$file")
    count=$((count + 1))
    total=$((total + size))
    if [ "$count" -gt 64 ] || [ "$size" -eq 0 ] || [ "$size" -gt "$limit" ] || [ "$total" -gt 4194304 ]; then
      echo "Invalid ui file size or bundle limit exceeded: $file" >&2
      exit 1
    fi
    mkdir -p "$stage/${file%/*}"
    cp "$source_dir/$file" "$stage/$file"
    set -- "$@" "$file"
  done < "$stage/ui-files"
fi
(
  cd "$stage"
  export TZ=UTC
  unset ZIP ZIPOPT
  chmod 644 "$@"
  touch -t 198001010000 "$@"
  zip -q -X -0 package.zip "$@"
  if [ "$(wc -c < package.zip)" -gt 16777216 ]; then
    echo "Package exceeds 16 MiB" >&2
    exit 1
  fi
)
mkdir -p "$(dirname "$output")"
mv "$stage/package.zip" "$output"
