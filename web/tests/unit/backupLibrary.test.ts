import { expect, test, vi } from "vitest";
import {
  cancelBackupImport,
  prepareStoredBackup,
} from "../../src/api/backupImports";
import {
  listAllBackups,
  listBackups,
  updateBackup,
  deleteArchive,
  archiveURL,
} from "../../src/api/backups";

const archive = {
  id: "archive-one",
  name: "full-snapshot.tar.gz",
  display_name: "Uploaded world",
  pinned: false,
  portable: true,
  mode: "full",
  size: 123,
  modified_at: "2026-11-17T12:00:00Z",
  local: true,
  remote: false,
  state: "available",
  server_name: "",
  can_download: true,
  can_edit: true,
  can_delete: true,
  can_create_server: true,
};

test.each([undefined, null, "server-one"])(
  "backup identities do not depend on association %s",
  async (serverID) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json([
        { ...archive, server_id: serverID },
        { ...archive, id: "archive-two", server_id: serverID },
      ]),
    );
    const result = await listAllBackups(new AbortController().signal);
    expect(result.map((item) => item.id)).toEqual([
      "archive-one",
      "archive-two",
    ]);
    expect(result.map((item) => item.server_id)).toEqual([
      serverID ?? "",
      serverID ?? "",
    ]);
    expect(result.every((item) => item.can_create_server)).toBe(true);
  },
);

test("missing catalog permissions do not grant backup actions", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json([
      {
        ...archive,
        can_download: undefined,
        can_edit: undefined,
        can_delete: undefined,
        can_create_server: undefined,
      },
    ]),
  );
  const [stored] = await listAllBackups(new AbortController().signal);
  expect(stored).toMatchObject({
    can_download: false,
    can_edit: false,
    can_delete: false,
    can_create_server: false,
  });
});

test("current storage Spark is separate from an absent server association", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json([
      {
        ...archive,
        local_spark_id: "spark-one",
        local_spark_name: "Storage node",
      },
    ]),
  );
  const [stored] = await listAllBackups(new AbortController().signal);
  expect(stored).toMatchObject({
    server_id: "",
    local_spark_id: "spark-one",
    local_spark_name: "Storage node",
  });
});

test.each(["server-one", "other-server"])(
  "server backup listings require the requested server: %s",
  async (serverID) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        server_id: serverID,
        entries: [archive],
        policy: {
          storage: "local",
          local_keep_last: 0,
          local_max_age_days: 0,
          remote_keep_last: 0,
          remote_max_age_days: 0,
        },
        s3_available: false,
      }),
    );
    const result = listBackups("server-one", new AbortController().signal);
    if (serverID === "server-one") {
      await expect(result).resolves.toMatchObject({
        entries: [{ id: archive.id }],
      });
    } else {
      await expect(result).rejects.toThrow();
    }
  },
);

test.each([
  { variables: undefined, expected: {} },
  { variables: null, expected: {} },
  { variables: { WORLD: "moon" }, expected: { WORLD: "moon" } },
])(
  "portable preview normalizes variables: %j",
  async ({ variables, expected }) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        token: "token",
        configuration: { variables, ports: null },
      }),
    );
    const preview = await prepareStoredBackup(
      "archive",
      new AbortController().signal,
    );
    expect(preview.configuration.variables).toEqual(expected);
  },
);

test("portable preview rejects restored port assignments", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json({
      token: "token",
      configuration: { ports: [{ port: 25565 }] },
    }),
  );
  await expect(
    prepareStoredBackup("archive", new AbortController().signal),
  ).rejects.toThrow();
});

test.each([{}, { entries: [{ name: "world.tar.gz", size: 123 }] }])(
  "server backup listings reject file results %j",
  async (files) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({ server_id: "server-one", path: "/", ...files }),
    );
    await expect(
      listBackups("server-one", new AbortController().signal),
    ).rejects.toThrow();
  },
);

test("archive metadata and deletion use stable IDs, not missing server paths", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json(archive));
  await updateBackup(archive.id, { pinned: true });
  expect(fetch).toHaveBeenLastCalledWith(
    archiveURL(archive.id),
    expect.objectContaining({ method: "PATCH" }),
  );
  fetch.mockResolvedValue(
    Response.json({ state: "deleting" }, { status: 202 }),
  );
  await deleteArchive(archive.id);
  expect(fetch).toHaveBeenLastCalledWith(
    archiveURL(archive.id),
    expect.objectContaining({ method: "DELETE" }),
  );
});

test("cancelling an import surfaces the backend failure", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json(
      { error: "access denied", code: "forbidden" },
      { status: 403 },
    ),
  );
  await expect(cancelBackupImport("token")).rejects.toMatchObject({
    name: "APIError",
    message: "Access denied.",
    status: 403,
    code: "forbidden",
  });
});

test.each([
  [200, { state: "deleting" }],
  [202, { state: "available" }],
] as const)(
  "archive deletion rejects an unconfirmed receipt (%s, %j)",
  async (status, body) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json(body, { status }),
    );
    await expect(deleteArchive(archive.id)).rejects.toThrow();
  },
);
