import { describe, expect, test, vi } from "vitest";
import { deleteRole, deleteUser, saveAccessGrants } from "../../src/api/access";
import {
  deleteSchedule,
  previewSchedule,
  retryExecution,
  runSchedule,
  saveSchedule,
  setScheduleEnabled,
  type ScheduleInput,
} from "../../src/api/activity";
import {
  beginBackupImport,
  cancelBackupImport,
  publishBackupImport,
} from "../../src/api/backupImports";
import { deleteEmber } from "../../src/api/embers";
import { deleteServer, syncServerConfiguration } from "../../src/api/servers";
import { deleteSpark, updateSparkClient } from "../../src/api/sparks";
import { changeJob } from "../../src/api/jobs";
import { beginTransfer } from "../../src/api/transfers";
import { JobAction, ScheduleAction } from "../../src/contracts/domains";

const access = "/api/v1/servers/game/access";
const grant = {
  id: 4,
  role_id: 2,
  role_name: "Builders",
  user_id: null,
  username: "",
  access_role_id: 5,
  access_role: "Operator",
};
const nightly = { id: "nightly", revision: 19 };
const once = { id: "once", revision: 3 };
const receipt = {
  id: "run-1",
  schedule_id: "nightly",
  trigger: "manual",
  state: "running",
};

function respond(response: Response) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url) =>
    url === access ? Response.json({ grants: [grant] }) : response,
  );
}

function loginPage(status: number) {
  return new Response("<html>Sign in</html>", {
    status,
    headers: { "Content-Type": "text/html" },
  });
}

describe.each([
  { name: "user", remove: () => deleteUser(1) },
  { name: "role", remove: () => deleteRole(2) },
  {
    name: "grant",
    remove: () => saveAccessGrants(access, [], [grant]),
    expectedError: /review the current grants/i,
  },
  { name: "schedule", remove: () => deleteSchedule(nightly) },
  { name: "backup import", remove: () => cancelBackupImport("token") },
  { name: "Ember", remove: () => deleteEmber("game") },
  { name: "server", remove: () => deleteServer("game") },
  { name: "Spark", remove: () => deleteSpark("node") },
])("deleting a $name", ({ remove, expectedError }) => {
  test("accepts HTTP 204", async () => {
    respond(new Response(null, { status: 204 }));
    await expect(remove()).resolves.toBeUndefined();
  });

  test("rejects an HTTP 200 login page", async () => {
    respond(loginPage(200));
    await expect(remove()).rejects.toThrow(
      expectedError ?? "Expected HTTP 204",
    );
  });
});

test("a JSON acknowledgement with HTTP 202 does not confirm deletion", async () => {
  respond(Response.json({ accepted: true }, { status: 202 }));
  await expect(deleteUser(1)).rejects.toThrow("Expected HTTP 204");
});

test("only writes to an existing schedule send its quoted revision", async () => {
  const input: ScheduleInput = {
    name: "Nightly",
    server_id: "game",
    action: ScheduleAction.Restart,
    command: "",
    cron_expression: "0 3 * * *",
    time_zone: "UTC",
    only_when_running: false,
    enabled: true,
  };
  const created = { ...input, ...nightly };
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json({ next_runs: [1, 2, 3] }))
    .mockResolvedValueOnce(Response.json(created, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ ...created, revision: 20 }))
    .mockResolvedValueOnce(Response.json({ ...created, revision: 21 }))
    .mockResolvedValueOnce(Response.json(receipt, { status: 202 }))
    .mockResolvedValueOnce(
      Response.json(
        { ...receipt, id: "run-2", retry_of: receipt.id },
        { status: 202 },
      ),
    )
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  await previewSchedule(
    input.cron_expression,
    "UTC",
    new AbortController().signal,
  );
  const first = await saveSchedule(input);
  const edited = await saveSchedule({ ...input, name: "Evening" }, first);
  const paused = await setScheduleEnabled(edited, false);
  await runSchedule(paused);
  await retryExecution(receipt.id);
  await deleteSchedule(paused);
  expect(
    fetch.mock.calls.map(([url, init]) => [
      url,
      init?.method,
      new Headers(init?.headers).get("If-Match"),
    ]),
  ).toEqual([
    ["/api/v1/schedules/preview", "POST", null],
    ["/api/v1/schedules", "POST", null],
    ["/api/v1/schedules/nightly", "PUT", '"19"'],
    ["/api/v1/schedules/nightly", "PATCH", '"20"'],
    ["/api/v1/schedules/nightly/run", "POST", '"21"'],
    ["/api/v1/schedules/executions/run-1/retry", "POST", null],
    ["/api/v1/schedules/nightly", "DELETE", '"21"'],
  ]);
});

test("enabling a one-off schedule accepts its already-disabled state after dispatch", async () => {
  respond(Response.json({ ...once, revision: 4, enabled: false }));
  await expect(setScheduleEnabled(once, true)).resolves.toMatchObject({
    id: "once",
    enabled: false,
  });
});

test("toggling a schedule rejects a receipt for another schedule", async () => {
  respond(Response.json({ id: "other", revision: 4, enabled: true }));
  await expect(setScheduleEnabled(once, true)).rejects.toThrow(
    "Unexpected activity response",
  );
});

test("running a schedule accepts an HTTP 202 receipt for that schedule", async () => {
  respond(Response.json(receipt, { status: 202 }));
  await expect(runSchedule(nightly)).resolves.toBeUndefined();
});

test.each([
  ["login page", () => loginPage(200)],
  ["JSON receipt", () => Response.json(receipt)],
] as const)(
  "running a schedule rejects an HTTP 200 %s",
  async (_, response) => {
    respond(response());
    await expect(runSchedule(nightly)).rejects.toThrow("Expected HTTP 202");
  },
);

test("running a schedule rejects an HTTP 202 login page", async () => {
  respond(loginPage(202));
  await expect(runSchedule(nightly)).rejects.toThrow("Expected JSON");
});

test.each([
  ["null", null],
  ["missing identity", {}],
  ["blank run ID", { ...receipt, id: " " }],
  ["wrong schedule", { ...receipt, schedule_id: "weekly" }],
  ["unknown state", { ...receipt, state: "invalid" }],
] as const)("running a schedule rejects a 202 receipt: %s", async (_, body) => {
  respond(Response.json(body, { status: 202 }));
  await expect(runSchedule(nightly)).rejects.toThrow(
    "Unexpected activity response",
  );
});

test.each([
  ["delete", () => deleteUser(1)],
  ["run", () => runSchedule(nightly)],
] as const)("%s preserves the backend failure", async (_, mutate) => {
  respond(
    Response.json(
      { error: "resource unavailable", code: "unavailable" },
      { status: 409 },
    ),
  );
  await expect(mutate()).rejects.toMatchObject({
    name: "APIError",
    status: 409,
    code: "unavailable",
    message: "Resource unavailable.",
  });
});

test("a job action cannot be confirmed by a receipt for another job", async () => {
  respond(Response.json({ id: "other" }, { status: 202 }));
  await expect(changeJob("mine", JobAction.Cancel)).rejects.toThrow(
    "Unexpected server job response",
  );
});

test("a transfer receipt must identify the requested destination", async () => {
  respond(
    Response.json(
      {
        id: "job",
        type: "transfer",
        source_server_id: "game",
        target_spark_id: "other",
      },
      { status: 202 },
    ),
  );
  await expect(beginTransfer("game", "target", [])).rejects.toThrow(
    "Unexpected server job response",
  );
});

test.each([
  { server_id: "other", revision: "new" },
  { server_id: "game", revision: "" },
])(
  "configuration sync rejects an unrelated or empty revision: %j",
  async (body) => {
    respond(Response.json(body));
    await expect(
      syncServerConfiguration("game", new AbortController().signal),
    ).rejects.toThrow("Unexpected server response");
  },
);

test("Spark updates require acknowledgement of the requested version", async () => {
  respond(Response.json({ version: "1.0" }, { status: 202 }));
  await expect(updateSparkClient("node", "2.0")).rejects.toThrow(
    "Unexpected Spark details response",
  );
});

test("backup imports cannot proceed without a staging token or published name", async () => {
  respond(Response.json({ token: "" }, { status: 201 }));
  await expect(
    beginBackupImport(
      new File([], "backup.tar"),
      "game",
      new AbortController().signal,
      false,
    ),
  ).rejects.toThrow();
  respond(Response.json({ name: "" }, { status: 201 }));
  await expect(publishBackupImport("game", "staged")).rejects.toThrow();
});
