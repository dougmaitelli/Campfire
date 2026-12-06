import { expect, test } from "vitest";
import { render, screen } from "@testing-library/react";
import { SparkFeatures } from "../../src/components/sparks/SparkFeatures";
import { Capability } from "../../src/contracts/capabilities";
import type { Spark } from "../../src/api/sparks";

const spark: Spark = {
  id: "node",
  name: "Node",
  description: "",
  disabled: false,
  connected: true,
  game_address: "127.0.0.1",
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 4096,
  port_allocations: [],
  created_at: "2026-10-24T00:00:00Z",
};

test("one localized row for every current protocol capability", () => {
  const ids = Object.values(Capability);
  render(
    <SparkFeatures
      spark={{
        ...spark,
        capabilities: ids.map((id) => ({
          id,
          state: "available",
          supported_version: Number(id.split(".v").pop()),
        })),
      }}
    />,
  );
  expect(screen.getAllByRole("listitem")).toHaveLength(ids.length);
  expect(screen.getByRole("heading").textContent).toBe(
    `Features (${ids.length}/${ids.length})`,
  );
  for (const id of ids) {
    expect(screen.getByTitle(id).textContent).not.toMatch(
      /sparkFeatures\.|\.v\d/,
    );
  }
});

test("only simulated Sparks disclose unsupported archive extraction", () => {
  const view = render(<SparkFeatures spark={{ ...spark, simulated: true }} />);
  const warning =
    /archive extraction and conflict resolution require a real Spark/i;
  expect(screen.queryByText(warning)).not.toBeNull();
  view.rerender(<SparkFeatures spark={spark} />);
  expect(screen.queryByText(warning)).toBeNull();
});

test("orders prerequisites before extensions and unknown capabilities last", () => {
  const ordered = [
    Capability.SelfUpdate,
    Capability.Diagnostics,
    Capability.Configure,
    Capability.SteamCMD,
    Capability.Reinstall,
    Capability.Lifecycle,
    Capability.RestartPolicy,
    Capability.Jobs,
    Capability.Console,
    Capability.Files,
    Capability.DiskQuota,
    Capability.Backups,
    Capability.RemoteBackups,
    Capability.Metrics,
    Capability.LogAlerts,
    Capability.CrashRecords,
    Capability.GameIntegration,
    Capability.Prune,
    "future.a.v1",
    "future.b.v1",
  ];
  const capabilities = [...ordered].reverse().map((id) => ({
    id,
    state: "unknown" as const,
  }));
  render(<SparkFeatures spark={{ ...spark, capabilities }} />);
  expect(screen.getAllByRole("listitem").map((row) => row.title)).toEqual(
    ordered,
  );
});

test("only negotiated versions count; old versions get one upgrade indicator", () => {
  const report: Spark = {
    ...spark,
    capabilities: [
      { id: Capability.Files, state: "available", supported_version: 2 },
      {
        id: Capability.Configure,
        state: "outdated",
        supported_version: 2,
        latest_version: 3,
      },
      {
        id: Capability.DiskQuota,
        state: "unavailable",
        latest_version: 1,
      },
    ],
  };
  const view = render(<SparkFeatures spark={report} />);
  expect(screen.getByTitle(Capability.Configure).textContent).toContain(
    "v2 → v3",
  );
  expect(screen.getByTitle(Capability.Files).textContent).toContain(
    "Available",
  );
  expect(screen.getByTitle(Capability.DiskQuota).textContent).toContain(
    "Unavailable",
  );
  expect(screen.getByRole("heading").textContent).toBe("Features (1/3)");
  view.rerender(
    <SparkFeatures
      spark={{
        ...report,
        capabilities: [
          {
            id: Capability.Configure,
            state: "available",
            supported_version: 3,
          },
        ],
      }}
    />,
  );
  expect(screen.getByTitle(Capability.Configure).textContent).toContain(
    "Available",
  );
  view.rerender(
    <SparkFeatures
      spark={{
        ...report,
        connected: false,
        capabilities: [
          { id: Capability.Configure, state: "unknown", latest_version: 3 },
        ],
      }}
    />,
  );
  expect(screen.getByTitle(Capability.Configure).textContent).toContain(
    "Unknown",
  );
});
