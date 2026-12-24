/// <reference lib="es2024.promise" />
import type { ReactNode } from "react";
import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import * as pages from "../../src/api/pluginPages";
import * as notifications from "../../src/api/notifications";
import * as logAlerts from "../../src/api/logAlerts";
import * as panelUpdate from "../../src/api/panelUpdate";
import * as servers from "../../src/api/servers";
import { App } from "../../src/App";
import { Permission } from "../../src/contracts/permissions";
import { useServerPluginPages } from "../../src/hooks/usePluginPages";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { ServerRoute } from "../../src/routing/ServerRoute";
import { RuntimeState } from "../../src/contracts/domains";
import {
  authenticatedSession,
  runtimeStatus,
  serverFixture,
} from "../fixtures";

let session = authenticatedSession;
let statuses: Record<string, ReturnType<typeof runtimeStatus>>;
vi.mock("../../src/hooks/useAuthentication", () => ({
  AuthenticationProvider: ({ children }: { children: ReactNode }) => children,
  useAuthentication: () => ({ session }),
}));
vi.mock("../../src/hooks/useServerRuntime", () => ({
  useServerRuntime: () => ({ statuses }),
}));
vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));
vi.mock("../../src/components/servers/ServerActivity", () => ({
  ServerActivity: () => <div>Activity content</div>,
}));
vi.mock("../../src/pages/DashboardPage", () => ({
  DashboardPage: () => <h1>Home</h1>,
}));
vi.mock("../../src/pages/PluginsPage", () => ({
  PluginsPage: () => <h1>Manage plugins</h1>,
}));
vi.mock("../../src/components/plugins/PluginPageFrame", () => ({
  PluginPageFrame: ({
    page,
    serverID,
    serverName,
  }: {
    page: pages.PluginPage;
    serverID?: string;
    serverName?: string;
  }) => (
    <article>
      {page.plugin_id}/{page.id} {page.revision}
      {serverID && ` on ${serverName} (${serverID})`}
    </article>
  ),
}));

const sidebar: pages.PluginPage = {
  plugin_id: "atlas",
  plugin_name: "World Atlas",
  id: "map",
  name: "World map",
  location: "sidebar",
  revision: "rev1",
};
const tab: pages.PluginPage = { ...sidebar, location: "server" };
const viewer = serverFixture({
  id: "world/1",
  name: "Survival",
  permissions: [Permission.ServerView],
  status: RuntimeState.Stopped,
});
const preview = {
  ...authenticatedSession,
  view_as: { admin_user_id: 1, admin_name: "Admin", admin_username: "admin" },
};

const dialog = HTMLDialogElement.prototype;
const { showModal, close } = dialog;
beforeEach(() => {
  session = authenticatedSession;
  statuses = {};
  dialog.showModal = function () {
    this.open = true;
  };
  dialog.close = function () {
    this.open = false;
  };
  vi.spyOn(panelUpdate, "availablePanelVersion").mockResolvedValue(undefined);
  vi.stubGlobal("matchMedia", () => new EventTarget());
  vi.spyOn(notifications, "unreadNotifications").mockResolvedValue(0);
  vi.spyOn(servers, "getServer").mockResolvedValue(viewer);
  vi.spyOn(logAlerts, "listLogAlerts").mockResolvedValue([]);
});
afterEach(() => {
  vi.useRealTimers();
  dialog.showModal = showModal;
  dialog.close = close;
});

test("one listing powers both menus and only the chosen extension opens", async () => {
  const list = vi
    .spyOn(pages, "listPluginPages")
    .mockResolvedValue([
      { ...sidebar, plugin_id: "other", plugin_name: "Another plugin" },
      sidebar,
    ]);
  replaceCurrentRoute("dashboard");
  render(<App />);
  const link = await screen.findByRole("link", { name: /World map.*Atlas/ });
  expect(link.getAttribute("href")).toBe("#extension/atlas/map");
  expect(screen.queryByRole("article")).toBeNull();
  expect(
    screen.getByRole("link", { current: "page" }).getAttribute("href"),
  ).toBe("#dashboard");
  fireEvent.click(screen.getByRole("button", { name: "Open navigation" }));
  const menu = within(screen.getByRole("dialog"));
  fireEvent.click(menu.getByRole("link", { name: /World map.*Atlas/ }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect((await screen.findByRole("article")).textContent).toBe(
    "atlas/map rev1",
  );
  expect(screen.getByRole("link", { current: "page" }).textContent).toContain(
    "World Atlas",
  );
  expect(list).toHaveBeenCalledTimes(1);
  expect(list).toHaveBeenCalledWith(undefined, expect.any(AbortSignal));
});

test("admin navigation keeps notifications in the toolbar and extensions after built-ins", async () => {
  session = { ...authenticatedSession, admin: true };
  vi.spyOn(pages, "listPluginPages").mockResolvedValue([sidebar]);
  replaceCurrentRoute("dashboard");
  render(<App />);
  const menu = within(
    screen.getByRole("navigation", { name: "Main navigation" }),
  );
  await menu.findByRole("link", { name: /World map/ });
  expect(
    menu.getAllByRole("link").map((link) => link.getAttribute("href")),
  ).toEqual([
    "#dashboard",
    "#sparks",
    "#embers",
    "#servers",
    "#backups",
    "#jobs",
    "#users",
    "#roles",
    "#schedules",
    "#statusPages",
    "#plugins",
    "#audit",
    "#extension/atlas/map",
  ]);
  expect(
    screen.getByRole("link", { name: /Notifications/ }).getAttribute("href"),
  ).toBe("#notifications");
});

test("leaving management checks the new listing before opening an old link", async () => {
  session = { ...authenticatedSession, admin: true };
  const refresh = Promise.withResolvers<pages.PluginPage[]>();
  vi.spyOn(pages, "listPluginPages")
    .mockResolvedValueOnce([sidebar])
    .mockReturnValueOnce(refresh.promise);
  replaceCurrentRoute("plugins");
  render(<App />);
  await screen.findByText("Manage plugins");
  await screen.findByRole("link", { name: /World map/ });
  act(() => replaceCurrentRoute("extension/atlas/map"));
  expect(screen.queryByRole("article")).toBeNull();
  refresh.resolve([]);
  await screen.findByText("Plugin page unavailable.");
  expect(screen.queryByRole("link", { name: /World map/ })).toBeNull();
});

test("a direct link stays mounted on refresh and closes on a failed check", async () => {
  const list = vi.spyOn(pages, "listPluginPages").mockResolvedValue([sidebar]);
  replaceCurrentRoute("extension/atlas/map");
  render(<App />);
  const frame = await screen.findByRole("article");
  list.mockResolvedValueOnce([{ ...sidebar }]);
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
  });
  expect(screen.getByRole("article")).toBe(frame);
  list.mockResolvedValueOnce([{ ...sidebar, revision: "rev2" }]);
  window.dispatchEvent(new Event("focus"));
  await screen.findByText("atlas/map rev2");
  expect(screen.getByRole("article")).not.toBe(frame);
  list.mockRejectedValueOnce(new Error("offline"));
  window.dispatchEvent(new Event("focus"));
  await screen.findByText("Plugin page unavailable.");
  expect(screen.queryByRole("article")).toBeNull();
  expect(screen.queryByRole("link", { current: "page" })).toBeNull();
});

test("a server viewer without console or action grants can open an assigned tab", async () => {
  const list = vi.spyOn(pages, "listPluginPages").mockResolvedValue([tab]);
  replaceCurrentRoute("servers/world%2F1/console");
  render(<ServerRoute />);
  const link = await screen.findByRole("link", { name: /World map/ });
  expect(link.getAttribute("href")).toBe("#servers/world%2F1/plugin:atlas:map");
  expect(screen.getByText("Activity content")).toBeTruthy();
  expect(screen.queryByRole("article")).toBeNull();
  fireEvent.click(link);
  expect((await screen.findByRole("article")).textContent).toBe(
    "atlas/map rev1 on Survival (world/1)",
  );
  expect(link.getAttribute("aria-current")).toBe("page");
  expect(screen.queryByText("Activity content")).toBeNull();
  expect(list).toHaveBeenCalledTimes(1);
  expect(list).toHaveBeenCalledWith(viewer.id, expect.any(AbortSignal));
  list.mockResolvedValue([]);
  window.dispatchEvent(new Event("focus"));
  await screen.findByText("Plugin page unavailable.");
  expect(screen.queryByRole("article")).toBeNull();
  expect(screen.queryByText("Activity content")).toBeNull();
});

test("installation gates console but leaves assigned plugin tabs and activity reachable", async () => {
  statuses[viewer.id] = runtimeStatus({
    server_id: viewer.id,
    state: RuntimeState.NotInstalled,
  });
  vi.mocked(servers.getServer).mockResolvedValue({
    ...viewer,
    permissions: [Permission.ServerView, Permission.ServerConsoleRead],
  });
  vi.spyOn(pages, "listPluginPages").mockResolvedValue([tab]);
  replaceCurrentRoute("servers/world%2F1/console");
  render(<ServerRoute />);
  await screen.findByText("Ready to install");
  const link = await screen.findByRole("link", { name: /World map/ });
  fireEvent.click(link);
  await screen.findByRole("article");
  expect(screen.queryByText("Ready to install")).toBeNull();
  act(() => replaceCurrentRoute("servers/world%2F1/activity"));
  expect(screen.getByText("Activity content")).toBeTruthy();
});

test("a direct server tab waits for assignment and rejects trailing path segments", async () => {
  const pending = Promise.withResolvers<pages.PluginPage[]>();
  const list = vi
    .spyOn(pages, "listPluginPages")
    .mockReturnValue(pending.promise);
  replaceCurrentRoute("servers/world%2F1/plugin:atlas:map");
  render(<ServerRoute />);
  await waitFor(() => expect(list).toHaveBeenCalled());
  expect(screen.queryByText("Activity content")).toBeNull();
  expect(screen.queryByRole("article")).toBeNull();
  pending.resolve([tab]);
  await screen.findByRole("article");
  act(() => replaceCurrentRoute("servers/world%2F1/plugin:atlas:map/more"));
  await screen.findByText("Plugin page unavailable.");
  expect(screen.queryByRole("article")).toBeNull();
});

test("view-as cannot discover or open either type of extension", async () => {
  session = preview;
  const list = vi.spyOn(pages, "listPluginPages");
  replaceCurrentRoute("extension/atlas/map");
  render(<App />);
  await screen.findByText("Plugin page unavailable.");
  act(() => replaceCurrentRoute("servers/world%2F1/plugin:atlas:map"));
  await screen.findByRole("heading", { name: "Survival" });
  await screen.findByText("Plugin page unavailable.");
  expect(list).not.toHaveBeenCalled();
});

test("even an administrator needs server.view to discover tabs", async () => {
  session = { ...authenticatedSession, admin: true };
  vi.mocked(servers.getServer).mockResolvedValue({
    ...viewer,
    permissions: [],
  });
  const list = vi.spyOn(pages, "listPluginPages");
  replaceCurrentRoute("servers/world%2F1/plugin:atlas:map");
  render(<ServerRoute />);
  await screen.findByText("Plugin page unavailable.");
  expect(list).not.toHaveBeenCalled();
});

test("periodic rediscovery drops revoked pages without waiting for focus", async () => {
  vi.useFakeTimers();
  vi.spyOn(pages, "listPluginPages")
    .mockResolvedValueOnce([tab])
    .mockResolvedValue([]);
  const { result } = renderHook(() => useServerPluginPages(viewer.id));
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(result.current).toEqual([tab]);
  await act(() => vi.advanceTimersByTimeAsync(30000));
  expect(result.current).toEqual([]);
});
