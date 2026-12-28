// Records only the disposable local panel. The capture URLs and reset credential
// are deliberately not configurable: this workflow creates real fixture records.
import { execFile, execFileSync } from "node:child_process";
import { mkdir } from "node:fs/promises";
import { promisify } from "node:util";
import path from "node:path";
import { displaySessionVersion } from "../e2e/scripts/session-version.ts";
import storyboard from "./storyboard.cjs";
import { publishCapture } from "./capture-publication.mjs";
import { importEmber, createServer, installServer } from "./provision.mjs";
import { connectAgent, openApiTokens, schedule } from "./operations.mjs";
import {
  discordCard,
  gameIntegration,
  installGameClub,
  invitePlayers,
  prepareDiscord,
  statusPage,
} from "./community.mjs";

const baseURL = "http://127.0.0.1:8099";
const viewport = { width: 1440, height: 900 };
const out = path.resolve(import.meta.dirname, storyboard.footage);
const clips = storyboard.chapters
  .filter((chapter) => chapter.clip)
  .map((chapter) => path.basename(chapter.clip));
const run = promisify(execFile);

// Importing this module checks all chapter imports without touching the panel.
if (import.meta.main) {
  const { chromium, expect } =
    await import("../e2e/node_modules/@playwright/test/index.mjs");
  const version = execFileSync(
    "git",
    ["tag", "--list", "--sort=-version:refname", "v[0-9]*"],
    { cwd: import.meta.dirname, encoding: "utf8" },
  ).match(/^v\d+\.\d+\.\d+$/m)?.[0];
  if (!version)
    throw new Error("Launch capture requires a local release tag (vX.Y.Z).");

  const controller = new AbortController();
  for (const name of ["SIGINT", "SIGTERM", "SIGHUP"]) {
    process.once(name, () =>
      controller.abort(new Error(`Capture interrupted by ${name}`)),
    );
  }
  const { signal } = controller;
  await mkdir(path.dirname(out), { recursive: true });
  await publishCapture(
    out,
    { clips, viewport, signal },
    async (stage, scratch) => {
      const club = path.join(scratch, "game-club.campfire-plugin");
      await run("plugins/build.sh", ["plugins/examples/club", club], {
        cwd: path.resolve(import.meta.dirname, ".."),
        signal,
      });
      const browser = await chromium.launch({
        handleSIGINT: false,
        handleSIGTERM: false,
        handleSIGHUP: false,
      });
      const stop = () => void browser.close();
      signal.addEventListener("abort", stop, { once: true });
      try {
        signal.throwIfAborted();
        return await capture(browser, stage, scratch, {
          expect,
          signal,
          version,
          club,
        });
      } finally {
        signal.removeEventListener("abort", stop);
        await browser.close();
      }
    },
  );
}

async function capture(
  browser,
  stage,
  scratch,
  { expect, signal, version, club },
) {
  const page = await browser.newPage({
    baseURL,
    viewport,
    timezoneId: "UTC",
    locale: "en-US",
    serviceWorkers: "block",
  });
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"], {
    origin: baseURL,
  });
  page.setDefaultTimeout(8000);
  const reset = await page.request.post("/__test/reset?profile=launch", {
    headers: { "X-Campfire-E2E": "reset" },
  });
  if (reset.status() !== 204)
    throw new Error("Capture requires the disposable Campfire E2E harness");
  await displaySessionVersion(page, version);
  await page.goto("/");
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("Campfire-E2E-Password1!");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
  await expect(page.locator(".sidebar .brand-version:visible")).toHaveText(
    /^v?\d+\.\d+\.\d+(?:[-+][\w.-]+)?$/,
  );
  const hold = (ms) => page.waitForTimeout(ms);
  async function click(locator) {
    await locator.hover();
    await hold(170);
    await locator.click();
    await hold(180);
  }
  async function type(locator, text) {
    await click(locator);
    await locator.fill("");
    await locator.pressSequentially(text, { delay: 55 });
  }
  const tools = { page, click, type, hold, expect };
  async function consoleCommand() {
    const input = page.getByRole("combobox", { name: "Command", exact: true });
    await type(input, "say Welcome to game night!");
    await hold(420);
    await click(
      page.getByRole("button", { name: "Send command", exact: true }),
    );
    await expect(
      page.getByRole("region", { name: "Console output" }),
    ).toContainText("Command accepted.");
  }
  async function editServerFile() {
    const file = page.getByRole("button", {
      name: "server.properties",
      exact: true,
    });
    const editor = page.getByRole("textbox", {
      name: "/server.properties",
      exact: true,
    });
    await click(file);
    const original = await editor.inputValue();
    await expect(editor).toHaveValue(/^motd=[^\n]*\n/);
    await click(editor);
    await editor.press("Control+Home");
    await editor.press("Shift+End");
    const greeting = "motd=Welcome to game night!";
    await editor.pressSequentially(greeting, { delay: 55 });
    const edited = original.replace(/^motd=[^\n]*/, greeting);
    await expect(editor).toHaveValue(edited);
    await hold(500);
    const dirty = page.getByText("Unsaved changes", { exact: true });
    await expect(dirty).toBeVisible();
    await click(page.getByRole("button", { name: "Save file", exact: true }));
    await expect(dirty).toBeHidden();
    await expect(editor).toHaveValue(edited);
  }
  async function record(name, route, act, prepare) {
    // A hash change alone keeps the previous shot's open drawer and unsaved draft.
    await page.goto("about:blank");
    await page.goto("/#" + route);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    if (name === "console") {
      await expect(
        page.getByRole("combobox", { name: "Command", exact: true }),
      ).toBeVisible();
    }
    await prepare?.(tools);
    await page.evaluate(() => globalThis.document.fonts.ready);
    await hold(300);
    const raw = path.join(scratch, name + ".webm");
    let frames = 0;
    await page.screencast.start({
      path: raw,
      size: viewport,
      onFrame: () => {
        frames++;
      },
    });
    let result;
    try {
      await page.screencast.showActions({
        cursor: "pointer",
        duration: 450,
        style: {
          title: "display: none !important",
          point:
            "width:16px;height:16px;border-radius:50%;border:2px solid #ffb267;background:#ffae5529",
        },
      });
      await hold(450);
      result = await act(tools);
      await hold(1100);
    } finally {
      await page.screencast.hideActions();
      await page.screencast.stop();
    }
    if (frames < 2) throw new Error(`No moving footage recorded for ${name}`);
    // Seekable files, short GOPs: TrailerKit scrubs each clip frame-by-frame.
    await run(
      process.env.FFMPEG_PATH || "ffmpeg",
      [
        "-v",
        "error",
        "-xerror",
        "-y",
        "-i",
        raw,
        "-an",
        "-c:v",
        "libvpx-vp9",
        "-threads",
        "4",
        "-row-mt",
        "1",
        "-cpu-used",
        "6",
        "-crf",
        "26",
        "-b:v",
        "0",
        "-g",
        "12",
        path.join(stage, name + ".webm"),
      ],
      { signal },
    );
    console.log("Recorded", name);
    return result;
  }
  const { ember, catalog } = await record("ember", "embers", importEmber);
  const id = await record("create", "servers", (tools) =>
    createServer(tools, ember),
  );
  const route = `servers/${encodeURIComponent(id)}`;
  await record("install", `${route}/console`, installServer);
  await record("console", `${route}/console`, consoleCommand);
  await record("game", `${route}/console`, gameIntegration);
  await prepareDiscord(tools);
  await record("discord", `${route}/console`, discordCard);
  await record("files", `${route}/files`, editServerFile);
  await record("schedule", "schedules", schedule);
  await record("mcp", "dashboard", connectAgent, openApiTokens);
  await record("status", "statusPages", statusPage);

  // Keep optional navigation out of every built-in workflow.
  await record("plugin", "plugins", (tools) => installGameClub(tools, club));
  await record("club", `${route}/console`, invitePlayers);
  return catalog;
}
