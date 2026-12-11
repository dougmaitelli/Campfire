import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { expect, it, vi } from "vitest";

const script = readFileSync(
  `${import.meta.dirname}/../../public/service-worker.js`,
  "utf8",
);
function worker() {
  const events = new Map<string, (event: unknown) => void>();
  const clients = { matchAll: vi.fn(), openWindow: vi.fn() };
  const showNotification = vi.fn();
  runInNewContext(script, {
    URL,
    self: {
      navigator: { language: "en" },
      location: { origin: "https://campfire.test" },
      registration: { showNotification },
      clients,
      addEventListener: (name: string, fn: (event: unknown) => void) =>
        events.set(name, fn),
    },
  });
  async function dispatch(name: string, event: object) {
    let work: Promise<unknown> | undefined;
    events.get(name)!({
      ...event,
      waitUntil: (promise: Promise<unknown>) => {
        work = promise;
      },
    });
    await work;
  }
  return { events, clients, showNotification, dispatch };
}

it("displays generic lock-screen text tagged only by notification ID; never intercepts fetch", async () => {
  const { dispatch, showNotification, events } = worker();
  await dispatch("push", {
    data: {
      json: () => ({
        id: 19,
        title: "private server",
        body: "secret",
        url: "https://external.test",
      }),
    },
  });
  expect(showNotification).toHaveBeenCalledWith("Campfire", {
    body: "You have a new inbox notification.",
    icon: "/icons/app-192.png",
    tag: "campfire-notification-19",
  });
  expect(events.has("fetch")).toBe(false);
});

it("ignores supplied click targets and does not commandeer another app's window", async () => {
  const { clients, dispatch } = worker();
  const close = vi.fn();
  const navigate = vi.fn();
  clients.matchAll.mockResolvedValue([
    { url: "https://external.test/", navigate },
    { url: "https://campfire.test/status/example", navigate },
  ]);
  await dispatch("notificationclick", {
    notification: { close, data: { url: "https://external.test/" } },
  });
  expect(close).toHaveBeenCalledOnce();
  expect(navigate).not.toHaveBeenCalled();
  expect(clients.openWindow).toHaveBeenCalledWith(
    "https://campfire.test/#notifications",
  );
});

it("navigates and focuses an existing Campfire window", async () => {
  const { clients, dispatch } = worker();
  const focus = vi.fn();
  const navigate = vi.fn().mockResolvedValue({ focus });
  clients.matchAll.mockResolvedValue([
    { url: "https://campfire.test/#home", navigate },
  ]);
  await dispatch("notificationclick", { notification: { close: vi.fn() } });
  expect(navigate).toHaveBeenCalledWith("https://campfire.test/#notifications");
  expect(focus).toHaveBeenCalledOnce();
  expect(clients.openWindow).not.toHaveBeenCalled();
});
