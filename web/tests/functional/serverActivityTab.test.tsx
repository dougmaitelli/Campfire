import { Permission } from "../../src/contracts/permissions";
import { RuntimeState } from "../../src/contracts/domains";
import { expect, test, vi } from "vitest";
import { act, render, screen, within } from "@testing-library/react";
import * as servers from "../../src/api/servers";
import * as logAlerts from "../../src/api/logAlerts";
import { ServerRoute } from "../../src/routing/ServerRoute";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));
vi.mock("../../src/hooks/useServerRuntime", () => ({
  useServerRuntime: () => ({ statuses: {} }),
}));
vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));
vi.mock("../../src/hooks/useResourceHistory", () => ({
  useResourceHistory: () => null,
}));
vi.mock("../../src/components/servers/ServerUptimeHistory", () => ({
  ServerUptimeHistory: () => null,
}));
vi.mock("../../src/components/servers/ServerConsole", () => ({
  ServerConsole: () => <div>Console content</div>,
}));
vi.mock("../../src/components/servers/ServerFileBrowser", () => ({
  ServerFileBrowser: ({ initialFile }: { initialFile?: string }) => (
    <div>Files content {initialFile}</div>
  ),
}));
vi.mock("../../src/components/servers/ServerBackups", () => ({
  ServerBackups: () => <div>Backups content</div>,
}));
vi.mock("../../src/components/servers/ServerActivity", () => ({
  ServerActivity: () => <div>Activity content</div>,
}));

const server: servers.Server = {
  id: "game",
  name: "Test server",
  description: "",
  spark_id: "node",
  ember_id: "ember",
  image: "game:latest",
  variables: {},
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 1024,
  ports: [],
  ember_hash: "hash",
  ember_update_available: false,
  owner_user_id: 1,
  permissions: [
    Permission.ServerView,
    Permission.ServerOperate,
    Permission.ServerConsoleRead,
  ],
  spark_name: "Node",
  ember_name: "Game",
  game_address: "",
  status: RuntimeState.Running,
  created_at: "2026-10-25",
};

function mockServer(overrides: Partial<servers.Server>) {
  vi.spyOn(servers, "getServer").mockResolvedValue({ ...server, ...overrides });
  vi.spyOn(logAlerts, "listLogAlerts").mockResolvedValue([]);
}

test("server tabs follow the default and keep ordered, encoded links and file destinations", async () => {
  mockServer({
    id: "world/1",
    permissions: [
      ...server.permissions,
      Permission.ServerFilesRead,
      Permission.ServerBackupsRead,
    ],
  });
  replaceCurrentRoute("servers/world%2F1");
  render(<ServerRoute />);
  await screen.findByText("Console content");
  const nav = within(
    screen.getByRole("navigation", { name: "Server operations" }),
  );
  expect(
    nav
      .getAllByRole("link")
      .map((link) => [link.textContent, link.getAttribute("href")]),
  ).toEqual([
    ["Console", "#servers/world%2F1/console"],
    ["Files", "#servers/world%2F1/files"],
    ["Backups", "#servers/world%2F1/backups"],
    ["Activity", "#servers/world%2F1/activity"],
  ]);
  act(() => replaceCurrentRoute("servers/world%2F1/files/logs%2Fgame.log"));
  expect(screen.getByText("Files content logs/game.log")).toBeTruthy();
  act(() => replaceCurrentRoute("servers/world%2F1/backups"));
  expect(screen.getByText("Backups content")).toBeTruthy();
  expect(nav.getByRole("link", { current: "page" }).textContent).toBe(
    "Backups",
  );
});

test.each(["console", "files", "unknown"])(
  "%s falls back to the first permitted tab",
  async (tab) => {
    mockServer({
      permissions: [Permission.ServerView, Permission.ServerBackupsRead],
    });
    render(<ServerOperationsPage serverID="game" tab={tab} />);
    await screen.findByText("Backups content");
    const nav = within(
      screen.getByRole("navigation", { name: "Server operations" }),
    );
    expect(nav.getAllByRole("link").map((link) => link.textContent)).toEqual([
      "Backups",
      "Activity",
    ]);
    expect(nav.getByRole("link", { current: "page" }).textContent).toBe(
      "Backups",
    );
  },
);

test("no built-in tab opens without server.view", async () => {
  mockServer({ permissions: [Permission.ServerConsoleRead] });
  render(<ServerOperationsPage serverID="game" tab="console" />);
  await screen.findByText(/Additional permissions are required/);
  expect(screen.queryByText("Console content")).toBeNull();
  expect(screen.queryByRole("link", { current: "page" })).toBeNull();
});

test.each([true, false, undefined])(
  "activity is available independently of game integration setting %s, including direct links",
  async (enabled) => {
    mockServer(enabled === undefined ? {} : { game_integration: enabled });
    render(<ServerOperationsPage serverID="game" tab="activity" />);
    await screen.findByRole("heading", { name: "Test server" });
    expect(screen.getByRole("link", { name: "Activity" })).toBeDefined();
    expect(screen.getByText("Activity content")).toBeDefined();
    expect(screen.queryByText("Console content")).toBeNull();
  },
);
