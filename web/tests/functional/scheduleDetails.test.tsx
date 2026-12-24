import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Schedule, ScheduleInput } from "../../src/api/activity";
import {
  BackupMode,
  RuntimeState,
  ScheduleAction,
} from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ScheduleDetailsDrawer } from "../../src/drawers/ScheduleDetailsDrawer";
import { ScheduleDrawer } from "../../src/drawers/ScheduleDrawer";
import { authenticatedSession, serverFixture } from "../fixtures";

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
          revision: 1,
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
        session={null}
        servers={[]}
        onClose={vi.fn()}
        onRefresh={vi.fn()}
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

const server = serverFixture({
  id: "survival",
  name: "Survival",
  savedata_available: true,
  permissions: [
    Permission.ServerView,
    Permission.ServerSchedulesManage,
    Permission.ServerBackupsCreate,
    Permission.ServerConsoleWrite,
    Permission.ServerOperate,
  ],
  status: RuntimeState.Stopped,
});
const dialog = HTMLDialogElement.prototype;
const showModal = dialog.showModal;
const close = dialog.close;
const scrollIntoView = HTMLElement.prototype.scrollIntoView;
beforeEach(() => {
  dialog.showModal = function () {
    this.open = true;
  };
  dialog.close = function () {
    this.open = false;
  };
  HTMLElement.prototype.scrollIntoView = vi.fn();
});
afterEach(() => {
  cleanup();
  dialog.showModal = showModal;
  dialog.close = close;
  HTMLElement.prototype.scrollIntoView = scrollIntoView;
});

function edit(schedule: Schedule | null) {
  render(
    <ScheduleDrawer
      schedule={schedule}
      session={{ ...authenticatedSession, admin: true }}
      servers={[server, { ...server, id: "creative", name: "Creative" }]}
      onClose={vi.fn()}
      onRefresh={vi.fn()}
    />,
  );
}

async function choose(name: string, option: string) {
  fireEvent.keyDown(screen.getByRole("combobox", { name }), { key: "Enter" });
  fireEvent.click(await screen.findByRole("option", { name: option }));
}

test.each([
  {
    action: ScheduleAction.Backup,
    label: "Backup",
    fields: { backup_mode: BackupMode.Savedata, backup_stop_server: true },
    command: "",
  },
  {
    action: ScheduleAction.Command,
    label: "Console command",
    fields: {},
    command: "say New announcement",
  },
])(
  "editing a $label keeps its settings after switching actions and back",
  async ({ action, label, fields, command }) => {
    const current: Schedule = {
      id: "maintenance",
      revision: 1,
      server_id: server.id,
      name: "Maintenance",
      action,
      ...fields,
      enabled: false,
      only_when_running: true,
      cron_expression: "",
      time_zone: "UTC",
      next_run_at: 2000000040,
      run_as_user_id: 1,
      username: "admin",
      created_at: 1,
    };
    const writes: ScheduleInput[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url !== "/api/v1/schedules/maintenance" || init.method !== "PUT")
        throw new Error(`Unexpected request: ${url}`);
      writes.push(JSON.parse(String(init.body)));
      return Response.json({ ...current, revision: 2 });
    });
    edit(current);
    if (command)
      fireEvent.change(screen.getByLabelText("Console command"), {
        target: { value: command },
      });
    await choose("Action", "Restart");
    await choose("Action", label);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Save schedule" }));
    });
    expect(writes).toEqual([
      expect.objectContaining({
        action,
        ...fields,
        command,
        only_when_running: true,
      }),
    ]);
  },
);

test("new schedule action drafts survive a plugin detour but stay on their server", async () => {
  vi.stubGlobal("fetch", async () => Response.json([]));
  edit(null);
  fireEvent.click(screen.getByRole("checkbox", { name: "Recurring" }));
  const running = "Only run when the server is running";
  const stop = "Stop server during backup";
  await choose("Backup type", "Save data only");
  fireEvent.click(screen.getByRole("checkbox", { name: stop }));
  fireEvent.click(screen.getByRole("checkbox", { name: running }));
  await choose("Action", "Console command");
  fireEvent.change(screen.getByLabelText("Console command"), {
    target: { value: "say Survival only" },
  });
  await choose("Action", "Run plugin");
  expect(screen.queryByRole("checkbox", { name: running })).toBeNull();
  await choose("Action", "Console command");
  screen.getByDisplayValue("say Survival only");
  screen.getByRole("checkbox", { name: running, checked: true });

  await choose("Server", "Creative");
  expect(screen.getByLabelText("Console command")).toHaveProperty("value", "");
  screen.getByRole("checkbox", { name: running, checked: false });
  await choose("Action", "Backup");
  const mode = screen.getByRole("combobox", { name: "Backup type" });
  expect(mode.textContent).toBe("Full server");
  screen.getByRole("checkbox", { name: stop, checked: false });
});
