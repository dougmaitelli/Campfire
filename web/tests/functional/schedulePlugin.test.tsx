import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Schedule, ScheduleInput } from "../../src/api/activity";
import { RuntimeState, ScheduleAction } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ScheduleDrawer } from "../../src/drawers/ScheduleDrawer";
import { authenticatedSession, serverFixture } from "../fixtures";

const server = serverFixture({
  id: "world",
  name: "World",
  permissions: [
    Permission.ServerView,
    Permission.ServerSchedulesManage,
    Permission.ServerOperate,
  ],
  status: RuntimeState.Stopped,
});
const session = { ...authenticatedSession, admin: true };
const schedule: Schedule = {
  id: "notice",
  revision: 8,
  name: "Announcement",
  server_id: server.id,
  action: ScheduleAction.Plugin,
  plugin_id: "relay",
  plugin_action: "send",
  plugin_digest: "old-package",
  enabled: false,
  only_when_running: false,
  cron_expression: "",
  time_zone: "UTC",
  next_run_at: 2000000040,
  run_as_user_id: 1,
  username: "admin",
  created_at: 1,
};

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

function openActionMenu(name: string) {
  fireEvent.keyDown(screen.getByRole("combobox", { name }), { key: "Enter" });
}

test("a paused one-off requires explicit action selection after an upgrade with identical IDs", async () => {
  const writes: ScheduleInput[] = [];
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (url === "/api/v1/plugins/actions/options?server_id=world")
      return Response.json([
        {
          plugin_id: "relay",
          plugin_name: "Relay",
          plugin_digest: "new-package",
          actions: [
            {
              id: "send",
              name: "Send announcement",
              description: "Post a notice to the server.",
              triggers: ["schedule", "webhook"],
              suggested_cron: "0 7 * * *",
            },
            { id: "deploy", name: "Deploy", triggers: ["webhook"] },
          ],
        },
      ]);
    if (url === "/api/v1/schedules/notice" && init.method === "PUT") {
      writes.push(JSON.parse(String(init.body)));
      return Response.json({ ...schedule, ...writes[0], revision: 9 });
    }
    throw new Error(`Unexpected request: ${url}`);
  });
  const onRefresh = vi.fn();
  render(
    <ScheduleDrawer
      schedule={schedule}
      session={session}
      servers={[server]}
      onClose={vi.fn()}
      onRefresh={onRefresh}
    />,
  );
  await screen.findByText(/saved action or package is no longer available/);
  const save = screen.getByRole<HTMLButtonElement>("button", {
    name: "Save schedule",
  });
  expect(save.disabled).toBe(true);
  expect(screen.getByText("new-package")).toBeDefined();
  openActionMenu("Plugin action");
  const send = await screen.findByRole("option", { name: /Send announcement/ });
  expect(screen.queryByRole("option", { name: /Deploy/ })).toBeNull();
  fireEvent.click(send);
  screen.getByText("Post a notice to the server.");
  screen.getByText(/runs on a schedule or by webhook/);
  expect(screen.queryByText(/Use suggested cron/)).toBeNull();
  expect(save.disabled).toBe(false);
  await act(async () => {
    fireEvent.click(save);
  });
  expect(onRefresh).toHaveBeenCalledOnce();
  expect(writes).toEqual([
    {
      server_id: "world",
      name: schedule.name,
      action: "plugin",
      plugin_id: "relay",
      plugin_action: "send",
      plugin_digest: "new-package",
      command: "",
      only_when_running: false,
      enabled: false,
      cron_expression: "",
      time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      next_run_at: schedule.next_run_at,
    },
  ]);
});

test.each([
  authenticatedSession,
  {
    ...session,
    view_as: { admin_user_id: 1, admin_name: "Admin", admin_username: "root" },
  },
])(
  "a delegated schedule manager cannot choose a plugin action (admin: $admin)",
  async (principal) => {
    render(
      <ScheduleDrawer
        schedule={null}
        session={principal}
        servers={[server]}
        onClose={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );
    openActionMenu("Action");
    await screen.findByRole("option", { name: "Restart" });
    expect(screen.queryByRole("option", { name: "Run plugin" })).toBeNull();
  },
);
