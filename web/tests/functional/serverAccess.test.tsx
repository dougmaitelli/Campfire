import type { ComponentProps } from "react";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import {
  BackupMode,
  BackupStorage,
  RuntimeState,
} from "../../src/contracts/domains";
import { ServerDrawer } from "../../src/drawers/ServerDrawer";
import { StagedServerBackup } from "../../src/drawers/stagedServerBackup";
import { Permission } from "../../src/contracts/permissions";
import { serverFixture } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({
    session: { user_id: 1, admin: true, permissions: [] },
  }),
}));
vi.mock("../../src/components/layout/BaseDialog", () => ({
  BaseDialog: ({
    children,
    heading,
  }: ComponentProps<"dialog"> & { heading: string }) => (
    <dialog open aria-label={heading}>
      {children}
    </dialog>
  ),
}));
vi.mock("../../src/components/forms/Select", () => ({
  Select: ({
    onValueChange,
    ...props
  }: ComponentProps<"select"> & { onValueChange: (value: string) => void }) => (
    <select {...props} onChange={(e) => onValueChange(e.target.value)} />
  ),
}));

const server = serverFixture({
  permissions: [],
  status: RuntimeState.NotInstalled,
});
const spark = {
  id: server.spark_id,
  name: server.spark_name,
  description: "",
  game_address: "",
  cpu_limit: 8,
  memory_mb: 16384,
  disk_mb: 0,
  port_allocations: [],
  disabled: false,
  connected: true,
  created_at: server.created_at,
};
const ember = {
  id: server.ember_id,
  schema: 1,
  name: server.ember_name,
  description: "",
  images: { Default: server.image },
  startup: "./server",
  work_dir: "/home/container",
  user: "1000:1000",
  variables: [],
};
const creator = { id: 1, username: "creator", name: "Creator" };
const player = { id: 2, username: "player", name: "Player" };
const guest = { id: 3, username: "guest", name: "Guest" };
const options = {
  owner: null,
  subject_users: [player, guest],
  roles: [{ id: 5, name: "Viewer" }],
  subject_roles: [],
  grants: [],
};
const button = (name: string) => screen.getByRole("button", { name });

async function createDraft(
  mode: "create" | "retention" | "copy" | "import" = "create",
  transferResponse?: () => Response,
) {
  const user = userEvent.setup();
  const onClose = vi.fn();
  let owner = creator;
  let publicationFailed = false;
  const writes: [string, unknown][] = [];
  const requests = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url, init) => {
      if (url === "/api/v1/users")
        return Response.json([creator, player, guest]);
      if (url === "/api/v1/provisioning/access") return Response.json(options);
      if (url === "/api/v1/servers")
        return Response.json(server, { status: 201 });
      if (url === "/api/v1/servers/game")
        return Response.json({ ...server, owner_user_id: owner.id });
      if (url === "/api/v1/servers/game/access")
        return Response.json({ ...options, owner });
      if (url === "/api/v1/servers/game/backup-policy")
        return Response.json(JSON.parse(String(init?.body)));
      if (url === "/api/v1/servers/game/backup-imports/archive") {
        if (publicationFailed) return Response.json({ name: "archive.tar.gz" });
        publicationFailed = true;
        return Response.json({ error: "Publication failed" }, { status: 503 });
      }
      if (url === "/api/v1/servers/game/actions")
        return Response.json({ server_id: server.id }, { status: 202 });
      if (url === "/api/v1/backup-imports/archive")
        return new Response(null, { status: 204 });
      writes.push([
        `${init?.method} ${String(url)}`,
        JSON.parse(String(init?.body)),
      ]);
      if (url === "/api/v1/servers/source/copy")
        return Response.json({ ...server, owner_user_id: player.id });
      if (url === "/api/v1/servers/game/access/grants")
        return new Response(null, {
          status: 204,
          headers: { "Campfire-Grant-ID": "11" },
        });
      if (url === "/api/v1/servers/game/owner") {
        owner = player;
        const response = transferResponse?.();
        if (response?.status === 403 || response?.status === 404)
          owner = creator;
        return response ?? Response.json({ ...options, owner });
      }
      throw new Error(`Unexpected request: ${String(url)}`);
    });
  render(
    <ServerDrawer
      server={null}
      servers={[]}
      sparks={[spark]}
      embers={[ember]}
      s3Configured={false}
      onClose={onClose}
      onSaved={vi.fn()}
      backup={
        mode === "import"
          ? new StagedServerBackup({
              configuration: server,
              ember,
              token: "archive",
              mode: BackupMode.Full,
              import_ember: false,
            })
          : undefined
      }
      copy={
        mode === "copy"
          ? {
              server: { ...server, id: "source" },
              ember,
              signal: new AbortController().signal,
              canCopy: true,
              canCopyFiles: false,
              filesIssue: null,
              policy: {
                storage: BackupStorage.Local,
                local_keep_last: 0,
                local_max_age_days: 0,
                remote_keep_last: 0,
                remote_max_age_days: 0,
              },
            }
          : undefined
      }
    />,
  );
  await user.click(button("Next: Resources & ports"));
  await user.click(button("Next: Backups"));
  if (mode === "retention") {
    const count = screen.getByRole("spinbutton", {
      name: "Local copies to keep",
    });
    await user.clear(count);
    await user.type(count, "2");
  }
  await user.click(button("Next: Access"));
  async function addGrant(id: string) {
    await user.selectOptions(
      screen.getByRole("combobox", { name: "User" }),
      id,
    );
    await user.click(button("Add access"));
  }
  const chooseOwner = (id: string) =>
    user.selectOptions(screen.getByRole("combobox", { name: "Owner" }), id);
  return { user, writes, onClose, addGrant, chooseOwner, requests };
}

const grant = [
  "POST /api/v1/servers/game/access/grants",
  { username: "player", access_role_id: 5, expected_grant_id: 0 },
];
const guestGrant = [
  "POST /api/v1/servers/game/access/grants",
  { username: "guest", access_role_id: 5, expected_grant_id: 0 },
];

test("grant-only creation saves the reviewed grant without transferring ownership to the creator", async () => {
  const { user, writes, onClose, addGrant } = await createDraft();
  await addGrant("2");
  await user.click(button("Next: Review"));
  expect(screen.getByText("player · Viewer")).toBeTruthy();
  await user.click(button("Create server"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes).toEqual([grant]);
});

const transfer = ["PUT /api/v1/servers/game/owner", { user_id: 2 }];
const confirmation = () =>
  within(screen.getByRole("dialog", { name: "Save server changes?" }));

test.each(["create", "retention"] as const)(
  "%s: one confirmation covers the transfer and any retention change",
  async (mode) => {
    const { user, writes, onClose, addGrant, chooseOwner, requests } =
      await createDraft(mode);
    await addGrant("2");
    await addGrant("3");
    await chooseOwner("2");
    await user.click(button("Next: Review"));
    expect(screen.getByText("Owner: Player (player)")).toBeTruthy();
    expect(screen.queryByText("player · Viewer")).toBeNull();
    expect(screen.getByText("guest · Viewer")).toBeTruthy();
    await user.click(button("Create server"));
    const dialog = confirmation();
    expect(
      dialog.getByText(/Changing ownership.*implicit access/),
    ).toBeTruthy();
    expect(!!dialog.queryByText(/Retention runs/)).toBe(mode === "retention");
    expect(requests.mock.calls.some(([url]) => url === "/api/v1/servers")).toBe(
      false,
    );
    await user.click(dialog.getByRole("button", { name: "Save changes" }));
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes).toEqual([guestGrant, transfer]);
  },
);

test("cancelling and reversing the owner selection restores the direct grant in review and save", async () => {
  const { user, writes, onClose, addGrant, chooseOwner } = await createDraft();
  await addGrant("2");
  await chooseOwner("2");
  expect(screen.queryByText("player · Viewer")).toBeNull();
  await addGrant("3");
  await user.click(button("Next: Review"));
  await user.click(button("Create server"));
  await user.click(confirmation().getByRole("button", { name: "Cancel" }));
  expect(writes).toEqual([]);
  await user.click(button("Access"));
  await chooseOwner("1");
  await user.click(button("Next: Review"));
  expect(screen.getByText("player · Viewer")).toBeTruthy();
  expect(screen.getByText("guest · Viewer")).toBeTruthy();
  await user.click(button("Create server"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes).toEqual([grant, guestGrant]);
});

test("copy assigns its owner inline without a second transfer or a redundant grant", async () => {
  const { user, writes, onClose, addGrant, chooseOwner } =
    await createDraft("copy");
  await addGrant("2");
  await chooseOwner("2");
  await user.click(button("Next: Review"));
  expect(screen.queryByText("player · Viewer")).toBeNull();
  await user.click(button("Copy"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes).toEqual([
    [
      "POST /api/v1/servers/source/copy",
      expect.objectContaining({ owner_user_id: 2 }),
    ],
  ]);
});

test.each([
  [
    "lost response",
    () => {
      throw new TypeError("Connection lost");
    },
  ],
  [
    "failed read",
    () => Response.json({ error: "Unavailable" }, { status: 503 }),
  ],
  ["timeout", () => Response.json({ error: "Timeout" }, { status: 408 })],
  ["unreadable response", () => new Response("{")],
  [
    "unreadable denial 403",
    () => new Response("{", { status: 403 }),
    creator,
    /permissions changed/i,
  ],
  ["unreadable denial 404", () => new Response("{", { status: 404 }), creator],
  ["uncoded denial 404", () => Response.json({}, { status: 404 }), creator],
  ["incomplete access", () => Response.json({ owner: player })],
  ["wrong owner", () => Response.json({ ...options, owner: creator })],
] as const)(
  "an uncertain transfer (%s) requires fresh access review before retry",
  async (_, response, expectedOwner = player, message = /review/i) => {
    const { user, writes, onClose, addGrant, chooseOwner, requests } =
      await createDraft("create", response);
    await chooseOwner("2");
    await user.click(button("Next: Review"));
    await user.click(button("Create server"));
    await user.click(button("Save changes"));
    expect(writes).toEqual([transfer]);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("alert").textContent).toMatch(message);
    requests.mockClear();
    await user.click(button("Create server"));
    expect(requests).not.toHaveBeenCalled();
    await user.click(button("Access"));
    await user.click(button("Retry"));
    expect(requests.mock.calls.map(([url]) => url)).toContain(
      "/api/v1/servers/game/access",
    );
    await addGrant("3");
    await user.click(button("Next: Review"));
    expect(
      screen.getByText(
        `Owner: ${expectedOwner.name} (${expectedOwner.username})`,
      ),
    ).toBeTruthy();
    await user.click(button("Create server"));
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes).toEqual([transfer, guestGrant]);
  },
);

test("a committed transfer is the baseline for new grants after a failed backup publication", async () => {
  const { user, writes, onClose, addGrant, chooseOwner } =
    await createDraft("import");
  await chooseOwner("2");
  await user.click(button("Next: Review"));
  await user.click(button("Create server"));
  await user.click(button("Save changes"));
  await screen.findByText(/Publication failed/);
  expect(writes).toEqual([transfer]);
  await user.click(button("Access"));
  await addGrant("3");
  await user.click(button("Next: Review"));
  expect(screen.getByText("Owner: Player (player)")).toBeTruthy();
  await user.click(button("Create server"));
  expect(screen.queryByText(/Changing ownership/)).toBeNull();
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes).toEqual([transfer, guestGrant]);
});

function openExistingAccess() {
  const user = userEvent.setup();
  const onClose = vi.fn();
  const onSaved = vi.fn();
  render(
    <ServerDrawer
      accessOnly
      server={{
        ...server,
        permissions: [Permission.ServerView],
        can_manage_access: true,
        owner_user_id: player.id,
      }}
      servers={[]}
      sparks={[]}
      embers={[]}
      s3Configured={false}
      onClose={onClose}
      onSaved={onSaved}
    />,
  );
  return { user, onClose, onSaved };
}

test("the current owner cannot be granted access before the ownership transfer", async () => {
  const requests = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url) => {
      if (url === "/api/v1/users")
        return Response.json([creator, player, guest]);
      if (url === "/api/v1/servers/game/access")
        return Response.json({ ...options, owner: player });
      if (url === "/api/v1/servers/game/owner")
        return Response.json({ ...options, owner: guest });
      throw new Error(`Unexpected request: ${String(url)}`);
    });
  const { user, onClose } = openExistingAccess();
  const owner = await screen.findByRole("combobox", { name: "Owner" });
  const subject = screen.getByRole("combobox", { name: "User" });
  await user.selectOptions(subject, "3");
  await user.selectOptions(owner, "3");
  expect(within(subject).queryByRole("option", { name: /Player/ })).toBeNull();
  expect(within(subject).queryByRole("option", { name: /Guest/ })).toBeNull();
  expect(button("Add access").hasAttribute("disabled")).toBe(true);
  expect(
    screen.getByText(
      /add Player .* as a collaborator.*save the ownership change first/i,
    ),
  ).toBeTruthy();
  await user.selectOptions(owner, "2");
  expect(screen.queryByText(/save the ownership change first/i)).toBeNull();
  expect(within(subject).getByRole("option", { name: /Guest/ })).toBeTruthy();
  await user.selectOptions(owner, "3");
  await user.click(button("Next: Review"));
  expect(screen.getByText("Owner: Guest (guest)")).toBeTruthy();
  await user.click(button("Save access"));
  await user.click(button("Save changes"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(
    requests.mock.calls.filter(([, init]) => init?.body).map(([url]) => url),
  ).toEqual(["/api/v1/servers/game/owner"]);
});

test("access-only retry uses the loaded owner rather than the admin session", async () => {
  let attempts = 0;
  const requests = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url, init) => {
      if (url === "/api/v1/users")
        return Response.json([creator, player, guest]);
      if (url === "/api/v1/servers/game/access") {
        if (++attempts === 1)
          return Response.json({ error: "Unavailable" }, { status: 503 });
        return Response.json({ ...options, owner: player });
      }
      if (
        url === "/api/v1/servers/game/access/grants" &&
        init?.method === "POST"
      )
        return new Response(null, { status: 204 });
      throw new Error(`Unexpected request: ${String(url)}`);
    });
  const { user, onClose, onSaved } = openExistingAccess();
  await user.click(await screen.findByRole("button", { name: "Retry" }));
  expect(
    screen.getByRole<HTMLSelectElement>("combobox", { name: "Owner" }).value,
  ).toBe("2");
  await user.selectOptions(screen.getByRole("combobox", { name: "User" }), "3");
  await user.click(button("Add access"));
  await user.click(button("Next: Review"));
  await user.click(button("Save access"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(onSaved).not.toHaveBeenCalled();
  expect(
    requests.mock.calls
      .filter(([, init]) => init?.body)
      .map(([url, init]) => [
        `${init?.method} ${String(url)}`,
        JSON.parse(String(init?.body)),
      ]),
  ).toEqual([guestGrant]);
});
