import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { RoleScope, ScheduleAction } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { AuthenticationProvider } from "../../src/hooks/useAuthentication";
import { RolesPage } from "../../src/pages/RolesPage";
import { SchedulesPage } from "../../src/pages/SchedulesPage";
import { UsersPage } from "../../src/pages/UsersPage";
import { authenticatedSession } from "../fixtures";
import { pageFixture } from "../pageFixture";

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute("open");
  };
});

afterEach(() => window.history.replaceState(null, "", "/"));

const role = {
  id: 7,
  name: "Operators",
  scope: RoleScope.Platform,
  permissions: [],
  builtin: false,
};
const resources: Record<string, unknown> = {
  "/api/v1/auth/session": authenticatedSession,
  "/api/v1/roles": [role],
  "/api/v1/permissions": [],
  "/api/v1/users": [
    {
      id: 8,
      username: "alex",
      name: "Alex Rivera",
      email: "",
      role_id: role.id,
      role,
    },
  ],
  "/api/v1/servers": [
    {
      id: "world",
      name: "World",
      permissions: [
        Permission.ServerView,
        Permission.ServerOperate,
        Permission.ServerSchedulesManage,
      ],
    },
  ],
  "/api/v1/schedules": [
    {
      id: "restart",
      revision: 1,
      name: "Planned restart",
      action: ScheduleAction.Restart,
      server_id: "world",
      cron_expression: "",
      next_run_at: 2000000000,
      time_zone: "UTC",
      enabled: true,
      username: "alex",
      run_as_user_id: 8,
    },
  ],
  "/api/v1/schedules/executions": pageFixture([]),
};

test.each([
  ["role", RolesPage, "Edit role Operators", "Operators", "roles/7"],
  ["user", UsersPage, "Edit user Alex Rivera", "alex", "users/8"],
  [
    "schedule",
    SchedulesPage,
    "View details for Planned restart",
    "Planned restart",
    "schedules/restart",
  ],
] as const)(
  "%s deletion waits for confirmation and keeps rejection in the editor",
  async (resource, Page, opener, target, path) => {
    const requests: string[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (init.method === "DELETE") {
        requests.push(url);
        return Response.json(
          { error: "Deletion was rejected." },
          { status: 400 },
        );
      }
      return Response.json(resources[url.split("?")[0]!]);
    });
    window.history.replaceState(null, "", `/#${resource}s`);
    render(
      <AuthenticationProvider>
        <Page />
      </AuthenticationProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: opener }));
    if (resource === "schedule")
      fireEvent.click(
        await screen.findByRole("button", { name: "Edit schedule" }),
      );
    const editor = await screen.findByRole("dialog", {
      name: `Edit ${resource}`,
    });
    const remove = within(editor).getByRole("button", { name: "Delete" });
    const confirmation = { name: `Delete ${resource}?` };
    fireEvent.click(remove);
    const dialog = screen.getByRole("dialog", confirmation);
    expect(dialog.textContent).toContain(target);
    fireEvent(dialog, new Event("cancel", { bubbles: true, cancelable: true }));
    expect(screen.queryByRole("dialog", confirmation)).toBeNull();
    expect(requests).toEqual([]);

    fireEvent.click(remove);
    fireEvent.click(
      within(screen.getByRole("dialog", confirmation)).getByRole("button", {
        name: "Delete",
      }),
    );
    expect((await within(editor).findByRole("alert")).textContent).toContain(
      "Deletion was rejected.",
    );
    expect(screen.queryByRole("dialog", confirmation)).toBeNull();
    expect(requests).toEqual([`/api/v1/${path}`]);
  },
);
