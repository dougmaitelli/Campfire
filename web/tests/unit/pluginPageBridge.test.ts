/// <reference lib="es2024.promise" />
import { runInNewContext } from "node:vm";
import { afterEach, expect, test, vi } from "vitest";
import * as pages from "../../src/api/pluginPages";
import { connectPluginPage } from "../../src/components/plugins/pluginPageBridge";
import sdk from "../../src/components/plugins/pluginPageSDK.js?raw";

class Port {
  onmessage?: (event: { data: unknown; ports: Port[] }) => void;
  postMessage = vi.fn();
  close = vi.fn();
  receive(data: unknown, ...ports: Port[]) {
    this.onmessage!({ data, ports });
  }
}

afterEach(() => {
  vi.useRealTimers();
});

function host() {
  vi.useFakeTimers();
  const control = new Port();
  const guest = new Port();
  vi.stubGlobal(
    "MessageChannel",
    class {
      port1 = control;
      port2 = new Port();
    },
  );
  const fail = vi.fn();
  const close = connectPluginPage(
    { postMessage: vi.fn() } as unknown as Window,
    {
      id: "map",
      name: "Map",
      plugin_id: "club.pages",
      plugin_name: "Club",
      location: "server",
      revision: "approved",
    },
    "oak",
    "<main>Map</main>",
    vi.fn(),
    vi.fn(),
    fail,
  );
  control.receive("ready", guest);
  const read = (id: number) => guest.receive({ id, method: "server.get" });
  const click = () => guest.receive("click");
  return { read, click, replies: guest.postMessage, close, fail };
}

test("a slow snapshot cannot be overtaken and expires after completion", async () => {
  const { read, replies, close } = host();
  const slow = Promise.withResolvers<unknown>();
  const api = vi
    .spyOn(pages, "getPluginPageServer")
    .mockReturnValueOnce(slow.promise)
    .mockResolvedValue({ state: "stopped" });
  read(1);
  await vi.advanceTimersByTimeAsync(2000);
  read(2);
  expect(api).toHaveBeenCalledTimes(1);
  slow.resolve({ state: "running" });
  await vi.advanceTimersByTimeAsync(500);
  read(3);
  await vi.advanceTimersByTimeAsync(501);
  read(4);
  await vi.advanceTimersByTimeAsync(0);
  expect(replies.mock.calls.map(([value]) => value.result.state)).toEqual([
    "running",
    "running",
    "running",
    "stopped",
  ]);
  close();
});

test("clicks do not consume the request quota but still count toward a flood", async () => {
  const { click, read, replies, fail } = host();
  vi.spyOn(pages, "getPluginPageServer").mockResolvedValue({ id: "oak" });
  for (let i = 0; i < 20; i++) click();
  read(1);
  await vi.advanceTimersByTimeAsync(0);
  expect(replies).toHaveBeenCalledWith({ id: 1, result: { id: "oak" } });
  for (let i = 0; i < 20; i++) click();
  expect(fail).toHaveBeenCalledWith("overloaded");
});

test("host limits pending reads, recovers and disconnects a sustained flood", async () => {
  const { read, replies, fail } = host();
  const slow = Promise.withResolvers<unknown>();
  const api = vi
    .spyOn(pages, "getPluginPageServer")
    .mockReturnValue(slow.promise);
  for (let id = 1; id <= 10; id++) read(id);
  expect(replies).toHaveBeenCalledWith({ id: 10, error: "rate_limited" });
  expect(api).toHaveBeenCalledTimes(1);
  slow.resolve({ id: "oak" });
  await vi.advanceTimersByTimeAsync(1100);
  read(11);
  await vi.advanceTimersByTimeAsync(0);
  expect(replies).toHaveBeenCalledWith({ id: 11, result: { id: "oak" } });
  for (let id = 12; id < 64; id++) read(id);
  expect(fail).toHaveBeenCalledWith("overloaded");
  const count = replies.mock.calls.length;
  await vi.advanceTimersByTimeAsync(0);
  expect(replies).toHaveBeenCalledTimes(count);
});

function guestSDK() {
  vi.useFakeTimers();
  const port = new Port();
  const guest: {
    addEventListener: () => void;
    campfire?: {
      server: { players: () => Promise<number | null> };
      actions: { run: (id: string) => Promise<boolean> };
    };
  } = { addEventListener: vi.fn() };
  runInNewContext(sdk, {
    window: guest,
    parent: { postMessage: vi.fn() },
    document: {
      currentScript: {
        dataset: {
          page: "{}",
          limits: JSON.stringify({
            pending: 2,
            readTimeout: 10,
            actionTimeout: 50,
          }),
        },
      },
    },
    MessageChannel: class {
      port1 = port;
      port2 = new Port();
    },
    setTimeout,
    clearTimeout,
  });
  return { port, ...guest.campfire! };
}

test("the SDK shares concurrent reads and preserves zero versus missing players", async () => {
  const { port, server } = guestSDK();
  const both = Promise.all([server.players(), server.players()]);
  expect(port.postMessage).toHaveBeenCalledTimes(1);
  port.receive({ id: 1, result: { game_state: { players: 0 } } });
  expect(await both).toEqual([0, 0]);
  const missing = server.players();
  port.receive({ id: 2, result: {} });
  expect(await missing).toBeNull();
});

test("the SDK releases unanswered calls and ignores their late replies", async () => {
  const { port, server, actions } = guestSDK();
  const lost = expect(server.players()).rejects.toThrow("unavailable");
  const action = expect(actions.run("invite")).rejects.toThrow("unavailable");
  await expect(actions.run("invite")).rejects.toThrow("rate_limited");
  await vi.advanceTimersByTimeAsync(51);
  await Promise.all([lost, action]);
  const next = server.players();
  port.receive({ id: 1, result: { game_state: { players: 9 } } });
  port.receive({ id: 3, result: { game_state: { players: 3 } } });
  expect(await next).toBe(3);
});
