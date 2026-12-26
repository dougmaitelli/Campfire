import type { ComponentProps } from "react";
import { act, render, screen } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { BackupStorage, RuntimeState } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerDrawer } from "../../src/drawers/ServerDrawer";
import { SparkDrawer } from "../../src/drawers/SparkDrawer";
import { serverFixture } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({
    session: { user_id: 1, admin: false, permissions: [] },
  }),
}));
vi.mock("../../src/components/layout/BaseDialog", () => ({
  BaseDialog: ({ children }: ComponentProps<"dialog">) => (
    <dialog open>{children}</dialog>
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

const spark = {
  id: "node",
  name: "Node",
  description: "",
  game_address: "",
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 1024,
  port_allocations: [],
  disabled: false,
  connected: true,
  created_at: "2026-10-25",
};
const server = serverFixture({
  permissions: [Permission.ServerView],
  can_manage_access: true,
  status: RuntimeState.Stopped,
});
const users = [
  { id: 8, username: "alpha", name: "Alpha" },
  { id: 9, username: "bravo", name: "Bravo" },
];
const ember = {
  id: server.ember_id,
  schema: 2,
  name: "Game",
  description: "",
  images: { Default: server.image },
  startup: "./game",
  work_dir: "/home/container",
  user: "1000:1000",
  variables: [],
  required_ports: [],
};
const copy = {
  signal: new AbortController().signal,
  canCopy: true,
  canCopyFiles: true,
  filesIssue: null,
  server: { ...server, id: "source" },
  ember,
  policy: {
    storage: BackupStorage.Local,
    local_keep_last: 0,
    local_max_age_days: 0,
    remote_keep_last: 0,
    remote_max_age_days: 0,
  },
};
const finishLabels = {
  server: "Save access",
  spark: "Save changes",
  create: "Create server",
  copy: "Copy",
  newSpark: "Add Spark",
};
type Kind = keyof typeof finishLabels;
const button = (name: string) =>
  screen.getByRole<HTMLButtonElement>("button", { name });

async function openDrawer(
  kind: Kind,
  user: ReturnType<typeof userEvent.setup>,
  onClose: () => void,
) {
  const props = { onClose, onSaved: vi.fn() };
  if (kind === "spark" || kind === "newSpark") {
    const view = render(
      <SparkDrawer {...props} spark={kind === "spark" ? spark : null} />,
    );
    if (kind === "spark") await user.click(button("Access"));
    else {
      await user.type(screen.getByRole("textbox", { name: "Name" }), "Node");
      await user.click(button("Next: Resources & networking"));
      await user.click(button("Next: Access"));
    }
    return view;
  }
  const view = render(
    <ServerDrawer
      {...props}
      accessOnly={kind === "server"}
      copy={kind === "copy" ? copy : undefined}
      s3Configured={false}
      server={kind === "server" ? server : null}
      servers={kind === "copy" ? [copy.server] : []}
      sparks={[spark]}
      embers={[ember]}
    />,
  );
  if (kind !== "server") {
    await user.click(button("Next: Resources & ports"));
    await user.click(button("Next: Backups"));
    await user.click(button("Next: Access"));
  }
  return view;
}

async function partialSave(
  kind: Kind,
  {
    firstID = "11",
    firstFailure,
    currentID = 11,
    initialGrant = false,
    currentLevel,
    retry,
  }: {
    firstID?: string | null;
    firstFailure?: Error | Response;
    currentID?: number;
    initialGrant?: boolean;
    currentLevel?: number;
    retry?: Promise<Response> | Error;
  } = {},
) {
  const user = userEvent.setup();
  const onClose = vi.fn();
  const isSpark = kind === "spark" || kind === "newSpark";
  const subjects =
    kind === "copy"
      ? [...users, { id: 15, username: "delta", name: "Delta" }]
      : users;
  const endpoint = isSpark
    ? "/api/v1/sparks/node/access"
    : "/api/v1/servers/game/access";
  const alpha = {
    id: currentID,
    user_id: 8,
    username: "alpha",
    role_id: null,
    role_name: "",
    access_role_id: currentLevel ?? (isSpark ? 2 : 5),
    access_role: isSpark
      ? "Server creator"
      : currentLevel === 6
        ? "Viewer"
        : "Operator",
  };
  const writes: string[] = [];
  function retryResponse() {
    if (writes.length !== 3) return;
    if (retry instanceof Error) throw retry;
    return retry;
  }
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url, init) => {
      if (
        (url === "/api/v1/sparks/node" && init?.method === "PATCH") ||
        (url === "/api/v1/sparks" && init?.method === "POST")
      )
        return Response.json(spark);
      if (
        url === "/api/v1/servers" ||
        url === "/api/v1/servers/source/copy" ||
        url === "/api/v1/servers/game"
      )
        return Response.json(server);
      if (
        url === "/api/v1/servers/game/backup-policy" &&
        init?.method === "PUT"
      )
        return Response.json({ ...copy.policy, local_preset: "daily_3" });
      if (
        url === endpoint ||
        url === "/api/v1/provisioning/access" ||
        url === "/api/v1/sparks/access-options"
      )
        return Response.json({
          owner:
            url === endpoint
              ? { id: 1, username: "owner", name: "Owner" }
              : null,
          roles: [
            { id: 5, name: "Operator" },
            { id: 6, name: "Viewer" },
            { id: 7, name: "Maintainer" },
          ],
          subject_users: subjects,
          subject_roles: [],
          grants:
            writes.length === 0 || url !== endpoint
              ? initialGrant
                ? [{ ...alpha, access_role_id: 6, access_role: "Viewer" }]
                : []
              : [
                  ...(currentID ? [alpha] : []),
                  { ...alpha, id: 20, user_id: 10, username: "charlie" },
                ],
        });
      if (
        (url === `${endpoint}/grants` && init?.method === "POST") ||
        (url === `${endpoint}/grants/11` && init?.method === "PUT")
      ) {
        const body = JSON.parse(String(init.body)) as { username?: string };
        writes.push(
          init.method === "PUT" ? `PUT ${url}` : `POST ${body.username}`,
        );
        if (firstFailure && writes.length === 1) {
          if (firstFailure instanceof Error) throw firstFailure;
          return firstFailure;
        }
        if (!firstFailure && writes.length === 2)
          return Response.json({ error: "retry later" }, { status: 400 });
        const response = retryResponse();
        if (response) return response;
        if (init.method === "PUT") return new Response(null, { status: 204 });
        const id = body.username === "alpha" ? firstID : "12";
        return new Response(null, {
          status: 204,
          headers: id ? { "Campfire-Grant-ID": id } : {},
        });
      }
      if (init?.method === "DELETE") {
        writes.push(`DELETE ${String(url)}`);
        return retryResponse() ?? new Response(null, { status: 204 });
      }
      throw new Error(`Unexpected request: ${String(url)}`);
    });
  const view = await openDrawer(kind, user, onClose);
  for (const { username } of subjects) {
    const option = await screen.findByRole<HTMLOptionElement>("option", {
      name: new RegExp(username, "i"),
    });
    await user.selectOptions(option.parentElement!, option);
    await user.click(button("Add access"));
  }
  async function save() {
    await user.click(button("Next: Review"));
    await user.click(button(finishLabels[kind]));
  }
  await save();
  if (!firstFailure) await screen.findByText(/retry later/i);
  expect(onClose).not.toHaveBeenCalled();
  expect(writes).toEqual(
    firstFailure
      ? ["POST alpha"]
      : [
          initialGrant ? `PUT ${endpoint}/grants/11` : "POST alpha",
          "POST bravo",
        ],
  );
  if (kind !== "copy") await user.click(button("Access"));
  const remove = () =>
    screen.getAllByRole<HTMLButtonElement>("button", { name: "Remove" })[0]!;
  return {
    user,
    fetch,
    save,
    remove,
    onClose,
    writes,
    endpoint,
    unmount: view.unmount,
  };
}

async function editAlpha(user: UserEvent, level: string) {
  await user.selectOptions(screen.getByRole("combobox", { name: "User" }), "8");
  await user.selectOptions(
    screen.getByRole("combobox", { name: "Server access role" }),
    level,
  );
  await user.click(button("Add access"));
}

async function reloadForReview(
  drawer: Awaited<ReturnType<typeof partialSave>>,
) {
  const { user, fetch, endpoint, onClose } = drawer;
  expect(screen.queryAllByRole("button", { name: "Remove" })).toHaveLength(0);
  expect(
    screen.getAllByText(/^Access changed.*review the current grants/i).length,
  ).toBeGreaterThan(0);
  fetch.mockClear();
  await user.click(button("Retry"));
  expect(
    fetch.mock.calls.map(([url, init]) => [init?.method ?? "GET", url]),
  ).toEqual([["GET", endpoint]]);
  expect(screen.getAllByRole("button", { name: "Remove" })).toHaveLength(2);
  expect(screen.getByText(/charlie/)).toBeTruthy();
  expect(onClose).not.toHaveBeenCalled();
}

async function reviewAfterAmbiguousCreate(
  kind: "server" | "spark",
  firstFailure: Error | Response,
  currentID: number,
) {
  const drawer = await partialSave(kind, { firstFailure, currentID });
  await reloadForReview(drawer);
  expect(drawer.writes).toEqual(["POST alpha"]);
  return drawer;
}

for (const kind of ["server", "spark"] as const) {
  const operations = kind === "server" ? ["update", "delete"] : ["delete"];
  for (const operation of operations) {
    test.each(["lost response", 200, 408, 412, 503] as const)(
      `${kind} requires fresh review after an ambiguous or stale grant ${operation} (%s)`,
      async (status) => {
        const drawer = await partialSave(kind, {
          retry:
            status === "lost response"
              ? new TypeError("Failed to fetch")
              : Promise.resolve(
                  Response.json({ error: "retry later" }, { status }),
                ),
        });
        const { user, remove, save, writes, fetch } = drawer;
        if (operation === "delete") {
          await user.click(remove()); // persisted alpha
          await user.click(remove()); // unsaved bravo
        } else {
          await editAlpha(user, "6");
          await user.click(remove()); // unsaved bravo
        }
        await save();
        expect(writes.slice(2)).toEqual([
          operation === "delete"
            ? `DELETE ${drawer.endpoint}/grants/11`
            : `PUT ${drawer.endpoint}/grants/11`,
        ]);
        fetch.mockClear();
        await user.click(button(finishLabels[kind]));
        expect(fetch).not.toHaveBeenCalled();
        await user.click(button("Access"));
        await reloadForReview(drawer);
        await save();
        expect(drawer.onClose).toHaveBeenCalledOnce();
        expect(writes).toHaveLength(3);
      },
    );
  }
  test.each([
    [403, "{"],
    [404, "{"],
    [404, "{}"],
    [404, "null"],
    [404, '{"code":"unknown"}'],
  ] as const)(
    `${kind} cannot replay on unreadable denial %s (%s)`,
    async (status, body) => {
      const drawer = await partialSave(kind, {
        retry: Promise.resolve(new Response(body, { status })),
      });
      const { user, fetch, remove, save, writes } = drawer;
      await user.click(remove());
      await save();
      expect(writes.slice(2)).toEqual(["POST bravo"]);
      fetch.mockClear();
      await user.click(button(finishLabels[kind]));
      expect(writes.slice(2)).toEqual(["POST bravo"]);
      expect(fetch).not.toHaveBeenCalled();
      await user.click(button("Access"));
      await reloadForReview(drawer);
      await save();
      expect(drawer.onClose).toHaveBeenCalledOnce();
      expect(writes.slice(2)).toEqual(["POST bravo"]);
    },
  );
  test(`${kind} requires fresh review after losing a new grant response`, async () => {
    const { writes, onClose, save } = await reviewAfterAmbiguousCreate(
      kind,
      new TypeError("Failed to fetch"),
      19,
    );
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes).toEqual(["POST alpha"]);
  });
  test.each([200, 408, 500, 502, 503, 504])(
    `${kind} requires fresh review before removal after a new grant returns HTTP %i`,
    async (status) => {
      const response =
        status === 503
          ? Response.json({ error: "retry later" }, { status })
          : new Response(null, { status });
      const { user, remove, save, writes, endpoint, onClose } =
        await reviewAfterAmbiguousCreate(kind, response, 11);
      await user.click(remove());
      await save();
      expect(onClose).toHaveBeenCalledOnce();
      expect(writes).toEqual(["POST alpha", `DELETE ${endpoint}/grants/11`]);
    },
  );
  test.each([19, 0])(
    `${kind} requires review if a retained grant changed identity (current ID %i)`,
    async (currentID) => {
      const { user, save, writes, onClose } = await partialSave(kind, {
        currentID,
        ...(kind === "server" && { currentLevel: 6 }),
      });
      await save();
      expect(writes.slice(2)).toEqual([]);
      expect(onClose).not.toHaveBeenCalled();
      expect(screen.getByRole("alert").textContent).toMatch(/review/i);
      await user.click(button("Access"));
      expect(screen.queryAllByRole("button", { name: "Remove" })).toHaveLength(
        0,
      );
      await user.click(button("Retry"));
      expect(screen.getByText(/charlie/)).toBeTruthy();
    },
  );

  test(`${kind} requires a reload if a grant changes between preflight and write`, async () => {
    const { user, remove, save, writes, onClose } = await partialSave(kind, {
      retry: Promise.resolve(
        Response.json(
          { code: "access.conflict", error: "Conflict" },
          { status: 409 },
        ),
      ),
    });
    await user.click(remove());
    await save();
    await user.click(button(finishLabels[kind]));
    expect(writes.slice(2)).toEqual(["POST bravo"]);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("alert").textContent).toMatch(/review/i);
  });
  test(`${kind} retry adds the outstanding grant before removing only the committed grant`, async () => {
    const { user, remove, save, onClose, writes, endpoint } =
      await partialSave(kind);
    await user.click(remove());
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes.slice(2)).toEqual([
      "POST bravo",
      `DELETE ${endpoint}/grants/11`,
    ]);
  });
  test(`${kind} retry never deletes a replacement with the same subject and level`, async () => {
    const { user, remove, save, onClose, writes } = await partialSave(kind, {
      currentID: 19,
    });
    await user.click(remove());
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes.slice(2)).toEqual(["POST bravo"]);
  });
}

test.each([false, true])(
  "retry preserves a downgrade after a confirmed write (existing grant: %s)",
  async (initialGrant) => {
    const { save, writes, onClose } = await partialSave("server", {
      currentLevel: 6,
      initialGrant,
    });
    await save();
    expect(writes.slice(2)).toEqual(["POST bravo"]);
    expect(onClose).toHaveBeenCalledOnce();
  },
);

test.each(["edit", "remove"] as const)(
  "a concurrent downgrade blocks a stale %s before any further writes",
  async (operation) => {
    const { user, remove, save, writes, onClose } = await partialSave(
      "server",
      {
        currentLevel: 6,
      },
    );
    if (operation === "remove") await user.click(remove());
    else await editAlpha(user, "7");
    await save();
    expect(writes.slice(2)).toEqual([]);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("alert").textContent).toMatch(/review/i);
  },
);

test.each([false, true])(
  "editing a confirmed grant keeps the original level across edits (remove first: %s)",
  async (removeFirst) => {
    const { user, remove, fetch, save, onClose } = await partialSave("server");
    if (removeFirst) await user.click(remove());
    await editAlpha(user, "6");
    await editAlpha(user, "7");
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    const [url, init] = fetch.mock.calls.at(-1)!;
    expect(url).toBe("/api/v1/servers/game/access/grants/11");
    expect(init?.method).toBe("PUT");
    expect(new Headers(init?.headers).get("If-Match")).toBe('"5"');
    expect(JSON.parse(String(init?.body))).toEqual({ access_role_id: 7 });
  },
);

test("a removal checks the original level even after an unsaved edit", async () => {
  const { user, fetch, remove, save, writes, endpoint } = await partialSave(
    "server",
    { retry: Promise.resolve(new Response(null, { status: 412 })) },
  );
  await editAlpha(user, "6");
  await user.click(remove()); // unsaved bravo
  await user.click(remove()); // edited alpha
  await save();
  expect(writes.slice(2)).toEqual([`DELETE ${endpoint}/grants/11`]);
  const headers = new Headers(fetch.mock.calls.at(-1)?.[1]?.headers);
  expect(headers.get("If-Match")).toBe('"5"');
  expect(screen.getByRole("alert").textContent).toMatch(/review/i);
});

test.each([
  [403, "lost body"],
  [404, "lost body"],
  [404, "{}"],
] as const)(
  "server cannot replay on unreadable denial %i during grant preflight (%s)",
  async (status, payload) => {
    const drawer = await partialSave("server");
    const { user, fetch, remove, save, writes, endpoint } = drawer;
    await user.click(remove());
    const body =
      payload === "lost body"
        ? new ReadableStream({
            start(controller) {
              controller.error(new TypeError("Connection lost"));
            },
          })
        : payload;
    fetch.mockClear().mockResolvedValueOnce(new Response(body, { status }));
    await save();
    expect(
      fetch.mock.calls.map(([url, init]) => [init?.method ?? "GET", url]),
    ).toEqual([["GET", endpoint]]);
    expect(screen.getByRole("alert").textContent).toMatch(
      status === 403 ? /permissions changed/i : /review/i,
    );
    fetch.mockClear();
    await user.click(button("Save access"));
    expect(fetch).not.toHaveBeenCalled();
    await user.click(button("Access"));
    await reloadForReview(drawer);
    await save();
    expect(drawer.onClose).toHaveBeenCalledOnce();
    expect(writes.slice(2)).toEqual([]);
  },
);

test("a coded missing access record still allows an ordinary retry", async () => {
  const { user, remove, save, onClose, writes, endpoint } = await partialSave(
    "server",
    {
      retry: Promise.resolve(
        Response.json(
          { code: "access.not_found", error: "Record missing" },
          { status: 404 },
        ),
      ),
    },
  );
  await user.click(remove());
  await save();
  expect(screen.getByRole("alert").textContent).toMatch(/Record missing/i);
  await user.click(button("Save access"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes.slice(2)).toEqual([
    "POST bravo",
    "POST bravo",
    `DELETE ${endpoint}/grants/11`,
  ]);
});

for (const kind of ["server", "spark", "create", "copy"] as const) {
  test(`${kind} closing during the retry addition cancels subsequent writes`, async () => {
    const retry = Promise.withResolvers<Response>();
    const { user, remove, save, unmount, onClose, writes } = await partialSave(
      kind,
      { retry: retry.promise },
    );
    if (kind === "copy") await user.click(button("Try again"));
    else {
      await user.click(remove());
      await save();
    }
    expect(writes.slice(2)).toEqual(["POST bravo"]);
    unmount();
    await act(async () =>
      retry.resolve(
        new Response(null, {
          status: 204,
          headers: { "Campfire-Grant-ID": "12" },
        }),
      ),
    );
    expect(writes.slice(2)).toEqual(["POST bravo"]);
    expect(onClose).not.toHaveBeenCalled();
  });
}

test.each([
  ["server", "grant", 403],
  ["spark", "main", 403],
  ["spark", "grant", 403],
  ["spark", "main", "spark.not_found"],
  ["spark", "grant", "spark.not_found"],
  ["newSpark", "grant", 403],
  ["create", "main", 403],
  ["create", "saved permissions", "revoked"],
  ["create", "grant", 403],
] as const)(
  "%s discards edits on a %s denial and reloads persisted access on regrant (%s)",
  async (kind, stage, code) => {
    const denied =
      code === "spark.not_found"
        ? Response.json({ code, error: "Spark not found" }, { status: 404 })
        : Response.json({ error: "Forbidden" }, { status: 403 });
    const { user, fetch, remove, save, writes, onClose, endpoint } =
      await partialSave(
        kind,
        stage === "grant" ? { retry: Promise.resolve(denied) } : {},
      );
    await user.click(remove());
    if (stage === "main") fetch.mockResolvedValueOnce(denied);
    if (stage === "saved permissions")
      fetch.mockResolvedValueOnce(
        Response.json({ ...server, can_manage_access: false }),
      );
    await save();
    const expected = stage === "grant" ? ["POST bravo"] : [];
    expect(writes.slice(2)).toEqual(expected);
    expect(onClose).not.toHaveBeenCalled();
    fetch.mockClear();
    await user.click(button(finishLabels[kind]));
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([]);
    await user.click(button("Access"));
    await user.click(button("Retry"));
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([endpoint]);
    expect(screen.getAllByRole("button", { name: "Remove" })).toHaveLength(2);
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes.slice(2)).toEqual(expected);
  },
);

test("create retry discards revoked access even when the backup policy then fails", async () => {
  const { user, fetch, remove, save, writes, onClose, endpoint } =
    await partialSave("create");
  await user.click(remove());
  await user.click(button("Backups"));
  await user.selectOptions(
    screen.getByRole("combobox", { name: "Local retention" }),
    "daily_3",
  );
  await user.click(button("Next: Access"));
  fetch.mockClear();
  fetch
    .mockResolvedValueOnce(
      Response.json({ ...server, can_manage_access: false }),
    )
    .mockResolvedValueOnce(
      Response.json({ error: "Policy unavailable" }, { status: 503 }),
    );
  await save();
  await user.click(button("Save changes"));
  expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
    ["PUT", "/api/v1/servers/game"],
    ["PUT", "/api/v1/servers/game/backup-policy"],
  ]);
  expect(screen.getByRole("alert").textContent).toMatch(/policy unavailable/i);
  fetch.mockClear();
  await user.click(button("Create server"));
  const confirm = screen.queryByRole("button", { name: "Save changes" });
  if (confirm) await user.click(confirm);
  expect(writes.slice(2)).toEqual([]);
  expect(onClose).not.toHaveBeenCalled();
  expect(fetch.mock.calls).toHaveLength(0);
  await user.click(button("Access"));
  await user.click(button("Retry"));
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([endpoint]);
  expect(screen.getAllByRole("button", { name: "Remove" })).toHaveLength(2);
  await save();
  await user.click(button("Save changes"));
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes.slice(2)).toEqual([]);
});

test("a completed copy cannot replay grants after denial", async () => {
  const { user, writes, onClose } = await partialSave("copy", {
    retry: Promise.resolve(
      Response.json({ error: "Forbidden" }, { status: 403 }),
    ),
  });
  await user.click(button("Try again"));
  await user.click(button("Try again"));
  expect(writes.slice(2)).toEqual(["POST bravo"]);
  expect(onClose).not.toHaveBeenCalled();
});

test.each([null, "1e1", "9007199254740993"])(
  "a 204 with grant ID %s requires fresh review before removal",
  async (id) => {
    const { remove, user, writes, onClose, save } = await partialSave(
      "server",
      { firstID: id },
    );
    expect(remove().disabled).toBe(true);
    expect(screen.getByText(/reopen.*remove/i)).toBeTruthy();
    await user.click(remove());
    await save();
    expect(onClose).toHaveBeenCalledOnce();
    expect(writes.slice(2)).toEqual(["POST bravo"]);
  },
);
