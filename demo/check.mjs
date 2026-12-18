/* global document, getComputedStyle, window */ // Browser globals inside Puppeteer callbacks.
import "./capture.mjs";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
  copyFile,
  link,
  mkdir,
  mkdtemp,
  readdir,
  rm,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { findBrowser } from "@txyyxb/trailerkit/lib/browser.mjs";
import puppeteer from "puppeteer-core";
import storyboard from "./storyboard.cjs";

const { width, height, fps } = storyboard;
const clips = storyboard.chapters.flatMap(({ clip }) => (clip ? [clip] : []));
// Keep the CI test pattern isolated: a render must never pick it up as a recording.
async function testReel(root) {
  const demo = path.join(root, "demo");
  await mkdir(demo);
  await symlink(
    path.resolve(import.meta.dirname, "../web"),
    path.join(root, "web"),
    "junction",
  );
  await symlink(
    path.join(import.meta.dirname, "node_modules"),
    path.join(demo, "node_modules"),
    "junction",
  );
  for (const file of [
    "storyboard.cjs",
    "launch.css",
    ...Object.values(storyboard.cuts).map((c) => c.entry),
  ])
    await copyFile(path.join(import.meta.dirname, file), path.join(demo, file));
  await mkdir(path.resolve(demo, storyboard.footage), { recursive: true });
  const first = path.resolve(demo, clips[0]);
  execFileSync(process.env.FFMPEG_PATH || "ffmpeg", [
    "-v",
    "error",
    "-f",
    "lavfi",
    "-i",
    "testsrc2=size=160x100:rate=25:duration=2",
    "-c:v",
    "libvpx-vp9",
    "-g",
    "12",
    first,
  ]);
  for (const clip of clips.slice(1))
    await link(first, path.resolve(demo, clip));
  return demo;
}

const browser = await puppeteer.launch({
  executablePath: findBrowser(),
  headless: true,
  args: process.getuid?.() === 0 ? ["--no-sandbox"] : [],
  protocolTimeout: 15_000,
  defaultViewport: { width, height, deviceScaleFactor: 1 },
});
let temp;
try {
  let demo = import.meta.dirname;
  const files = await readdir(path.resolve(demo, storyboard.footage)).catch(
    (err) => {
      if (err.code !== "ENOENT") throw err;
    },
  );
  if (files) {
    assert.deepEqual(
      files.filter((name) => name.endsWith(".webm")).sort(),
      clips.map((clip) => path.basename(clip)).sort(),
      "WebM footage must match the storyboard",
    );
  } else {
    console.log(
      "No local capture; checking timelines with a temporary test pattern.",
    );
    temp = await mkdtemp(path.join(tmpdir(), "campfire-reel-"));
    demo = await testReel(temp);
  }
  for (const [cut, { entry, duration }] of Object.entries(storyboard.cuts)) {
    const timeline = storyboard.timeline(cut);
    const page = await browser.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.on("console", (msg) => {
      if (msg.type() === "error") errors.push(msg.text());
    });
    try {
      await page.goto(`${pathToFileURL(path.join(demo, entry)).href}?render=1`);
      await page.waitForFunction(() => window.trailerkit?.ready, {
        timeout: 15_000,
      });
      const size = await page.evaluate(() => {
        const { W, H, DURATION } = window.trailerkit;
        return [W, H, DURATION];
      });
      assert.deepEqual(size, [width, height, duration]);
      for (const [i, { id, at, clip, caption }] of timeline.entries()) {
        const next = timeline[i + 1]?.at ?? duration;
        // A real render frame inside each chapter; no screenshots, audio or encoding.
        const t = Math.round(((at + next) / 2) * fps) / fps;
        const state = await page.evaluate(async (t) => {
          await window.trailerkit.seek(t);
          const shown = (el) => getComputedStyle(el).opacity === "1";
          const one = (selector) => document.querySelector(selector);
          const panels = [...document.querySelectorAll("figure")].filter(shown);
          const video = panels[0]?.querySelector("video");
          return {
            workbench: shown(one(".workbench")),
            intro: shown(one(".banner-copy")),
            end: shown(one(".end-copy")),
            ids: panels.map((el) => el.dataset.chapter),
            label: panels[0]?.querySelector("figcaption")?.textContent.trim(),
            logoLoaded: [...document.images].every(
              (img) => img.complete && img.naturalWidth > 0,
            ),
            video: video && {
              src: video.getAttribute("src"),
              time: video.currentTime,
              duration: video.duration,
              decoded:
                !video.error &&
                video.readyState >= video.HAVE_CURRENT_DATA &&
                video.videoWidth > 0,
            },
          };
        }, t);
        const context = `${cut}: ${id} at ${t}s`;
        assert.ok(state.logoLoaded, `Missing logo in ${context}`);
        assert.equal(state.workbench, Boolean(clip), context);
        assert.equal(state.end, id === "end", context);
        if (!clip) assert.equal(state.intro, id === "intro", context);
        assert.deepEqual(state.ids, clip ? [id] : [], context);
        if (clip) {
          assert.equal(state.video.src, clip, context);
          assert.ok(state.label.endsWith(` ${caption}`), context);
          assert.ok(
            state.video.decoded && state.video.duration > 0.05,
            `Invalid video: ${context}`,
          );
          const expected =
            ((t - at) / (next - at)) * (state.video.duration - 0.05);
          assert.ok(
            Math.abs(state.video.time - expected) < 0.01,
            `Incorrect video time: ${context}`,
          );
        }
      }
      assert.deepEqual(errors, [], `${cut}: page errors`);
      console.log(`${cut}: ${timeline.length} chapters ready and seekable`);
    } catch (cause) {
      throw new Error(
        `${cut} browser check failed${errors.length ? `: ${errors.join("; ")}` : ""}`,
        { cause },
      );
    } finally {
      await page.close();
    }
  }
} finally {
  await browser.close();
  if (temp) await rm(temp, { recursive: true, force: true });
}
