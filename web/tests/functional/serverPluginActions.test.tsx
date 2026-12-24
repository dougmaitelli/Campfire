import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { ServerLifecycleControls } from "../../src/components/servers/ServerLifecycleControls";
import { Permission } from "../../src/contracts/permissions";
import { useServerManagement } from "../../src/hooks/useServerManagement";
import { RuntimeState } from "../../src/contracts/domains";
import { authenticatedSession, serverFixture } from "../fixtures";

let session = authenticatedSession;
vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session }),
}));

const grants = [Permission.ServerView, Permission.ServerPluginsRun];
const relay = {
  plugin_id: "relay",
  plugin_name: "Event relay",
  revision: "rev-1",
  actions: [
    { id: "send", name: "Announce", description: "Send a lobby notice." },
  ],
};
const dialog = HTMLDialogElement.prototype;
const { showModal, close } = dialog;
const scrollIntoView = HTMLElement.prototype.scrollIntoView;

beforeEach(() => {
  session = authenticatedSession;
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

function Controls({ permissions = grants }: { permissions?: Permission[] }) {
  const server = serverFixture({
    id: "world",
    name: "Survival",
    permissions,
    status: RuntimeState.Stopped,
  });
  const { actions, dialogs } = useServerManagement(server, undefined, vi.fn());
  return (
    <>
      <ServerLifecycleControls
        status={undefined}
        disabled={false}
        canOperate={false}
        canReinstall={false}
        actions={actions}
        onAction={vi.fn()}
      />
      {dialogs}
    </>
  );
}

async function choose(name: string, option: string) {
  fireEvent.keyDown(screen.getByRole("combobox", { name }), { key: "Enter" });
  fireEvent.click(await screen.findByRole("option", { name: option }));
}

async function openDialog() {
  render(<Controls />);
  await screen.findByRole("button", { name: "More server actions" });
  const menu = screen.getByRole("menu", { hidden: true });
  menu.removeAttribute("popover");
  Object.assign(menu, { hidePopover: vi.fn() });
  fireEvent.click(screen.getByRole("menuitem", { name: "Run plugin action" }));
  screen.getByRole("dialog", { name: "Run plugin action" });
  const run = screen.getByRole<HTMLButtonElement>("button", {
    name: "Run now",
  });
  expect(run.disabled).toBe(true);
  return run;
}

async function open() {
  const run = await openDialog();
  await screen.findByRole("combobox", { name: "Plugin" });
  await choose("Plugin", "Event relay (relay)");
  expect(run.disabled).toBe(true);
  await choose("Plugin action", "Announce (send)");
  screen.getByText("Send a lobby notice.");
  return run;
}

test("discovery requires both grants in the user's own session, even for admins", () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json([relay]));
  session = { ...authenticatedSession, admin: true };
  const view = render(<Controls permissions={[Permission.ServerView]} />);
  view.rerender(<Controls permissions={[Permission.ServerPluginsRun]} />);
  session = {
    ...session,
    view_as: { admin_user_id: 1, admin_name: "Admin", admin_username: "root" },
  };
  view.rerender(<Controls />);
  expect(fetch).not.toHaveBeenCalled();
  expect(
    screen.queryByRole("menuitem", { name: "Run plugin action", hidden: true }),
  ).toBeNull();
});

test("empty discovery adds no server controls and does not poll on metadata changes", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json([]));
  const view = render(<Controls />);
  await act(async () => {
    view.rerender(<Controls permissions={[...grants]} />);
  });
  expect(fetch).toHaveBeenCalledOnce();
  expect(
    screen.queryByRole("button", { name: "More server actions" }),
  ).toBeNull();
});

test("returning to an empty server discovers a newly assigned action without another control", async () => {
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json([relay]));
  await act(async () => {
    render(<Controls />);
  });
  expect(
    screen.queryByRole("button", { name: "More server actions" }),
  ).toBeNull();
  fireEvent(window, new Event("focus"));
  await screen.findByRole("button", { name: "More server actions" });
  screen.getByRole("menuitem", { name: "Run plugin action", hidden: true });
});

test("opening the dialog drops actions removed since discovery", async () => {
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json([relay]))
    .mockResolvedValueOnce(Response.json([]));
  const run = await openDialog();
  await screen.findByText("No plugin actions are available on this server.");
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(run.disabled).toBe(true);
});

test("a viewer can intentionally queue only the selected plugin's action, once", async () => {
  const other = { ...relay, plugin_id: "news", revision: "other-rev" };
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json([relay]))
    .mockResolvedValueOnce(Response.json([relay, other]))
    .mockResolvedValueOnce(new Response(null, { status: 202 }));
  const run = await open();
  await choose("Plugin", "Event relay (news)");
  expect(run.disabled).toBe(true);
  await choose("Plugin action", "Announce (send)");
  expect(fetch.mock.calls[1]?.[0]).toBe(
    "/api/v1/servers/world/plugins/actions",
  );
  fireEvent.click(run);
  expect(run.disabled).toBe(true);
  fireEvent.click(run);
  expect(fetch).toHaveBeenCalledTimes(3);
  const [url, init] = fetch.mock.calls[2]!;
  expect(url).toBe("/api/v1/servers/world/plugins/news/actions/send");
  expect(init?.method).toBe("POST");
  expect(init?.body).toBeUndefined();
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Plugin-Revision")).toBe("other-rev");
  expect(screen.queryByText("Action queued.")).toBeNull();
  await screen.findByText("Action queued.");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("conflict requires choosing the action again even if both IDs still match", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json([relay]))
    .mockResolvedValueOnce(Response.json([relay]))
    .mockResolvedValueOnce(
      Response.json({ error: "Plugin changed." }, { status: 409 }),
    )
    .mockResolvedValueOnce(Response.json([{ ...relay, revision: "rev-2" }]))
    .mockResolvedValueOnce(
      Response.json({ error: "Access denied." }, { status: 403 }),
    );
  const run = await open();
  fireEvent.click(run);
  await screen.findByText("Plugin changed.");
  await screen.findByRole("combobox", { name: "Plugin action" });
  expect(run.disabled).toBe(true);
  expect(screen.queryByText("Send a lobby notice.")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(4);
  await choose("Plugin action", "Announce (send)");
  fireEvent.click(run);
  await screen.findByText("Access denied.");
  const headers = new Headers(fetch.mock.calls[4]?.[1]?.headers);
  expect(headers.get("X-Plugin-Revision")).toBe("rev-2");
  expect(screen.queryByText("Action queued.")).toBeNull();
});
