import { act, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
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
