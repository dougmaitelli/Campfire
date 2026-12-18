import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { renameSync } from "node:fs";
import { mkdir, readdir, rm, writeFile } from "node:fs/promises";
import path from "node:path";

const run = promisify(execFile);

async function validateClip(file, { width, height }, signal) {
  // Decode/count frames, not just the container header: a truncated WebM may
  // still report its original duration. ffprobe can log decode errors and exit 0.
  const { stdout, stderr } = await run(
    process.env.FFPROBE_PATH || "ffprobe",
    [
      "-v",
      "error",
      "-count_frames",
      "-show_entries",
      "stream=codec_name,width,height,nb_read_frames:format=format_name,duration",
      "-of",
      "json",
      file,
    ],
    { signal },
  );
  if (stderr.trim()) throw new Error(`Cannot decode ${file}: ${stderr.trim()}`);
  const { streams, format } = JSON.parse(stdout);
  const [video] = streams;
  if (
    streams.length !== 1 ||
    video.codec_name !== "vp9" ||
    video.width !== width ||
    video.height !== height ||
    !(Number(video.nb_read_frames) > 0) ||
    !format.format_name.split(",").includes("webm") ||
    !(Number(format.duration) > 0)
  )
    throw new Error(`Invalid capture stream, dimensions or duration: ${file}`);
}

// The workspace is both sibling staging (same filesystem as out) and the
// capture lock. Acquire it before the callback can touch the disposable panel.
export async function publishCapture(
  out,
  { clips, viewport, signal },
  capture,
) {
  const workspace = path.join(
    path.dirname(out),
    `.${path.basename(out)}-capture`,
  );
  const stage = path.join(workspace, "staged");
  const scratch = path.join(workspace, "raw");
  const previous = path.join(workspace, "previous");
  try {
    await mkdir(workspace);
  } catch (error) {
    if (error.code !== "EEXIST") throw error;
    throw new Error(
      `Capture workspace already exists: ${workspace}. Check for a running or interrupted capture.`,
      { cause: error },
    );
  }
  let previousMoved = false;
  try {
    await mkdir(stage);
    await mkdir(scratch);
    signal?.throwIfAborted();
    const catalog = await capture(stage, scratch);
    signal?.throwIfAborted();
    const files = await readdir(stage, { withFileTypes: true });
    if (
      files.length !== clips.length ||
      files.some((file) => !file.isFile() || !clips.includes(file.name))
    )
      throw new Error(
        `Staged clips do not match storyboard: expected ${clips.join(", ")}; found ${files.map((file) => file.name).join(", ")}`,
      );
    for (const clip of clips)
      await validateClip(path.join(stage, clip), viewport, signal);
    await writeFile(
      path.join(stage, "catalog.json"),
      JSON.stringify(catalog, null, 2) + "\n",
    );
    signal?.throwIfAborted();

    // No asynchronous cancellation point between the two directory renames.
    // If installation fails, restore the old directory as a unit, not by file.
    try {
      renameSync(out, previous);
      previousMoved = true;
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
    try {
      renameSync(stage, out);
    } catch (error) {
      if (previousMoved) {
        renameSync(previous, out);
        previousMoved = false;
      }
      throw error;
    }
    previousMoved = false;
  } finally {
    // Never destroy the only good copy if even the rollback rename failed.
    if (!previousMoved) await rm(workspace, { recursive: true, force: true });
  }
}
