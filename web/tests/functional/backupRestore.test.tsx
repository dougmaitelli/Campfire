import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import * as backups from "../../src/api/backups";
import * as logAlerts from "../../src/api/logAlerts";
import * as runtime from "../../src/api/runtime";
import * as servers from "../../src/api/servers";
import {
  BackupMode,
  BackupState,
  BackupStorage,
  OperationState,
  RuntimeState,
  ServerAction,
} from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";
import { runtimeStatus } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));
vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));

const running = runtimeStatus({
  server_id: "game",
  state: RuntimeState.Running,
});

async function openBackups(status = running, canOperate = true) {
  vi.useFakeTimers();
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
  vi.spyOn(servers, "getServer").mockResolvedValue({
    id: "game",
    name: "Survival",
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
      ...(canOperate ? [Permission.ServerOperate] : []),
      Permission.ServerBackupsRead,
      Permission.ServerBackupsCreate,
      Permission.ServerBackupsDownload,
      Permission.ServerBackupsRestore,
    ],
    spark_name: "Node",
    ember_name: "Game",
    game_address: "",
    status: status.state,
    created_at: "2026-10-25",
  });
  vi.spyOn(logAlerts, "listLogAlerts").mockResolvedValue([]);
  vi.spyOn(backups, "listBackups").mockResolvedValue({
    entries: [
      {
        id: "archive",
        name: "snapshot.tar.gz",
        display_name: "Saved world",
        pinned: false,
        portable: true,
        mode: BackupMode.Full,
        size: 123,
        modified_at: "2026-11-17T12:00:00Z",
        local: true,
        remote: false,
        state: BackupState.Available,
      },
    ],
    policy: {
      storage: BackupStorage.Local,
      local_keep_last: 0,
      local_max_age_days: 0,
      remote_keep_last: 0,
      remote_max_age_days: 0,
    },
    s3_available: false,
  });
  vi.spyOn(runtime, "serverStatus").mockResolvedValue(status);
  vi.spyOn(runtime, "listServerStatuses").mockResolvedValue([status]);
  render(<ServerOperationsPage serverID="game" tab="backups" />);
  await act(() => vi.advanceTimersByTimeAsync(0));
}

async function openRestore({ canOperate = true } = {}) {
  await openBackups(running, canOperate);
  fireEvent.click(screen.getByRole("button", { name: "Restore" }));
}

afterEach(() => {
  vi.useRealTimers();
});

async function confirmRestore() {
  fireEvent.click(
    screen.getByRole("button", { name: "Stop, restore and restart" }),
  );
  await act(() => vi.advanceTimersByTimeAsync(1000));
}

test.each([
  [RuntimeState.Running, false, false, false],
  [RuntimeState.Starting, false, false, false],
  [RuntimeState.Restarting, false, false, false],
  [RuntimeState.Running, true, true, true],
  [RuntimeState.Stopped, false, true, true],
  [RuntimeState.NotInstalled, false, false, true],
] as const)(
  "backup actions for %s (ready: %s) preserve archive downloads",
  async (state, ready, canCreate, canRestore) => {
    await openBackups({ ...running, state, ready });
    const enabled = (name: string) =>
      !screen.getByRole<HTMLButtonElement>("button", { name }).disabled;
    expect(enabled("Create backup")).toBe(canCreate);
    expect(enabled("Restore")).toBe(canRestore);
    expect(
      screen
        .getByRole("link", { name: "Download Saved world" })
        .getAttribute("href"),
    ).toBe("/api/v1/servers/game/backups/snapshot.tar.gz");
  },
);

test("an incomplete permission response cannot authorize stopping a running server", async () => {
  await openRestore({ canOperate: false });
  const dialog = within(screen.getByRole("dialog"));
  expect(
    dialog.getByText(
      /You do not have permission to stop or restart this server/,
    ),
  ).toBeTruthy();
  expect(
    dialog.getByRole<HTMLButtonElement>("button", { name: "Restore" }).disabled,
  ).toBe(true);
  expect(dialog.queryByRole("checkbox")).toBeNull();
});

test.each([
  { ...running, busy: true },
  { ...running, ready: false },
  { ...running, state: RuntimeState.Restarting, ready: false },
])(
  "restore preflight rejects $state (busy: $busy, ready: $ready) before stopping",
  async (status) => {
    await openRestore();
    vi.spyOn(runtime, "serverAction");
    vi.mocked(runtime.serverStatus).mockResolvedValueOnce(status);
    await confirmRestore();
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.getByRole("alert").textContent).toContain(
      "Wait until the server is ready or stopped",
    );
    fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(runtime.serverAction).not.toHaveBeenCalled();
  },
);

for (const { phase, actions, failed, unconfirmed } of [
  {
    phase: ServerAction.Stop,
    actions: ["stop"],
    failed:
      "Could not stop the server before restoring. The restore did not start. Disk unavailable.",
    unconfirmed:
      "Could not confirm whether the server stopped. The restore did not start.",
  },
  {
    phase: ServerAction.Restore,
    actions: ["stop", "restore"],
    failed: "Backup restoration failed. Disk unavailable.",
    unconfirmed:
      "Could not confirm whether the backup was restored. The server will not restart automatically.",
  },
  {
    phase: ServerAction.Start,
    actions: ["stop", "restore", "start"],
    failed:
      "Backup restored, but restarting failed. Disk unavailable. Start the server manually after resolving the error.",
    unconfirmed:
      "Backup restored, but the server restart could not be confirmed.",
  },
]) {
  test.each(["failed", "unconfirmed"])(
    `restore stops at ${phase} and shows a dismissible explanation when the step is %s`,
    async (outcome) => {
      await openRestore();
      const lost = outcome === "unconfirmed";
      const state =
        phase === ServerAction.Stop
          ? RuntimeState.Running
          : RuntimeState.Stopped;
      const result = runtimeStatus({
        server_id: "game",
        operation: phase,
        operation_id: phase,
        state,
        busy: lost,
        operation_state: lost ? OperationState.Running : OperationState.Failed,
        ...(!lost && { error: "Disk unavailable." }),
      });
      vi.spyOn(runtime, "serverAction").mockImplementation(
        async (_id, { action }) =>
          action === phase
            ? result
            : runtimeStatus({
                server_id: "game",
                operation: action,
                operation_id: action,
                operation_state: OperationState.Succeeded,
              }),
      );
      if (lost) {
        vi.mocked(runtime.serverStatus)
          .mockResolvedValueOnce(running) // preflight
          .mockRejectedValueOnce(
            new DOMException("Lost status", "TimeoutError"),
          );
      }
      vi.mocked(runtime.listServerStatuses).mockResolvedValue([result]);
      await confirmRestore();
      expect(screen.queryByRole("dialog")).toBeNull();
      const alert = screen.getByRole("alert");
      expect(alert.textContent).toBe(
        lost
          ? `${unconfirmed} Check the server state before retrying.`
          : failed,
      );
      if (!lost)
        expect(
          screen.getByText(
            state === RuntimeState.Running ? "Running" : "Stopped",
          ),
        ).toBeTruthy();
      fireEvent.click(
        within(alert).getByRole("button", {
          name: "Dismiss operation message",
        }),
      );
      expect(screen.queryByRole("alert")).toBeNull();
      // A subsequent fleet poll must not resurrect the generic step failure.
      await act(() => vi.advanceTimersByTimeAsync(3000));
      expect(screen.queryByRole("alert")).toBeNull();
      expect(
        vi
          .mocked(runtime.serverAction)
          .mock.calls.map(([, request]) => request.action),
      ).toEqual(actions);
    },
  );
}
