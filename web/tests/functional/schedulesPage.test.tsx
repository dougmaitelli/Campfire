import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type {
  Execution,
  ExecutionHistoryItem,
  Schedule,
} from "../../src/api/activity";
import {
  ExecutionState,
  ScheduleAction,
  ServerAction,
} from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { SchedulesPage } from "../../src/pages/SchedulesPage";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { pageFixture } from "../pageFixture";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));

const server = {
  id: "world",
  name: "World",
  permissions: [
    Permission.ServerView,
    Permission.ServerOperate,
    Permission.ServerSchedulesManage,
    Permission.ServerSchedulesRun,
  ],
};
const schedule: Schedule = {
  id: "restart",
  revision: 12,
  server_id: server.id,
  name: "Planned restart",
  action: ScheduleAction.Restart,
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
beforeEach(() => {
  vi.useFakeTimers();
  dialog.showModal = function () {
    this.open = true;
  };
  dialog.close = function () {
    this.open = false;
  };
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  dialog.showModal = showModal;
  dialog.close = close;
  window.history.replaceState(null, "", "/");
});

async function renderPage(
  schedules: (url: string, init: RequestInit) => Response | Promise<Response>,
  details = false,
  runs: (Execution | ExecutionHistoryItem)[] = [],
) {
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (url === "/api/v1/servers") return Response.json([server]);
    if (url.startsWith("/api/v1/schedules/executions?"))
      return Response.json(pageFixture(runs));
    return schedules(url, init);
  });
  replaceCurrentRoute(details ? "schedules/restart" : "schedules");
  await act(async () => {
    render(<SchedulesPage />);
  });
}

async function mount(
  details: boolean,
  runs: (Execution | ExecutionHistoryItem)[] = [],
) {
  const state = { current: schedule, writes: [] as RequestInit[] };
  await renderPage(
    (url, init) => {
      if (url === "/api/v1/schedules") return Response.json([state.current]);
      state.writes.push(init);
      state.current = { ...schedule, revision: 14, name: "Latest restart" };
      return Response.json({ error: "Stale" }, { status: 412 });
    },
    details,
    runs,
  );
  return state;
}

test.each(["PUT", "DELETE", "PATCH", "POST"])(
  "%s uses the reviewed revision and refreshes without replaying a stale write",
  async (method) => {
    const editing = method === "PUT" || method === "DELETE";
    const state = await mount(editing);
    const button = (name: string) => screen.getByRole("button", { name });
    if (editing) {
      fireEvent.click(button("Edit schedule"));
      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "My draft" },
      });
      state.current = { ...schedule, revision: 13, name: "Polled restart" };
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10000);
      });
      screen.getByText("Polled restart");
    }
    await act(async () => {
      if (method === "PUT") fireEvent.click(button("Save schedule"));
      else if (method === "DELETE") fireEvent.click(button("Delete"));
      else if (method === "PATCH") fireEvent.click(screen.getByRole("switch"));
      else fireEvent.click(button("Run now"));
    });
    if (method === "DELETE") {
      const confirm = screen.getByRole("dialog", { name: "Delete schedule?" });
      expect(confirm.textContent).toContain(schedule.name);
      await act(async () => {
        fireEvent.click(
          within(confirm).getByRole("button", { name: "Delete" }),
        );
      });
    }
    expect(state.writes).toHaveLength(1);
    expect(state.writes[0]?.method).toBe(method);
    expect(new Headers(state.writes[0]?.headers).get("If-Match")).toBe('"12"');
    expect(screen.getByRole("alert").textContent).toContain(
      "Reopen it to review the latest version",
    );
    screen.getByText("Latest restart");
    if (editing) {
      screen.getByDisplayValue("My draft");
      expect(button("Save schedule")).toHaveProperty("disabled", true);
      expect(button("Delete")).toHaveProperty("disabled", true);
    }
  },
);

test("a successful toggle preserves another row's in-flight conflict recovery", async () => {
  const other = { ...schedule, id: "other", name: "Other restart" };
  const latest = { ...schedule, revision: 13, name: "Revised restart" };
  const enabled = { ...other, revision: 13, enabled: true };
  let rows: Schedule[] | Promise<Schedule[]> = [schedule, other];
  let finishConflictRead!: (rows: Schedule[]) => void;
  let finishToggle!: () => void;
  await renderPage(async (url) => {
    if (url === "/api/v1/schedules") return Response.json(await rows);
    if (url === "/api/v1/schedules/restart") {
      rows = new Promise<Schedule[]>((resolve) => {
        finishConflictRead = resolve;
      });
      return Response.json({ error: "Stale" }, { status: 412 });
    }
    if (url === "/api/v1/schedules/other") {
      await new Promise<void>((resolve) => {
        finishToggle = resolve;
      });
      rows = [latest, enabled];
      return Response.json(enabled);
    }
    throw new Error(`Unexpected request: ${url}`);
  });

  await act(async () => {
    fireEvent.click(screen.getByRole("switch", { name: /Other restart/ }));
    fireEvent.click(screen.getByRole("switch", { name: /Planned restart/ }));
  });
  expect(screen.getByRole("alert").textContent).toContain(
    "Reopen it to review the latest version",
  );
  await act(async () => {
    finishToggle();
  });
  await act(async () => {
    finishConflictRead([latest, other]);
  });

  screen.getByRole("switch", { name: /Revised restart/, checked: false });
  screen.getByRole("switch", { name: /Other restart/, checked: true });
});

const run: Execution = {
  id: "automatic",
  schedule_id: schedule.id,
  trigger: "schedule",
  recurring: true,
  retry_of: "",
  server_id: server.id,
  server_name: server.name,
  user_id: 1,
  username: "admin",
  action: ServerAction.Restart,
  state: ExecutionState.Succeeded,
  message: "",
  created_at: 1,
  started_at: 1,
  finished_at: 2,
};
test("history uses only the API retry decision, even when inventory is stale", async () => {
  const failed = { ...run, state: ExecutionState.Failed };
  await mount(false, [
    { ...failed, server_id: "not-in-inventory", can_retry_operation: true },
    { ...failed, id: "blocked", can_retry_operation: false },
    { ...failed, id: "missing-flag" },
  ]);
  const history = screen.getByRole("table", { name: "Execution history" });
  const rows = within(history).getAllByRole("row").slice(1);
  within(rows[0]!).getByRole("button", { name: "Retry" });
  expect(
    within(history).getAllByRole("button", { name: "Retry" }),
  ).toHaveLength(1);
});

test("history separates Run now and retries from automatic one-off and recurring runs", async () => {
  await mount(false, [
    run,
    { ...run, id: "once", recurring: false },
    { ...run, id: "now", trigger: "manual" },
    { ...run, id: "again", trigger: "manual", retry_of: "automatic" },
    {
      ...run,
      id: "direct",
      trigger: "manual",
      schedule_id: "",
      recurring: false,
    },
  ]);
  const history = screen.getByRole("table", { name: "Execution history" });
  const rows = within(history).getAllByRole("row").slice(1);
  const labels = ["Recurring", "One-off", "Manual", "Manual"];
  for (const [index, label] of labels.entries()) {
    const link = within(rows[index]!).getByRole("link", { name: label });
    expect(link.getAttribute("href")).toBe("#schedules/restart");
  }
  expect(rows[3]?.textContent).toContain("Manual · Retry");
  expect(rows[4]?.textContent).toContain("Manual");
  expect(within(rows[4]!).queryByRole("link", { name: "Manual" })).toBeNull();
});
