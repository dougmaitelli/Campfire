#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
cd "$root"
playwright_version=$(node --input-type=commonjs -e 'const v = require("./e2e/package.json").devDependencies["@playwright/test"]; if (!/^\d+\.\d+\.\d+$/.test(v)) throw new Error("Pin an exact Playwright version"); process.stdout.write(v)')
if [ "${1:-}" = "--prebuilt" ]; then
  shift
  for arg do
    case "$arg" in
      -u*|--update-snapshots|--update-snapshots=*)
        echo "Drop --prebuilt when updating screenshots so Docker builds the server." >&2
        exit 2
        ;;
    esac
  done
  exec docker run --platform linux/amd64 --rm --ipc=host \
    -v "$root:/work" -w /work/e2e \
    -e CI=true -e CAMPFIRE_E2E_RENDERER=docker -e CAMPFIRE_E2E_PREBUILT=1 \
    "mcr.microsoft.com/playwright:v${playwright_version}-noble" \
    node node_modules/@playwright/test/cli.js test "$@"
fi
docker build --platform linux/amd64 --target local --build-arg "PLAYWRIGHT_VERSION=$playwright_version" -f e2e/Dockerfile -t campfire-e2e e2e
exec docker run --platform linux/amd64 --rm --ipc=host \
  -v "$root:/work" \
  -v /work/e2e/node_modules \
  -v /work/web/node_modules \
  -v /work/web/dist \
  -v /work/.cache \
  campfire-e2e sh -c 'pnpm install --frozen-lockfile && pnpm --dir ../web install --frozen-lockfile && pnpm run typecheck:e2e && pnpm exec playwright test "$@"' sh "$@"
