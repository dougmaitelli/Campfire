import { render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { BackupMode, ScheduleAction } from "../../src/contracts/domains";
import { ScheduleDetailsDrawer } from "../../src/drawers/ScheduleDetailsDrawer";

vi.mock("../../src/drawers/ResourceDetailsDrawer", () => ({
  ResourceDetailsDrawer: ({ children }: { children: React.ReactNode }) =>
    children,
}));
vi.mock("../../src/routing/useResourceLinks", () => ({
  useResourceLinks: () => ({ server: () => undefined, user: () => undefined }),
}));
vi.mock("../../src/components/schedules/ScheduleExecutionHistory", () => ({
  ScheduleExecutionHistory: () => null,
}));

test.each([
  { recurring: true, enabled: true, running: true, stop: true },
  { recurring: false, enabled: false, running: false, stop: false },
  { recurring: true, enabled: false, running: true, stop: false },
  { recurring: true, enabled: true, running: false, stop: false },
])(
  "backup details are read-only for %o",
  ({ recurring, enabled, running, stop }) => {
    render(
      <ScheduleDetailsDrawer
        schedule={{
          id: "backup",
          server_id: "survival",
          name: "Scheduled backup",
          action: ScheduleAction.Backup,
          backup_mode: BackupMode.Full,
          backup_stop_server: stop,
          cron_expression: recurring ? "0 3 * * *" : "",
          time_zone: "UTC",
          next_run_at: 1792765800,
          enabled,
          only_when_running: running,
          run_as_user_id: 1,
          username: "admin",
          created_at: 1792700000,
        }}
        servers={[]}
        onClose={vi.fn()}
        onSaved={vi.fn()}
      />,
    );
    for (const [role, name, checked] of [
      ["switch", "Enabled", enabled],
      ["checkbox", "Recurring", recurring],
      ["checkbox", "Only run when the server is running", running],
      ["checkbox", "Stop server during backup", stop],
    ] as const) {
      expect(screen.getByRole(role, { name, checked })).toHaveProperty(
        "disabled",
        true,
      );
    }
    expect(screen.queryByText("Run at") !== null).toBe(!recurring);
    expect(screen.queryByText("0 3 * * *") !== null).toBe(recurring);
  },
);
