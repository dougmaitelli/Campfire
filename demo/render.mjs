import { execFileSync } from "node:child_process";
import { existsSync, renameSync, rmSync } from "node:fs";
import path from "node:path";
import storyboard from "./storyboard.cjs";

const root = import.meta.dirname;
const generated = process.argv[2] === "--generated";
const cut = generated ? "default" : "ember-crackle";
const chapters = storyboard.timeline(cut);
const { entry, duration } = storyboard.cuts[cut];
const music = [];
if (!generated) {
  const file = path.resolve(
    process.argv[2] ?? path.join(root, "music/ember-crackle.mp3"),
  );
  const seconds = Number(
    execFileSync(
      process.env.FFPROBE_PATH || "ffprobe",
      [
        "-v",
        "error",
        "-select_streams",
        "a:0",
        "-show_entries",
        "stream=duration",
        "-of",
        "csv=p=0",
        file,
      ],
      { encoding: "utf8" },
    ).trim(),
  );
  if (!(seconds >= duration))
    throw new Error(`Ember Crackle needs at least ${duration}s of audio.`);
  music.push("--music", file);
}

if (
  chapters.some(({ clip }) => clip && !existsSync(path.resolve(root, clip)))
) {
  console.log(
    "Recording missing footage from the disposable E2E panel on 127.0.0.1:8099.",
  );
  execFileSync(process.execPath, [path.join(root, "capture.mjs")], {
    stdio: "inherit",
  });
}

const dir = path.join(root, storyboard.output);
const basename = `campfire-${generated ? "launch" : cut}`;
const pending = path.join(dir, `.${basename}-${process.pid}.mp4`);
try {
  execFileSync(
    process.execPath,
    [
      path.join(root, "node_modules/@txyyxb/trailerkit/bin/trailerkit.mjs"),
      "render",
      path.join(root, entry),
      "--fps",
      String(storyboard.fps),
      ...music,
      "--out",
      pending,
    ],
    { stdio: "inherit" },
  );
  const out = path.join(dir, `${basename}.mp4`);
  renameSync(pending, out);
  console.log(`Saved ${out}`);
} finally {
  rmSync(pending, { force: true });
}
