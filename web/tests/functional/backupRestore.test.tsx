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
  WorkPhase,
} from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";
import { runtimeStatus, serverFixture } from "../fixtures";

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
  vi.spyOn(servers, "getServer").mockResolvedValue(
    serverFixture({
      id: "game",
      permissions: [
        Permission.ServerView,
        ...(canOperate ? [Permission.ServerOperate] : []),
        Permission.ServerBackupsRead,
        Permission.ServerBackupsCreate,
        Permission.ServerBackupsDownload,
        Permission.ServerBackupsRestore,
      ],
      status: status.state,
    }),
  );
  vi.spyOn(logAlerts, "listLogAlerts").mockResolvedValue([]);
  const listing: backups.BackupListing = {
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
  };
  vi.spyOn(backups, "listBackups").mockResolvedValue(listing);
  vi.spyOn(runtime, "serverStatus").mockResolvedValue(status);
  vi.spyOn(runtime, "listServerStatuses").mockResolvedValue([status]);
  const { unmount } = render(
    <ServerOperationsPage serverID="game" tab="backups" />,
  );
  await act(() => vi.advanceTimersByTimeAsync(0));
  return { listing, unmount };
}

async function openRestore({ canOperate = true } = {}) {
  const view = await openBackups(running, canOperate);
  fireEvent.click(screen.getByRole("button", { name: "Restore" }));
  return view;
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

function step(action: ServerAction, busy: boolean) {
  return runtimeStatus({
    server_id: "game",
    operation: action,
    operation_id: action,
    state:
      action === ServerAction.Start
        ? RuntimeState.Running
        : RuntimeState.Stopped,
    busy,
    operation_state: busy ? OperationState.Running : OperationState.Succeeded,
  });
}

test("only the restore workflow polls until restart completes", async () => {
  await openRestore();
  vi.spyOn(runtime, "serverAction").mockImplementation(
    async (_id, { action }) => step(action, true),
  );
  const reads = vi.mocked(runtime.serverStatus).mockClear();
  const listings = vi.mocked(backups.listBackups).mockClear();
  reads.mockResolvedValueOnce(running); // preflight
  for (const action of [
    ServerAction.Stop,
    ServerAction.Restore,
    ServerAction.Start,
  ]) {
    reads
      .mockResolvedValueOnce(step(action, true))
      .mockResolvedValueOnce(step(action, false));
  }

  await confirmRestore();
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(reads).toHaveBeenCalledTimes(3); // preflight and two stop observations
  await act(() => vi.advanceTimersByTimeAsync(3000));
  expect(reads).toHaveBeenCalledTimes(6); // preflight and five workflow observations
  expect(listings).not.toHaveBeenCalled();
  expect(
    within(screen.getByRole("dialog")).getByText("Starting server…"),
  ).toBeTruthy();

  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(reads).toHaveBeenCalledTimes(8); // restart confirmation and immediate tab refresh
  expect(listings).toHaveBeenCalledTimes(1);
  await act(() => vi.advanceTimersByTimeAsync(2000));
  expect(reads).toHaveBeenCalledTimes(9);
  expect(listings).toHaveBeenCalledTimes(2);
});

test.each(["success", "failure"])(
  "restore cancels the tab read before preflight and ignores its late %s",
  async (outcome) => {
    const { listing } = await openRestore();
    const stale = Promise.withResolvers<runtime.RuntimeStatus>();
    const staleList = Promise.withResolvers<backups.BackupListing>();
    const reads = vi
      .mocked(runtime.serverStatus)
      .mockReturnValueOnce(stale.promise);
    const listings = vi
      .mocked(backups.listBackups)
      .mockReturnValueOnce(staleList.promise);
    await act(() => vi.advanceTimersByTimeAsync(2000));
    const statusSignal = reads.mock.lastCall![1];
    const listSignal = listings.mock.lastCall![1];
    const restoring = {
      ...step(ServerAction.Restore, true),
      work_progress: {
        phase: WorkPhase.Restoring,
        input_bytes: 42,
        output_bytes: 0,
        entries: 1,
        updated_at: "2026-11-17T12:00:00Z",
      },
    };
    vi.spyOn(runtime, "serverAction")
      .mockResolvedValueOnce(step(ServerAction.Stop, false))
      .mockResolvedValueOnce(step(ServerAction.Restore, true));
    let cancelledBeforePreflight = false;
    reads
      .mockImplementationOnce(async () => {
        cancelledBeforePreflight = statusSignal.aborted && listSignal.aborted;
        return running;
      })
      .mockResolvedValueOnce(restoring);
    await confirmRestore();
    expect(cancelledBeforePreflight).toBe(true);
    await act(async () => {
      stale.resolve(running);
      if (outcome === "success") staleList.resolve({ ...listing, entries: [] });
      else staleList.reject(new Error("Stale listing failure"));
    });
    expect(screen.getByText("Saved world")).toBeTruthy();
    expect(screen.queryByText("Stale listing failure")).toBeNull();
    expect(
      within(screen.getByRole("dialog")).getByRole("group", {
        name: "Preparing restored game data",
      }),
    ).toBeTruthy();
  },
);

test("a replaced restore stops before restart and refreshes remote downloads even when Spark is offline", async () => {
  const { listing } = await openRestore();
  vi.spyOn(runtime, "serverAction")
    .mockResolvedValueOnce(step(ServerAction.Stop, false))
    .mockResolvedValueOnce(step(ServerAction.Restore, true));
  vi.mocked(runtime.serverStatus)
    .mockResolvedValueOnce(running)
    .mockResolvedValueOnce({
      ...step(ServerAction.Restore, false),
      operation_id: "replacement",
    })
    .mockRejectedValueOnce(new Error("Offline"));
  vi.mocked(backups.listBackups).mockResolvedValueOnce({
    ...listing,
    entries: listing.entries.map((entry) => ({
      ...entry,
      local: false,
      remote: true,
    })),
    s3_available: true,
  });
  await confirmRestore();
  expect(runtime.serverAction).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("alert").textContent).toContain(
    "Another operation replaced this request",
  );
  expect(screen.getByText(/Spark is unavailable/)).toBeTruthy();
  expect(
    screen
      .getByRole("link", { name: "Download Saved world" })
      .getAttribute("href"),
  ).toBe("/api/v1/servers/game/backups/snapshot.tar.gz");
});

test("unmount cancels the workflow read without restarting tab polling or acting on a late result", async () => {
  const { unmount } = await openRestore();
  vi.spyOn(runtime, "serverAction").mockResolvedValueOnce(
    step(ServerAction.Stop, true),
  );
  const stop = Promise.withResolvers<runtime.RuntimeStatus>();
  const reads = vi
    .mocked(runtime.serverStatus)
    .mockResolvedValueOnce(running)
    .mockReturnValueOnce(stop.promise);
  await confirmRestore();
  const signal = reads.mock.lastCall![1];
  unmount();
  expect(signal.aborted).toBe(true);
  stop.resolve(step(ServerAction.Stop, false));
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(runtime.serverAction).toHaveBeenCalledTimes(1);
  expect(reads).toHaveBeenCalledTimes(3);
  expect(backups.listBackups).toHaveBeenCalledTimes(1);
});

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
    expect(backups.listBackups).toHaveBeenCalledTimes(2);
    expect(runtime.serverStatus).toHaveBeenCalledTimes(3);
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
      expect(backups.listBackups).toHaveBeenCalledTimes(2);
      expect(runtime.serverStatus).toHaveBeenCalledTimes(lost ? 4 : 3);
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
      expect(backups.listBackups).toHaveBeenCalledTimes(3);
      expect(screen.queryByRole("alert")).toBeNull();
      expect(
        vi
          .mocked(runtime.serverAction)
          .mock.calls.map(([, request]) => request.action),
      ).toEqual(actions);
    },
  );
}
