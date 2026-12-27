import { FileOperation } from "../../src/contracts/domains";
import { expect, test, vi } from "vitest";
import { manageFiles } from "../../src/api/files";
import {
  listServerStatuses,
  serverStatus,
  serverAction,
  ServerAction,
} from "../../src/api/runtime";
import {
  containerFresh,
  diskFresh,
  readMonitoring,
} from "../../src/api/monitoring";
import { pageFixture } from "../pageFixture";
import { listNotifications } from "../../src/api/notifications";
import { runtimeStatus } from "../fixtures";
import { readResourceHistory } from "../../src/api/resourceHistory";
import {
  readDiagnostics,
  readPersonalHistory,
} from "../../src/api/fleetHistory";
import { readThemeCatalog } from "../../src/themes/catalog";
import { defaultTheme } from "../../src/themes/builtins";

test.each(["backup", "health", "schedule", "alert", "recovery", "test"])(
  "notification responses retain the %s message kind",
  async (kind) => {
    const notification = {
      id: 1,
      target_type: "account",
      target_id: "1",
      kind,
      severity: "info",
      title: "Example",
      body: "Example message",
      created_at: 1,
      read_at: 0,
    };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json(pageFixture([notification])),
    );
    await expect(
      listNotifications({ signal: new AbortController().signal }),
    ).resolves.toEqual(pageFixture([notification]));
  },
);

test("monitoring rejects usage assigned to a different server", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json({
      sample_interval_seconds: 10,
      disk_fresh_for_seconds: 120,
      collected_at: 1,
      allocated: { cpu_limit: 0, memory_mb: 0, disk_mb: 0 },
      servers: [{ id: "game", usage: { server_id: "other" } }],
    }),
  );
  await expect(readMonitoring(new AbortController().signal)).rejects.toThrow();
});

test.each([
  { sampleWindow: 43, lastFresh: 23 },
  { sampleWindow: undefined, lastFresh: 10 },
])(
  "sample and disk freshness include elapsed time with sample window $sampleWindow",
  async ({ sampleWindow, lastFresh }) => {
    const usage = {
      server_id: "game",
      sampled_at: 1,
      sample_age_seconds: 20,
      container_error: "",
      disk_sampled_at: 1,
      disk_age_seconds: 100,
      disk_error: "",
    };
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      Response.json({
        sample_interval_seconds: 10,
        sample_fresh_for_seconds: sampleWindow,
        disk_fresh_for_seconds: 120,
        servers: [{ id: "game", usage }],
        sparks: [{ usage }],
      }),
    );
    const snapshot = await readMonitoring(new AbortController().signal);
    for (const item of [snapshot.servers[0], snapshot.sparks?.[0]]) {
      expect(containerFresh(item?.usage, lastFresh)).toBe(true);
      expect(containerFresh(item?.usage, lastFresh + 1)).toBe(false);
      expect(diskFresh(item?.usage, 20)).toBe(true);
      expect(diskFresh(item?.usage, 21)).toBe(false);
    }
  },
);

test.each([
  { sample_interval_seconds: 0 },
  { sample_fresh_for_seconds: 0 },
  { sample_fresh_for_seconds: 1.5 },
  { sample_fresh_for_seconds: null },
  { sample_fresh_for_seconds: Number.MAX_SAFE_INTEGER + 1 },
])("monitoring rejects invalid timing: %j", async (timing) => {
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
    Response.json({
      sample_interval_seconds: 10,
      disk_fresh_for_seconds: 120,
      servers: [],
      ...timing,
    }),
  );
  await expect(readMonitoring(new AbortController().signal)).rejects.toThrow(
    "Unexpected monitoring response",
  );
});

test.each(["file", "directory", "unsupported"])(
  "file responses accept the %s entry kind",
  async (kind) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        server_id: "server/one",
        path: "/",
        entries: [
          {
            name: "example",
            kind,
            size: 0,
            modified_at: "2026-01-01T00:00:00Z",
          },
        ],
      }),
    );
    await expect(
      manageFiles("server/one", { operation: FileOperation.List, path: "/" }),
    ).resolves.toMatchObject({ path: "/" });
  },
);

test.each([true, false])(
  "runtime responses accept filesystem busy state %s",
  async (fileSystemBusy) => {
    const status = {
      ...runtimeStatus({ server_id: "server" }),
      file_system_busy: fileSystemBusy,
    };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(status));
    await expect(
      serverStatus("server", new AbortController().signal),
    ).resolves.toEqual(status);
  },
);

test("single status must belong to the requested server", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json(runtimeStatus({ server_id: "other" })),
  );
  await expect(
    serverStatus("game", new AbortController().signal),
  ).rejects.toThrow("Unexpected runtime response");
});

test("bulk status uses the same nested resource contract", async () => {
  const resources = { cpu_limit: 1, memory_mb: 128, ports: [], disk_mb: 0 };
  const status = {
    ...runtimeStatus(),
    running_resources: resources,
    verified_disk_mb: 0,
  };
  const fetch = vi.spyOn(globalThis, "fetch");
  fetch.mockResolvedValueOnce(Response.json([status]));
  await expect(
    listServerStatuses(new AbortController().signal),
  ).resolves.toEqual([status]);
});

test.each([{}, { items: [] }, "game", null])(
  "rejects non-array inventory responses: %j",
  async (body) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(
      listServerStatuses(new AbortController().signal),
    ).rejects.toThrow("Expected a list");
  },
);

test("lifecycle actions require acceptance, not an arbitrary success status", async () => {
  const status = runtimeStatus();
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json(status))
    .mockResolvedValueOnce(Response.json(status, { status: 202 }));
  await expect(
    serverAction(status.server_id, { action: ServerAction.Start }),
  ).rejects.toThrow("Expected HTTP 202");
  await expect(
    serverAction(status.server_id, { action: ServerAction.Start }),
  ).resolves.toEqual(status);
});

test("history readers reject malformed collections before returning to graph and list consumers", async () => {
  const signal = new AbortController().signal;
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(
      Response.json({ from: 0, to: 300, interval_seconds: 300, samples: {} }),
    )
    .mockResolvedValueOnce(
      Response.json({ retention_days: 30, items: "no rows" }),
    );
  await expect(readResourceHistory("game", 24, signal)).rejects.toThrow(
    "Unexpected resource history",
  );
  await expect(readPersonalHistory(signal)).rejects.toThrow(
    "Could not read the snapshot",
  );
});

test("connected diagnostics require a live sample; offline diagnostics cannot include one", async () => {
  for (const probe of [
    { status: "connected" },
    { status: "offline", live: { clock_ms: 1 } },
  ]) {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      Response.json({ protocol: 1, version: "1", ...probe }),
    );
    await expect(
      readDiagnostics("node", new AbortController().signal),
    ).rejects.toThrow("Could not read the snapshot");
  }
});

test("installed themes require a display name", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
    Response.json([
      { version: 1, file: "local.json", base: defaultTheme, tokens: {} },
    ]),
  );
  await expect(readThemeCatalog(new AbortController().signal)).rejects.toThrow(
    "Invalid theme catalog",
  );
});

test("file search rejects a single backslash in a result path", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
    Response.json({
      server_id: "game",
      path: "/",
      entries: [{ kind: "file", name: "a\\b" }],
    }),
  );
  await expect(
    manageFiles("game", {
      operation: FileOperation.Search,
      path: "/",
      query: "a",
    }),
  ).rejects.toThrow("Unexpected file response");
});
