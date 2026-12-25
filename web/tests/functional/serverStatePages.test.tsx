import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { Permission } from "../../src/contracts/permissions";
import type { ResourceUsage } from "../../src/api/monitoring";
import { RuntimeState } from "../../src/contracts/domains";
import { DashboardPage } from "../../src/pages/DashboardPage";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";
import { ServersPage } from "../../src/pages/ServersPage";
import { runtimeStatus } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));

const server = {
  id: "game",
  name: "Survival",
  spark_id: "node",
  spark_name: "Node",
  ember_name: "Game",
  ports: [],
  permissions: [],
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 1024,
};
const usage: ResourceUsage = {
  server_id: server.id,
  state: RuntimeState.Running,
  started_at: 600,
  sampled_at: 700,
  sample_age_seconds: 200,
  disk_sampled_at: 0,
  disk_age_seconds: 0,
  cpu_percent: null,
  memory_bytes: null,
  disk_bytes: null,
  container_error: "",
  disk_error: "",
  disk_quota_enforced: false,
  disk_quota_error: "",
};
const notReady = runtimeStatus({
  server_id: server.id,
  state: RuntimeState.Running,
  ready: false,
});

const detail = <ServerOperationsPage serverID={server.id} tab="activity" />;

const rowPages = [
  {
    name: "dashboard",
    page: <DashboardPage />,
    title: "Live",
    secondary: "Node",
    unmatched: "Unlisted",
  },
  {
    name: "list",
    page: <ServersPage />,
    title: "Survival",
    secondary: "game /#1",
    unmatched: "Unmeasured",
  },
];

async function renderRows(page: React.ReactElement) {
  const active = {
    ...server,
    id: "game /#1",
    permissions: [Permission.ServerView, Permission.ServerOperate],
    ember_update_available: true,
    ember_art_url: "/game.png",
  };
  const disabled = { ...active, id: "other", name: "Other", spark_id: "off" };
  const inventory = [
    disabled,
    { ...server, id: "inventory-only", name: "Unmeasured" },
    active,
  ];
  const responses = new Map<string, unknown>([
    ["/api/v1/servers", inventory],
    [
      "/api/v1/servers/status",
      inventory.map(({ id }) =>
        runtimeStatus({ server_id: id, state: RuntimeState.Running }),
      ),
    ],
    ["/api/v1/backups", []],
    ["/api/v1/schedules", []],
    [
      "/api/v1/monitoring",
      {
        sample_interval_seconds: 10,
        disk_fresh_for_seconds: 60,
        collected_at: 900,
        sparks: [{ id: "off", disabled: true, usage }],
        servers: [
          { ...server, name: "Unlisted", usage },
          {
            ...server,
            id: active.id,
            name: "Live",
            usage: { ...usage, server_id: active.id, sample_age_seconds: 0 },
            game: { updated_at: 900, state: { fields: { map: "Highlands" } } },
          },
          {
            ...server,
            id: disabled.id,
            name: disabled.name,
            spark_id: disabled.spark_id,
            usage: { ...usage, server_id: disabled.id },
          },
        ],
      },
    ],
  ]);
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url) => {
      if (url === "/api/v1/servers/game%20%2F%231/actions")
        return Response.json(runtimeStatus({ server_id: active.id }), {
          status: 202,
        });
      return Response.json(responses.get(String(url)));
    });
  await act(async () => {
    render(page);
  });
  return fetch;
}

test.each(rowPages)(
  "$name opens the console from the name or either row",
  async ({ page, title, secondary }) => {
    const user = userEvent.setup();
    await renderRows(page);
    const trigger = screen.getByRole("button", { name: `Open ${title}` });
    const row = trigger.closest("tr")!;
    expect(trigger.parentElement?.textContent).toContain(secondary);
    within(row).getByText("Ember update available");
    expect(row.querySelector("img")?.getAttribute("src")).toBe("/game.png");
    const route = "#servers/game%20%2F%231/console";
    const original = window.location.href;
    try {
      trigger.focus();
      await user.keyboard("{Enter}");
      expect(window.location.hash).toBe(route);
      for (const target of [row, row.nextElementSibling!]) {
        window.history.replaceState(null, "", original);
        await user.click(target);
        expect(window.location.hash).toBe(route);
      }
    } finally {
      window.history.replaceState(null, "", original);
    }
  },
);

test.each(rowPages)(
  "$name joins game data and quick controls by server ID",
  async ({ page, title, unmatched }) => {
    const user = userEvent.setup();
    const fetch = await renderRows(page);
    const initialHash = window.location.hash;
    const trigger = screen.getByRole("button", { name: `Open ${title}` });
    const row = within(trigger.closest("tr")!);
    row.getByText("Highlands");
    expect(screen.getAllByText("Highlands")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "Stop Other" })).toHaveProperty(
      "disabled",
      true,
    );
    expect(screen.getAllByRole("button", { name: /^Stop / })).toHaveLength(2);
    screen.getByRole("button", { name: `Open ${unmatched}` });
    await user.click(row.getByRole("button", { name: `Stop ${title}` }));
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/servers/game%20%2F%231/actions",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ action: "stop" }),
      }),
    );
    row.getByText("Stopped");
    expect(screen.getAllByText("Game data unavailable")).toHaveLength(2);
    expect(window.location.hash).toBe(initialHash);
  },
);

test.each([
  {
    name: "list without status",
    page: <ServersPage />,
    statuses: [],
    label: "Unavailable",
  },
  {
    name: "detail without status",
    page: detail,
    statuses: [],
    label: "Unavailable",
  },
  {
    name: "dashboard without status",
    page: <DashboardPage />,
    statuses: [],
    label: "Running",
  },
  {
    name: "list before readiness",
    page: <ServersPage />,
    statuses: [notReady],
    label: "Starting",
  },
  {
    name: "detail before readiness",
    page: detail,
    statuses: [notReady],
    label: "Starting",
  },
  {
    name: "dashboard before readiness",
    page: <DashboardPage />,
    statuses: [notReady],
    label: "Running",
  },
  {
    name: "dashboard after stop",
    page: <DashboardPage />,
    statuses: [
      runtimeStatus({ server_id: server.id, state: RuntimeState.Stopped }),
    ],
    label: "Stopped",
  },
])(
  "$name shows $label with stale running usage",
  async ({ page, statuses, label }) => {
    const responses = new Map<string, unknown>([
      ["/api/v1/servers", [server]],
      ["/api/v1/servers/status", statuses],
      ["/api/v1/servers/game", server],
      ["/api/v1/backups", []],
      ["/api/v1/schedules", []],
      [
        "/api/v1/monitoring",
        {
          sample_interval_seconds: 10,
          disk_fresh_for_seconds: 60,
          collected_at: 900,
          servers: [{ ...server, usage }],
        },
      ],
    ]);
    vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
      Response.json(responses.get(String(url))),
    );
    await act(async () => {
      render(page);
    });
    expect(
      screen.getByText(label, { selector: ".server-state .status-pill" }),
    ).toBeTruthy();
    expect(document.querySelector(".server-state-timing")?.textContent).toBe(
      label === "Running" ? "Uptime 5m" : undefined,
    );
  },
);
