import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import * as logAlerts from "../../src/api/logAlerts";
import * as runtime from "../../src/api/runtime";
import * as servers from "../../src/api/servers";
import { RuntimeState } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";
import { runtimeStatus, serverFixture } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));
vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));
vi.mock("../../src/components/servers/ServerActivity", () => ({
  ServerActivity: () => null,
}));

afterEach(() => {
  vi.useRealTimers();
});

async function openServer(
  status: runtime.RuntimeStatus,
  permissions: Permission[],
) {
  vi.useFakeTimers();
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
  const server = serverFixture({
    id: status.server_id,
    status: status.state,
    permissions: [Permission.ServerView, ...permissions],
  });
  const metadata = vi.spyOn(servers, "getServer").mockResolvedValue(server);
  const statuses = vi
    .spyOn(runtime, "listServerStatuses")
    .mockResolvedValue([status]);
  const action = vi.spyOn(runtime, "serverAction").mockResolvedValue(status);
  vi.spyOn(logAlerts, "listLogAlerts").mockResolvedValue([]);
  render(<ServerOperationsPage serverID={server.id} tab="activity" />);
  await act(() => vi.advanceTimersByTimeAsync(0));
  return { server, metadata, statuses, action };
}

function selectMenuAction(name: string) {
  const menu = screen.getByRole("menu", { hidden: true });
  Object.assign(menu, { hidePopover: vi.fn() });
  fireEvent.click(within(menu).getByRole("menuitem", { name, hidden: true }));
  return within(screen.getByRole("dialog"));
}

test("Kill loses eligibility when operate permission is revoked on a running server", async () => {
  const { server, metadata, action } = await openServer(
    runtimeStatus({ state: RuntimeState.Running }),
    [Permission.ServerOperate],
  );
  const dialog = selectMenuAction("Kill");
  dialog.getByText(/Unsaved game data may be lost/);
  const kill = dialog.getByRole<HTMLButtonElement>("button", {
    name: "Kill server",
  });
  expect(kill.classList.contains("button-danger")).toBe(true);
  expect(kill.disabled).toBe(false);
  metadata.mockResolvedValue({
    ...server,
    permissions: [Permission.ServerView],
  });
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(kill.disabled).toBe(true);
  fireEvent.click(kill);
  expect(action).not.toHaveBeenCalled();
});

test.each([
  {
    name: "Update game files",
    available: { game_update_available: true },
    blocked: { steamcmd: false },
    description: /use SteamCMD/,
    request: "update",
  },
  {
    name: "Update runtime image",
    available: { runtime_update_available: true },
    blocked: { file_system_busy: true },
    description: /Game files will not be reinstalled/,
    request: "update_runtime",
  },
])(
  "$name rechecks its own eligibility from the updates panel",
  async ({ name, available, blocked, description, request }) => {
    const status = runtimeStatus({
      state: RuntimeState.Running,
      steamcmd: true,
      can_update_runtime: true,
      ...available,
    });
    const { statuses, action } = await openServer(status, [
      Permission.ServerReinstall,
    ]);
    fireEvent.click(screen.getByRole("button", { name }));
    const dialog = within(screen.getByRole("dialog"));
    dialog.getByText(description);
    expect(dialog.queryByRole("radio")).toBeNull();
    const confirm = dialog.getByRole<HTMLButtonElement>("button", { name });
    expect(confirm.disabled).toBe(false);
    statuses.mockResolvedValue([{ ...status, ...blocked }]);
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(confirm.disabled).toBe(true);
    fireEvent.click(confirm);
    expect(action).not.toHaveBeenCalled();
    statuses.mockResolvedValue([status]);
    await act(() => vi.advanceTimersByTimeAsync(3000));
    await act(async () => {
      fireEvent.click(confirm);
    });
    expect(action.mock.calls).toEqual([
      [status.server_id, { action: request }],
    ]);
  },
);

test("runtime confirmation follows deployed image and restart warnings", async () => {
  const status = runtimeStatus({ can_update_runtime: true });
  const { server, metadata, statuses } = await openServer(status, [
    Permission.ServerReinstall,
  ]);
  const dialog = selectMenuAction("Update runtime image");
  dialog.getByText(server.image);
  dialog.getByText(/server will remain stopped/);
  metadata.mockResolvedValue({ ...server, deployment_sync_required: true });
  statuses.mockResolvedValue([
    { ...status, state: RuntimeState.Running, restart_required: true },
  ]);
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(dialog.queryByText(server.image)).toBeNull();
  dialog.getByText(/last deployed configuration/);
  dialog.getByText(/restart only if the image changes/);
  dialog.getByText(/also apply container settings/);
});

test("clean reinstall keeps its mode while running blocks confirmation", async () => {
  const status = runtimeStatus({ state: RuntimeState.Stopped });
  const { statuses, action } = await openServer(status, [
    Permission.ServerOperate,
    Permission.ServerReinstall,
  ]);
  const dialog = selectMenuAction("Reinstall");
  dialog.getByText(/run the installer configured on Spark/);
  expect(
    dialog.getByRole<HTMLInputElement>("radio", { name: /Keep existing files/ })
      .checked,
  ).toBe(true);
  fireEvent.click(dialog.getByRole("radio", { name: /Clean install/ }));
  const confirm = dialog.getByRole<HTMLButtonElement>("button", {
    name: "Delete game files and reinstall",
  });
  expect(confirm.classList.contains("button-danger")).toBe(true);
  statuses.mockResolvedValue([{ ...status, state: RuntimeState.Running }]);
  await act(() => vi.advanceTimersByTimeAsync(3000));
  expect(confirm.disabled).toBe(true);
  statuses.mockResolvedValue([status]);
  await act(() => vi.advanceTimersByTimeAsync(3000));
  await act(async () => {
    fireEvent.click(confirm);
  });
  expect(action.mock.calls).toEqual([
    [status.server_id, { action: "reinstall", mode: "clean" }],
  ]);
});
