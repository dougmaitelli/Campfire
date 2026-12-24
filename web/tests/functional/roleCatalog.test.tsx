/// <reference lib="es2024.promise" />
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "../../src/App";
import { AuthenticationProvider } from "../../src/hooks/useAuthentication";
import { RoleCatalogProvider } from "../../src/hooks/useRoleCatalog";
import { InspectRole, InspectUser } from "../../src/routing/resourceDrawers";
import * as access from "../../src/api/access";
import { APIError } from "../../src/api/client";
import * as permissions from "../../src/api/permissions";
import * as notifications from "../../src/api/notifications";
import * as panelUpdate from "../../src/api/panelUpdate";
import * as pluginPages from "../../src/api/pluginPages";
import * as auth from "../../src/api/auth";
import { RoleScope } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { authenticatedSession } from "../fixtures";

const role: access.Role = {
  id: 7,
  name: "Builders",
  scope: RoleScope.Platform,
  builtin: false,
  permissions: [],
};
const admin = {
  ...authenticatedSession,
  admin: true,
  permissions: [Permission.UsersManage, Permission.RolesManage],
};
const dialog = HTMLDialogElement.prototype;
const { showModal, close } = dialog;
beforeEach(() => {
  dialog.showModal = function () {
    this.open = true;
  };
  dialog.close = function () {
    this.open = false;
  };
  vi.stubGlobal("matchMedia", () => new EventTarget());
  vi.spyOn(auth, "readSession").mockResolvedValue(admin);
  vi.spyOn(panelUpdate, "availablePanelVersion").mockResolvedValue(undefined);
  vi.spyOn(notifications, "unreadNotifications").mockResolvedValue(0);
  vi.spyOn(pluginPages, "listPluginPages").mockResolvedValue([]);
  vi.spyOn(access, "listRoles").mockResolvedValue([role]);
  vi.spyOn(access, "listUsers").mockResolvedValue([
    {
      id: 8,
      username: "alex",
      name: "Alex",
      email: "alex@example.com",
      role_id: role.id,
      role,
      language: "en",
      oidc_name_managed: false,
      oidc_email_managed: false,
      deleted_at: null,
      picture: "",
      disabled: false,
      created_at: 1,
    },
  ]);
  vi.spyOn(permissions, "permissionCatalog").mockResolvedValue([]);
  replaceCurrentRoute("users");
});
afterEach(() => {
  cleanup();
  dialog.showModal = showModal;
  dialog.close = close;
});

test("denied role routes do not start catalog requests", async () => {
  vi.mocked(auth.readSession).mockResolvedValue(authenticatedSession);
  replaceCurrentRoute("roles");
  render(<App />);
  await screen.findByText(/do not have access to this page/i);
  expect(access.listRoles).not.toHaveBeenCalled();
  expect(permissions.permissionCatalog).not.toHaveBeenCalled();
});

test("changing pages discards the previous role catalog", async () => {
  replaceCurrentRoute("roles/7");
  render(<App />);
  await screen.findByRole("dialog", { name: "Edit role" });
  expect(access.listRoles).toHaveBeenCalledOnce();
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
  vi.mocked(access.listRoles).mockResolvedValue([{ ...role, name: "Updated" }]);
  act(() => replaceCurrentRoute("users"));
  await screen.findByRole("link", { name: "Updated" });
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
});

test("standalone user and role inspections load their own current catalogs", async () => {
  const user = render(
    <AuthenticationProvider>
      <InspectUser id="8" onClose={vi.fn()} />
    </AuthenticationProvider>,
  );
  await screen.findByRole("dialog", { name: "Edit user" });
  expect(access.listRoles).toHaveBeenCalledOnce();
  expect(permissions.permissionCatalog).not.toHaveBeenCalled();
  user.unmount();
  vi.mocked(access.listRoles).mockResolvedValue([{ ...role, name: "Updated" }]);
  render(<InspectRole id="7" onClose={vi.fn()} />);
  await screen.findByDisplayValue("Updated");
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
});

test("renaming a role from Users does not restore externally revoked grants", async () => {
  const fresh = Promise.withResolvers<access.Role[]>();
  vi.mocked(access.listRoles)
    .mockResolvedValueOnce([
      { ...role, name: "Old name", permissions: [Permission.ServersCreate] },
    ])
    .mockReturnValueOnce(fresh.promise);
  const saved = { ...role, name: "Architects" };
  vi.spyOn(access, "saveRole").mockResolvedValue(saved);
  render(<App />);
  fireEvent.click(await screen.findByRole("link", { name: "Old name" }));
  const loading = await screen.findByRole("dialog");
  expect(within(loading).queryByRole("textbox", { name: "Name" })).toBeNull();
  expect(permissions.permissionCatalog).not.toHaveBeenCalled();
  await act(async () => fresh.resolve([role]));
  fireEvent.change(await screen.findByDisplayValue(role.name), {
    target: { value: saved.name },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save role" }));
  expect(access.saveRole).toHaveBeenCalledWith(
    { name: saved.name, scope: role.scope, permissions: [] },
    role.id,
  );
  await screen.findByRole("link", { name: saved.name });
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
});

test("stacked inspections share revalidation before declaring a role missing and preserve open drafts", async () => {
  const fresh = Promise.withResolvers<access.Role[]>();
  vi.mocked(access.listRoles)
    .mockResolvedValueOnce([role])
    .mockReturnValueOnce(fresh.promise);
  const close = vi.fn();
  function Inspectors({ stacked }: { stacked: boolean }) {
    return (
      <RoleCatalogProvider withPermissions={false}>
        <InspectRole id="7" onClose={close} />
        {stacked && <InspectRole id="9" onClose={close} />}
        {stacked && <InspectRole id="10" onClose={close} />}
      </RoleCatalogProvider>
    );
  }
  const view = render(<Inspectors stacked={false} />);
  const name = await screen.findByDisplayValue(role.name);
  fireEvent.change(name, { target: { value: "Draft" } });
  view.rerender(<Inspectors stacked />);
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  expect(close).not.toHaveBeenCalled();
  expect(screen.queryByDisplayValue("Draft")).toBe(name);
  await act(async () => fresh.resolve([role, { ...role, id: 9, name: "New" }]));
  await screen.findByDisplayValue("New");
  expect(screen.getByDisplayValue("Draft")).toBe(name);
  expect(close).toHaveBeenCalledOnce();
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  expect(permissions.permissionCatalog).toHaveBeenCalledTimes(2);
});

test("reopening a role from Users retries a failed shared request", async () => {
  const pending = Promise.withResolvers<access.Role[]>();
  vi.mocked(access.listRoles).mockReturnValueOnce(pending.promise);
  render(<App />);
  const link = await screen.findByRole("link", { name: role.name });
  fireEvent.click(link);
  const inspection = within(await screen.findByRole("dialog"));
  await act(async () => pending.reject(new APIError("Roles unavailable", 500)));
  await inspection.findByText("Roles unavailable");
  expect(access.listRoles).toHaveBeenCalledOnce();
  fireEvent.click(inspection.getByText("Close"));
  fireEvent.click(link);
  await screen.findByRole("dialog");
  expect(access.listRoles).toHaveBeenCalledTimes(2);
  await screen.findByDisplayValue(role.name);
  expect(screen.queryByText("Roles unavailable")).toBeNull();
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
});

test("role inspections from Users share the pending list and publish edits back to the page", async () => {
  const pending = Promise.withResolvers<access.Role[]>();
  vi.mocked(access.listRoles).mockReturnValue(pending.promise);
  const saved = { ...role, name: "Architects" };
  vi.spyOn(access, "saveRole").mockResolvedValue(saved);
  render(<App />);
  const link = await screen.findByRole("link", { name: role.name });
  expect(permissions.permissionCatalog).not.toHaveBeenCalled();
  fireEvent.click(link);
  await screen.findByRole("dialog");
  expect(access.listRoles).toHaveBeenCalledOnce();
  await act(async () => pending.resolve([role]));
  const editor = within(
    await screen.findByRole("dialog", { name: "Edit role" }),
  );
  fireEvent.change(editor.getByRole("textbox", { name: "Name" }), {
    target: { value: saved.name },
  });
  fireEvent.click(editor.getByRole("button", { name: "Save role" }));
  await screen.findByRole("link", { name: saved.name });
  expect(access.listRoles).toHaveBeenCalledOnce();
  expect(permissions.permissionCatalog).toHaveBeenCalledOnce();
});
