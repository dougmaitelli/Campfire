import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  DevicePushControl,
  DevicePushProvider,
} from "../../src/hooks/useDevicePush";
import * as device from "../../src/api/devicePush";
import { logout } from "../../src/api/auth";

vi.mock("../../src/api/devicePush", async (original) => ({
  ...(await original<typeof device>()),
  enablePush: vi.fn(),
  disablePush: vi.fn(),
}));

const label = "Push notifications on this device";
const toggle = () =>
  screen.getByRole<HTMLInputElement>("switch", { name: label });
function mount(user: number | null = 7) {
  return render(
    <DevicePushProvider user={user}>
      <DevicePushControl />
    </DevicePushProvider>,
  );
}
const prompt = vi.fn<() => Promise<NotificationPermission>>();
function permission(permission: NotificationPermission) {
  vi.stubGlobal("Notification", { permission, requestPermission: prompt });
}
beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  vi.stubGlobal("PushManager", class {});
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: {},
  });
  permission("granted");
});
afterEach(() => {
  cleanup();
  Reflect.deleteProperty(navigator, "serviceWorker");
  Reflect.deleteProperty(navigator, "standalone");
  vi.unstubAllGlobals();
  localStorage.clear();
});

it("does nothing in preview or an ordinary tab, including with permission granted", () => {
  mount(null);
  expect(screen.queryByRole("switch")).toBeNull();
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  mount();
  expect(screen.queryByRole("switch")).toBeNull();
  expect(device.enablePush).not.toHaveBeenCalled();
  expect(device.disablePush).not.toHaveBeenCalled();
});

it("offers push on iOS standalone, asks only on click, and allows retry after dismissal", async () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  Object.defineProperty(navigator, "standalone", {
    configurable: true,
    value: true,
  });
  permission("default");
  mount();
  await screen.findByText(/Enable push to get notified/);
  expect(prompt).not.toHaveBeenCalled();
  prompt.mockResolvedValueOnce("default").mockResolvedValueOnce("granted");
  fireEvent.click(screen.getByRole("button", { name: "Enable notifications" }));
  await screen.findByText(/Permission was not granted/);
  expect(device.enablePush).not.toHaveBeenCalled();
  fireEvent.click(toggle());
  await screen.findByText(/are on for this device/);
  expect(toggle().checked).toBe(true);
});

it("finishes old push work and expired logout before auto-subscribing again", async () => {
  const events: string[] = [];
  let finish!: () => void;
  const pending = new Promise<void>((resolve) => {
    finish = resolve;
  });
  vi.mocked(device.enablePush)
    .mockImplementationOnce(async () => {
      await pending;
      events.push("old subscription");
    })
    .mockImplementationOnce(async () => {
      events.push("new subscription");
    });
  Object.assign(navigator.serviceWorker, {
    getRegistration: async () => ({
      pushManager: {
        getSubscription: async () => ({
          unsubscribe: async () => {
            events.push("unsubscribe");
            return true;
          },
        }),
      },
    }),
  });
  vi.stubGlobal("fetch", async () => new Response(null, { status: 401 }));
  mount();
  await vi.waitFor(() => expect(device.enablePush).toHaveBeenCalledOnce());
  const leaving = logout();
  cleanup();
  mount(8);
  finish();
  await leaving;
  await screen.findByText(/are on for this device/);
  expect(events).toEqual([
    "old subscription",
    "unsubscribe",
    "new subscription",
  ]);
  expect(prompt).not.toHaveBeenCalled();
});

it("auto-registers granted devices, then persists an explicit off across launches", async () => {
  mount();
  await screen.findByText(/are on for this device/);
  fireEvent.click(toggle());
  await screen.findByText(/are off on this device/);
  cleanup();
  mount();
  await screen.findByText(/are off on this device/);
  expect(device.enablePush).toHaveBeenCalledTimes(1);
  expect(prompt).not.toHaveBeenCalled();
});

it("distinguishes denied permission from unsupported installations", async () => {
  permission("denied");
  mount();
  await screen.findByText(/Notifications are blocked/);
  expect(toggle().disabled).toBe(true);
  cleanup();
  vi.stubGlobal("isSecureContext", false);
  mount();
  await screen.findByText(/does not support push/);
  expect(toggle().disabled).toBe(true);
  expect(device.enablePush).not.toHaveBeenCalled();
});

it("does not show enabled while pending or when the panel rejects registration", async () => {
  vi.mocked(device.enablePush).mockRejectedValueOnce(
    new Error("registration rejected"),
  );
  mount();
  expect(toggle().disabled).toBe(true);
  expect(toggle().checked).toBe(false);
  await screen.findByText(/could not be updated/);
  expect(toggle().checked).toBe(false);
});

it("offers notifications once, remembers Not now, and leaves Profile available", async () => {
  permission("default");
  mount();
  await screen.findByRole("button", { name: "Enable notifications" });
  expect(prompt).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Not now" }));
  await screen.findByText(/are off on this device/);
  cleanup();
  mount();
  await screen.findByText(/are off on this device/);
  expect(
    screen.queryByRole("button", { name: "Enable notifications" }),
  ).toBeNull();
  expect(prompt).not.toHaveBeenCalled();
  prompt.mockResolvedValueOnce("granted");
  fireEvent.click(toggle());
  await screen.findByText(/are on for this device/);
});
