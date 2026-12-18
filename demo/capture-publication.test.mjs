import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
  copyFile,
  mkdir,
  mkdtemp,
  readdir,
  readFile,
  rm,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";
import { publishCapture } from "./capture-publication.mjs";

const clips = ["first.webm", "last.webm"];
const viewport = { width: 16, height: 16 };
const options = { clips, viewport };
const catalog = {
  commit: "ab".repeat(20),
  slug: "test-game",
  definition_url: "https://example.test/ember.json",
};

async function destination(t, existing) {
  const root = await mkdtemp(path.join(tmpdir(), "campfire-capture-test-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const out = path.join(root, "footage");
  if (existing) {
    await mkdir(out);
    for (const name of [...clips, "retired.webm", "catalog.json"])
      await writeFile(path.join(out, name), `previous ${name}`);
  }
  return out;
}

function encode(stage, name) {
  execFileSync(process.env.FFMPEG_PATH || "ffmpeg", [
    "-v",
    "error",
    "-f",
    "lavfi",
    "-i",
    "color=size=16x16:rate=1",
    "-frames:v",
    "1",
    "-c:v",
    "libvpx-vp9",
    "-threads",
    "1",
    path.join(stage, name),
  ]);
}

async function assertPriorIntact(out) {
  const names = [...clips, "retired.webm", "catalog.json"].sort();
  assert.deepEqual((await readdir(out)).sort(), names);
  for (const name of names)
    assert.equal(
      await readFile(path.join(out, name), "utf8"),
      `previous ${name}`,
    );
  assert.deepEqual(await readdir(path.dirname(out)), ["footage"]);
}

test("aborting during capture preserves prior clips, removes raw footage and releases the lock", async (t) => {
  const out = await destination(t, true);
  const controller = new AbortController();
  await assert.rejects(
    publishCapture(
      out,
      { ...options, signal: controller.signal },
      async (stage, scratch) => {
        await writeFile(path.join(stage, clips[0]), "new clip");
        await writeFile(path.join(scratch, clips[1]), "unfinished recording");
        await assert.rejects(
          publishCapture(out, options, () =>
            assert.fail("competing capture reset the panel"),
          ),
          /workspace already exists/,
        );
        controller.abort(new Error("operator cancelled"));
        return catalog;
      },
    ),
    /operator cancelled/,
  );
  await assertPriorIntact(out);
});

test("a corrupt final encode does not publish earlier validated chapters or catalog metadata", async (t) => {
  const out = await destination(t, true);
  await assert.rejects(
    publishCapture(out, options, async (stage) => {
      encode(stage, clips[0]);
      await writeFile(path.join(stage, clips[1]), "not a WebM");
      return catalog;
    }),
    /last\.webm/,
  );
  await assertPriorIntact(out);
});

test("an equal-sized but incomplete set is rejected before publication", async (t) => {
  const out = await destination(t, true);
  await assert.rejects(
    publishCapture(out, options, async (stage) => {
      for (const name of [clips[0], "retired.webm"])
        await writeFile(path.join(stage, name), "new footage");
      return catalog;
    }),
    /do not match storyboard/,
  );
  await assertPriorIntact(out);
});

for (const existing of [false, true]) {
  test(
    existing
      ? "replace the complete set, retiring stale files"
      : "install the first footage set",
    async (t) => {
      const out = await destination(t, existing);
      let encoded;
      await publishCapture(out, options, async (stage) => {
        encode(stage, clips[0]);
        encoded = await readFile(path.join(stage, clips[0]));
        await copyFile(path.join(stage, clips[0]), path.join(stage, clips[1]));
        return catalog;
      });
      assert.deepEqual(
        (await readdir(out)).sort(),
        [...clips, "catalog.json"].sort(),
      );
      for (const name of clips)
        assert.deepEqual(await readFile(path.join(out, name)), encoded);
      assert.deepEqual(
        JSON.parse(await readFile(path.join(out, "catalog.json"), "utf8")),
        catalog,
      );
      assert.deepEqual(await readdir(path.dirname(out)), ["footage"]);
    },
  );
}
