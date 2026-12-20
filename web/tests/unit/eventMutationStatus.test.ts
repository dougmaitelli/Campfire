import { describe, expect, test, vi } from "vitest";
import { retryExecution } from "../../src/api/activity";
import {
  syncInitialBackupSchedule,
  type InitialBackupAttempt,
} from "../../src/api/initialBackupSchedule";
import { ScheduleAction } from "../../src/contracts/domains";
import { deleteSnippet } from "../../src/api/consoleLibrary";
import { dismissLogAlert } from "../../src/api/logAlerts";
import {
  markAllNotificationsRead,
  markNotificationRead,
} from "../../src/api/notifications";
import { retryActivityNotification } from "../../src/api/serverActivity";
import {
  removeDiscord,
  retryIntegrationCard,
  testDiscord,
} from "../../src/api/integrations";
import {
  deleteStatusPage,
  retryStatusPageCard,
} from "../../src/api/statusPages";

describe.each([
  ["remove Discord", removeDiscord],
  ["send test message", () => testDiscord("channel")],
  ["retry integration card", () => retryIntegrationCard("server", "binding")],
  ["retry status page card", () => retryStatusPageCard("page")],
  ["delete status page", () => deleteStatusPage("page")],
  ["dismiss alert", () => dismissLogAlert("server", "alert")],
  ["mark read", () => markNotificationRead(1, true)],
  ["mark all read", () => markAllNotificationsRead(2)],
  [
    "retry notification",
    () => retryActivityNotification("server", "notification:1"),
  ],
] as const)("%s", (_name, action) => {
  test("requires 204 and propagates the backend error", async () => {
    vi.spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(
        Response.json({ error: "Channel unavailable." }, { status: 400 }),
      );
    await expect(action()).resolves.toBeUndefined();
    await expect(action()).rejects.toMatchObject({
      name: "APIError",
      status: 400,
      message: "Channel unavailable.",
    });
  });

  test.each([
    ["a login page", () => new Response("<html>Sign in</html>")],
    ["an accepted receipt", () => Response.json({}, { status: 202 })],
  ] as const)("does not accept %s as completion", async (_, response) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(response());
    await expect(action()).rejects.toThrow("Expected HTTP 204");
  });
});

test("deleting a console snippet expects 200 JSON, not a login page or a pending deletion", async () => {
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(new Response("<html>Sign in</html>"))
    .mockResolvedValueOnce(Response.json({}, { status: 202 }));
  await expect(deleteSnippet("server", 1)).resolves.toBeUndefined();
  await expect(deleteSnippet("server", 1)).rejects.toThrow("Expected JSON");
  await expect(deleteSnippet("server", 1)).rejects.toThrow("Expected HTTP 200");
});

test("an operation retry requires a 202 receipt tied to the original attempt", async () => {
  const receipt = {
    id: "new",
    trigger: "manual",
    retry_of: "old",
    state: "running",
  };
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json(receipt))
    .mockResolvedValueOnce(
      Response.json({ ...receipt, retry_of: "other" }, { status: 202 }),
    )
    .mockResolvedValueOnce(Response.json(receipt, { status: 202 }));
  await expect(retryExecution("old")).rejects.toThrow("Expected HTTP 202");
  await expect(retryExecution("old")).rejects.toThrow(
    "Unexpected activity response",
  );
  await expect(retryExecution("old")).resolves.toEqual(receipt);
});

test.each([
  {},
  { id: "foreign", server_id: "other", revision: 1 },
  { id: "unversioned", server_id: "game" },
])(
  "the wizard does not enable an unconfirmed initial backup schedule (%j)",
  async (reply) => {
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(Response.json(reply, { status: 201 }));
    const attempt: InitialBackupAttempt = {};
    await expect(
      syncInitialBackupSchedule(attempt, {
        server_id: "game",
        name: "Nightly backup",
        action: ScheduleAction.Backup,
        command: "",
        cron_expression: "0 2 * * *",
        time_zone: "UTC",
        enabled: true,
        only_when_running: false,
      }),
    ).rejects.toThrow("Unexpected activity response");
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(attempt.schedule).toBeUndefined();
    expect(attempt.draft?.enabled).toBe(false);
  },
);
