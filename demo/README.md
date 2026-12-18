# Campfire launch trailer

The [TrailerKit](https://github.com/tayyab-ilyas/trailerkit) film follows one Minecraft server from the official Ember catalog to a public status page. The recorder uses the disposable E2E panel, including its simulated Spark and Discord integration. No Discord account is needed.

Only the scripts and artwork are versioned. Recordings, catalog metadata, and finished videos stay in the Git-ignored `dist/demo/` directory. Keep the original music outside the repository.

## First render

Use Node 24.2+, Chrome or Chromium, and FFmpeg with `ffprobe`, VP9, H.264, and AAC support. Install DejaVu Sans and DejaVu Sans Mono for the intended typography. With the [development prerequisites](../docs/development.md) installed, run from the repository root:

```sh
make dependencies
pnpm --dir e2e exec playwright install chromium
npm --prefix demo ci --ignore-scripts
node e2e/scripts/start.mjs
```

**Recording resets the disposable panel at `127.0.0.1:8099`.** Don't run browser tests against it at the same time. Recording needs access to the official Ember catalog and a local release tag for the displayed version. Fetch tags first in a shallow clone.

In another terminal, run from the repository root:

```sh
export FFMPEG_PATH="$(command -v ffmpeg)"
# Set BROWSER_PATH if Chrome or Chromium isn't discovered automatically.
npm --prefix demo run render -- "/path/to/Ember Crackle.mp3"
```

This records the ten interactions and renders the 60-second `dist/demo/campfire-ember-crackle.mp4` from the start of the supplied song. For the 68-second `dist/demo/campfire-launch.mp4` with a generated score, omit the MP3:

```sh
npm --prefix demo run render
```

## Subsequent renders

Both cuts reuse `dist/demo/footage/` when all clips are present, so timing and caption edits in `storyboard.cjs` don't require a running panel. If a clip is missing, `render` records the whole sequence again. To refresh after UI or interaction changes, start the panel and run `npm --prefix demo run capture` before rendering. A successful recording replaces the clips together and includes the catalog revision in `catalog.json`.

`npm --prefix demo run check` tests both timelines in Chromium without resetting the panel. It uses local clips if available, otherwise a temporary FFmpeg test pattern. It never writes a trailer.
