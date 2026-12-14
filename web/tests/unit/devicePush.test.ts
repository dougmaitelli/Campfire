import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { disablePush, enablePush } from "../../src/api/devicePush";
import { logout } from "../../src/api/auth";
import { apiFetch, setCSRFToken } from "../../src/api/client";

const signal = new AbortController().signal;
const key = new Uint8Array([1, 2, 3]);
const sub = (endpoint: string) => ({
  endpoint,
  options: { applicationServerKey: key.buffer },
  unsubscribe: vi.fn().mockResolvedValue(true),
  toJSON: () => ({
    endpoint,
    keys: { auth: "auth", p256dh: "public" },
    expirationTime: null,
  }),
});
let current: ReturnType<typeof sub> | null;
const subscribe = vi.fn(() =>
  Promise.resolve((current = sub(`https://push.example/${++sequence}`))),
);
let sequence = 0;
const fetch = vi.fn<typeof window.fetch>();
const ok = () => new Response(null, { status: 204 });
const config = () => Response.json({ public_key: "AQID" });

beforeEach(() => {
  localStorage.clear();
  current = null;
  sequence = 0;
  subscribe.mockClear();
  fetch.mockReset();
  const registration = {
    pushManager: { getSubscription: () => Promise.resolve(current), subscribe },
  };
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: {
      register: vi.fn().mockResolvedValue(registration),
      ready: Promise.resolve(registration),
      getRegistration: vi.fn().mockResolvedValue(registration),
    },
  });
  vi.stubGlobal("fetch", fetch);
});
afterEach(() => {
  Reflect.deleteProperty(navigator, "serviceWorker");
  localStorage.clear();
});

it("keeps push on passive expiry but revokes locally on explicit expired logout", async () => {
  current = sub("https://push.example/this-install");
  fetch
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }));
  await apiFetch("/api/v1/auth/profile");
  expect(current.unsubscribe).not.toHaveBeenCalled();
  setCSRFToken("stale");
  await logout();
  const [path, init] = fetch.mock.calls[1]!;
  expect(path).toBe("/api/v1/auth/logout");
  expect(init?.method).toBe("POST");
  expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe("stale");
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(current.unsubscribe).toHaveBeenCalledOnce();
});

it("keeps push on rejected logout and tolerates local failure after success", async () => {
  current = sub("https://push.example/this-install");
  current.unsubscribe.mockRejectedValueOnce(new Error("browser failure"));
  fetch
    .mockResolvedValueOnce(
      Response.json({ error: "forbidden" }, { status: 403 }),
    )
    .mockResolvedValueOnce(ok());
  await expect(logout()).rejects.toThrow();
  expect(current.unsubscribe).not.toHaveBeenCalled();
  await expect(logout()).resolves.toBeUndefined();
  expect(current.unsubscribe).toHaveBeenCalledOnce();
});

it("reuses matching registrations but replaces them before changing account or key", async () => {
  fetch.mockImplementation((_url, init) =>
    Promise.resolve(init?.method === "PUT" ? ok() : config()),
  );
  await enablePush(1, signal);
  const original = current!;
  await enablePush(1, signal);
  expect(subscribe).toHaveBeenCalledTimes(1);
  await enablePush(2, signal);
  expect(original.unsubscribe).toHaveBeenCalledOnce();
  const second = current!;
  second.options.applicationServerKey = new Uint8Array([9]).buffer;
  await enablePush(2, signal);
  expect(second.unsubscribe).toHaveBeenCalledOnce();
  expect(subscribe).toHaveBeenCalledTimes(3);
  expect(JSON.parse(String(fetch.mock.calls.at(-1)?.[1]?.body))).toEqual({
    endpoint: current!.endpoint,
    keys: { auth: "auth", p256dh: "public" },
  });
});

it("rotates a conflicting endpoint once instead of assigning it to another account", async () => {
  fetch
    .mockResolvedValueOnce(config())
    .mockResolvedValueOnce(new Response(null, { status: 409 }))
    .mockResolvedValueOnce(ok());
  await enablePush(1, signal);
  expect(subscribe).toHaveBeenCalledTimes(2);
  expect(fetch.mock.calls[1]?.[1]?.body).not.toEqual(
    fetch.mock.calls[2]?.[1]?.body,
  );
});

it("revokes this endpoint locally on DELETE failure and retries only that endpoint", async () => {
  current = sub("https://push.example/this-install");
  fetch
    .mockResolvedValueOnce(Response.json({ error: "offline" }, { status: 503 }))
    .mockResolvedValueOnce(ok());
  await expect(disablePush(signal)).rejects.toThrow();
  expect(current.unsubscribe).toHaveBeenCalledOnce();
  current = null;
  await disablePush(signal);
  for (const [path, init] of fetch.mock.calls) {
    expect(path).toBe("/api/v1/auth/profile/push");
    expect(init?.method).toBe("DELETE");
    expect(JSON.parse(String(init?.body))).toEqual({
      endpoint: "https://push.example/this-install",
    });
  }
  expect(fetch).toHaveBeenCalledTimes(2);
});
