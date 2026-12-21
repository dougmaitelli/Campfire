import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { readPersonalHistory } from "../../src/api/fleetHistory";
import { AuditOutcome } from "../../src/contracts/domains";
import { PersonalHistoryDrawer } from "../../src/drawers/PersonalHistoryDrawer";

vi.mock("../../src/api/fleetHistory", () => ({ readPersonalHistory: vi.fn() }));

const dialog = HTMLDialogElement.prototype;
const showModal = dialog.showModal;
const close = dialog.close;

afterEach(() => {
  cleanup();
  dialog.showModal = showModal;
  dialog.close = close;
});

test("personal history shows plugin attribution only on the associated target", async () => {
  dialog.showModal = function () {
    this.open = true;
  };
  dialog.close = function () {
    this.open = false;
  };
  const action = {
    action: "server.restart",
    outcome: AuditOutcome.Succeeded,
    created_at: 1,
  };
  vi.mocked(readPersonalHistory).mockResolvedValue({
    retention_days: 30,
    items: [
      {
        ...action,
        id: "plugin",
        target: "server:game",
        plugin_id: "maintenance",
        operation_id: "run-1",
      },
      { ...action, id: "manual", target: "server:other" },
    ],
  });
  render(<PersonalHistoryDrawer onClose={vi.fn()} />);
  const target = await screen.findByRole("cell", { name: /server:game/ });
  expect(within(target).getByText("Plugin: maintenance")).toBeTruthy();
  expect(within(target).getByText("Operation: run-1")).toBeTruthy();
  expect(screen.getByRole("cell", { name: "server:other" })).toBeTruthy();
});
