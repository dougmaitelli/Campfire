import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import * as api from "../../src/api/sparks";
import { Capability } from "../../src/contracts/capabilities";
import { SparksPage } from "../../src/pages/SparksPage";

vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));

const spark: api.Spark = {
  id: "node",
  name: "Node",
  description: "",
  disabled: false,
  connected: true,
  agent_version: "1.0",
  latest_agent_version: "2.0",
  agent_update_available: true,
  remote_update_supported: true,
  capabilities: [{ id: Capability.SelfUpdate, state: "available" }],
  game_address: "127.0.0.1",
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 4096,
  port_allocations: [],
  created_at: "2026-10-24T00:00:00Z",
};

async function advance(ms = 2000) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
}

const updated = {
  ...spark,
  agent_version: "2.0",
  agent_update_available: false,
};

async function mount(initial = spark) {
  vi.useFakeTimers();
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
  const list = vi.spyOn(api, "listSparks").mockResolvedValue([initial]);
  const update = vi
    .spyOn(api, "updateSparkClient")
    .mockResolvedValue(undefined);
  const { unmount } = render(<SparksPage />);
  await advance(0);
  return { list, update, unmount };
}

async function startUpdate() {
  fireEvent.click(screen.getByRole("button", { name: "Update" }));
  fireEvent.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Update" }),
  );
  expect(screen.getByTitle("Updating…")).toBeTruthy();
  await advance(0);
}

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.useRealTimers();
});

test("an update shares one non-overlapping inventory request and unmount aborts it", async () => {
  const { list, unmount } = await mount();
  await startUpdate();
  const pending = Promise.withResolvers<api.Spark[]>();
  list.mockReturnValue(pending.promise);
  await advance(6000);
  expect(list).toHaveBeenCalledTimes(2);
  const signal = list.mock.lastCall![0];
  expect(signal.aborted).toBe(false);
  unmount();
  expect(signal.aborted).toBe(true);
  pending.resolve([spark]);
  await advance(0);
  expect(vi.getTimerCount()).toBe(0);
  await advance(122000);
  expect(list).toHaveBeenCalledTimes(2);
});

test("only a request started after acceptance can confirm the requested version", async () => {
  const { list, update } = await mount();
  const receipt = Promise.withResolvers<void>();
  const stale = Promise.withResolvers<api.Spark[]>();
  update.mockReturnValueOnce(receipt.promise);
  await startUpdate();
  list.mockReturnValueOnce(stale.promise);
  await advance();
  expect(list).toHaveBeenCalledTimes(2);
  await act(async () => receipt.resolve());
  await act(async () => stale.resolve([updated]));
  expect(screen.getByTitle("Updating…")).toBeTruthy();
  await advance();
  expect(screen.getByTitle("Updating…")).toBeTruthy();
  list.mockResolvedValue([updated]);
  await advance();
  expect(screen.queryByTitle("Updating…")).toBeNull();
  expect(screen.getByTitle("Connected - 2.0")).toBeTruthy();
});

test("an offline agent times out even when it reports the requested version", async () => {
  const { list } = await mount();
  await startUpdate();
  list.mockResolvedValue([{ ...updated, connected: false }]);
  await advance(119999);
  expect(screen.getByTitle("Updating…")).toBeTruthy();
  await advance(1);
  expect(screen.queryByTitle("Updating…")).toBeNull();
  expect(
    screen.getByText(/The update was accepted, but Spark has not reconnected/),
  ).toBeTruthy();
});

test("a failed inventory read at the deadline reports an unconfirmed update", async () => {
  const { list } = await mount();
  await startUpdate();
  list.mockRejectedValue(new Error("Network error"));
  await advance(120000);
  expect(
    screen.getByText(/Unable to confirm the updated Spark connection/),
  ).toBeTruthy();
  expect(screen.queryByTitle("Updating…")).toBeNull();
});

async function mountDetails() {
  window.history.replaceState(null, "", "#sparks/node");
  HTMLElement.prototype.hidePopover = vi.fn();
  vi.stubGlobal("fetch", async (url: string) => {
    if (url === "/api/v1/sparks/node") return Response.json(updated);
    throw new Error(`Unexpected request: ${url}`);
  });
  return mount(updated);
}

async function forceUpdate(receipt = Promise.resolve()) {
  const { list, update } = await mountDetails();
  update.mockReturnValueOnce(receipt);
  fireEvent.click(screen.getByRole("button", { name: "Actions" }));
  fireEvent.click(screen.getByText("Force update"));
  fireEvent.click(screen.getByRole("button", { name: "Force update" }));
  await advance(0);
  expect(update).toHaveBeenCalledWith("node", "2.0", true);
  return list;
}

test("a same-version reinstall completes on the first connected poll after acceptance, even before the next render", async () => {
  const receipt = Promise.withResolvers<void>();
  await forceUpdate(receipt.promise);
  const table = within(screen.getByRole("table"));
  expect(table.getByTitle("Updating…")).toBeTruthy();
  await act(async () => {
    receipt.resolve();
    await vi.advanceTimersByTimeAsync(2000);
  });
  expect(table.queryByTitle("Updating…")).toBeNull();
  expect(table.getByTitle("Connected - 2.0")).toBeTruthy();
});

test("a same-version reinstall ignores a pre-acceptance poll and a failed read", async () => {
  const receipt = Promise.withResolvers<void>();
  const list = await forceUpdate(receipt.promise);
  const table = within(screen.getByRole("table"));
  const stale = Promise.withResolvers<api.Spark[]>();
  list.mockReturnValueOnce(stale.promise);
  await advance();
  expect(list).toHaveBeenCalledTimes(2);
  await act(async () => receipt.resolve());
  await act(async () => stale.resolve([updated]));
  expect(table.getByTitle("Updating…")).toBeTruthy();
  list.mockRejectedValueOnce(new Error("Network error"));
  await advance();
  expect(screen.getByText("Network error")).toBeTruthy();
  expect(table.getByTitle("Updating…")).toBeTruthy();
  await advance();
  expect(screen.queryByText("Network error")).toBeNull();
  expect(table.getByTitle("Connected - 2.0")).toBeTruthy();
});

test("a same-version reinstall stays pending while the Spark is offline", async () => {
  const list = await forceUpdate();
  const table = within(screen.getByRole("table"));
  list.mockResolvedValueOnce([{ ...updated, connected: false }]);
  await advance();
  expect(table.getByTitle("Updating…")).toBeTruthy();
  await advance();
  expect(table.getByTitle("Connected - 2.0")).toBeTruthy();
});

test("an update accepted after unmount does not start a watcher", async () => {
  const { update, list, unmount } = await mount();
  const receipt = Promise.withResolvers<void>();
  update.mockReturnValueOnce(receipt.promise);
  await startUpdate();
  unmount();
  receipt.resolve();
  await advance(2000);
  expect(vi.getTimerCount()).toBe(0);
  await advance(122000);
  expect(list).toHaveBeenCalledTimes(1);
});

test("deletion refreshes immediately and an older inventory read cannot restore the removed Spark", async () => {
  const remove = vi.spyOn(api, "deleteSpark").mockResolvedValue(undefined);
  const { list } = await mountDetails();
  const stale = Promise.withResolvers<api.Spark[]>();
  list.mockReturnValueOnce(stale.promise).mockResolvedValue([]);
  await advance();
  const signal = list.mock.lastCall![0];
  fireEvent.click(screen.getByRole("button", { name: "Delete" }));
  const dialog = screen.getByRole("dialog", { name: "Delete Spark?" });
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
  await advance(0);
  expect(remove).toHaveBeenCalledWith("node");
  expect(signal.aborted).toBe(true);
  expect(list).toHaveBeenCalledTimes(3);
  await act(async () => stale.resolve([updated]));
  expect(screen.queryByText("Node")).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("a rejected update displays its error without waiting for reconnection", async () => {
  const { update } = await mount();
  update.mockRejectedValueOnce(new Error("Update refused"));
  await startUpdate();
  expect(screen.getByText("Update refused")).toBeTruthy();
  expect(screen.queryByTitle("Updating…")).toBeNull();
  await advance(122000);
  expect(screen.getByText("Update refused")).toBeTruthy();
});
