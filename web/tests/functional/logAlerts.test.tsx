/// <reference lib="es2024.promise" />
import {
  LogPhase,
  LogSeverity,
  LogAction,
} from "../../src/contracts/logAlerts";
import type { ComponentProps } from "react";
import { NetworkProtocol, RuntimeState } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ServerLogAlerts } from "../../src/components/servers/ServerLogAlerts";
import { listLogAlerts, dismissLogAlert } from "../../src/api/logAlerts";
import type { Server } from "../../src/api/servers";
import type { DetectedLogAlert } from "../../src/contracts/logAlerts";
import { ServerOperationsPage } from "../../src/pages/ServerOperationsPage";
import { API_READ_TIMEOUT_MS } from "../../src/api/client";
import { runtimeStatus, serverFixture } from "../fixtures";

vi.mock("../../src/api/logAlerts", () => ({
  listLogAlerts: vi.fn(),
  dismissLogAlert: vi.fn(),
}));

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));
vi.mock("../../src/hooks/useMonitoring", () => ({
  useMonitoring: () => ({ snapshot: null, elapsed: 0 }),
}));
vi.mock("../../src/components/servers/ServerActivity", () => ({
  ServerActivity: () => null,
}));
const runtime = { busy: false };
vi.mock("../../src/hooks/useServerRuntime", () => ({
  useServerRuntime: () => ({
    statuses: {
      game: runtimeStatus({ server_id: "game", busy: runtime.busy }),
    },
  }),
}));
vi.mock("../../src/components/layout/BaseDialog", () => ({
  BaseDialog: ({
    children,
    heading,
  }: ComponentProps<"dialog"> & { heading?: string }) => (
    <dialog open aria-label={heading}>
      {children}
    </dialog>
  ),
}));
vi.mock("../../src/components/forms/Select", () => ({
  Select: ({
    onValueChange,
    ...props
  }: ComponentProps<"select"> & {
    onValueChange: (value: string) => void;
  }) => <select {...props} onChange={(e) => onValueChange(e.target.value)} />,
}));

const alert: DetectedLogAlert = {
  id: "a".repeat(64),
  rule_key: "b".repeat(64),
  execution_id: "c".repeat(64),
  phase: LogPhase.Runtime,
  title: "EULA requires acceptance",
  message: "Review the EULA before changing eula.txt.",
  severity: LogSeverity.Error,
  detected_at: 1792670400,
  line: "You need to agree to the EULA",
  action: { type: LogAction.OpenFile, path: "eula.txt" },
};

function server(permissions: Server["permissions"]): Server {
  return serverFixture({
    id: "game",
    name: "Game",
    disk_mb: 0,
    permissions,
    status: RuntimeState.Running,
    created_at: "2026-10-22",
  });
}

beforeEach(() => {
  vi.mocked(listLogAlerts).mockResolvedValue([alert]);
  vi.mocked(dismissLogAlert).mockResolvedValue();
});

test("an issue exposes guidance, evidence and only authorized actions", async () => {
  render(
    <ServerLogAlerts
      server={server([Permission.ServerView])}
      busy={false}
      onOpenSettings={vi.fn()}
    />,
  );
  await screen.findByText(alert.title);
  expect(screen.getByText(alert.message)).toBeDefined();
  expect(screen.queryByText("Matched console output")).toBeNull();
  expect(screen.queryByRole("link", { name: "Open eula.txt" })).toBeNull();
  expect(screen.queryByRole("link", { name: "View console" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Dismiss" })).toBeNull();
});

test("authorized users can inspect evidence, navigate to the file and dismiss a detection", async () => {
  const user = userEvent.setup();
  render(
    <ServerLogAlerts
      server={server([
        Permission.ServerView,
        Permission.ServerOperate,
        Permission.ServerConsoleRead,
        Permission.ServerFilesRead,
      ])}
      busy={false}
      onOpenSettings={vi.fn()}
    />,
  );
  await screen.findByText(alert.title);
  expect(
    screen.getByRole("link", { name: "Open eula.txt" }).getAttribute("href"),
  ).toBe("#servers/game/files/eula.txt");
  await user.click(screen.getByText("Matched console output"));
  expect(screen.getByText(alert.line!)).toBeDefined();
  vi.mocked(listLogAlerts).mockResolvedValue([]);
  await user.click(screen.getByRole("button", { name: "Dismiss" }));
  await waitFor(() => expect(screen.queryByText(alert.title)).toBeNull());
  expect(dismissLogAlert).toHaveBeenCalledWith("game", alert.id);
});

test("an empty issue list adds no empty panel", async () => {
  vi.mocked(listLogAlerts).mockResolvedValue([]);
  render(
    <ServerLogAlerts
      server={server([Permission.ServerView])}
      busy={false}
      onOpenSettings={vi.fn()}
    />,
  );
  await waitFor(() => expect(listLogAlerts).toHaveBeenCalled());
  expect(screen.queryByRole("region", { name: "Needs attention" })).toBeNull();
});

const port = {
  bind_ip: "0.0.0.0",
  container_port: 25565,
  host_port: 25565,
  protocol: NetworkProtocol.TCP,
};
const configurable = {
  ...server([
    Permission.ServerView,
    Permission.ServerConsoleRead,
    Permission.ServerOperate,
    Permission.ServerConfigure,
  ]),
  ports: [port],
};
const editorURL = "/api/v1/servers/game/editor";
const fleetURL = "/api/v1/servers";

function editorResponse() {
  return Response.json({
    ember_configuration: configurable,
    s3_available: false,
    sparks: [
      {
        id: configurable.spark_id,
        name: "Editor Spark",
        port_allocations: [{ ...port, start: 25565, end: 25567 }],
      },
    ],
    embers: [
      {
        id: configurable.ember_id,
        name: "Editor Ember",
        images: { Default: configurable.image },
        required_ports: [{ container: 25565, protocol: port.protocol }],
      },
    ],
  });
}

const accessURL = "/api/v1/servers/game/access";
const grant = {
  id: 7,
  user_id: 2,
  username: "guest",
  role_id: null,
  role_name: "",
  access_role_id: 3,
  access_role: "Viewer",
};
const discordURL = "/api/v1/servers/game/integrations/discord";
async function openPage(current: Server, busy = false, withDiscord = false) {
  runtime.busy = busy;
  vi.mocked(listLogAlerts).mockResolvedValue([
    { ...alert, action: { type: LogAction.ServerSettings } },
  ]);
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (url) => {
      switch (url) {
        case "/api/v1/servers/game":
          return Response.json(current);
        case fleetURL:
          return Response.json([
            { ...current, name: "Fresh from fleet" },
            { ...current, id: "other", ports: [{ ...port, host_port: 25566 }] },
          ]);
        case editorURL:
          return editorResponse();
        case "/api/v1/servers/game/backup-policy":
          return Response.json({
            policy: {
              storage: "local",
              local_keep_last: 1,
              local_max_age_days: 0,
              remote_keep_last: 0,
              remote_max_age_days: 0,
            },
            s3_available: false,
          });
        case discordURL:
          return Response.json(
            withDiscord
              ? {
                  configured: true,
                  available: true,
                  sources: [],
                  connections: [
                    {
                      id: "community",
                      provider: "discord",
                      name: "Community",
                      enabled: true,
                    },
                  ],
                  items: [
                    {
                      id: "existing",
                      integration_id: "community",
                      enabled: true,
                      channel_id: "400",
                      subscriptions: [],
                      card: { enabled: false, fields: [] },
                      card_status: {
                        state: "disabled",
                        error: "",
                        next_attempt_at: 0,
                        can_retry: false,
                      },
                    },
                  ],
                }
              : { items: [], connections: [] },
          );
        case `${discordURL}/channels?integration_id=community`:
          return Response.json([
            { id: "400", name: "public", available: true, missing: [] },
          ]);
        case `${accessURL}/grants/7`:
          return new Response(null, { status: 204 });
        case accessURL:
          return Response.json({
            owner: null,
            grants: [grant],
            roles: [],
            subject_users: [],
            subject_roles: [],
          });
        default:
          throw new Error(`Unexpected request: ${String(url)}`);
      }
    });
  await act(async () => {
    render(<ServerOperationsPage serverID="game" tab="activity" />);
  });
  return fetch;
}

function editFromMenu() {
  const menu = screen.getByRole("menu", { hidden: true });
  menu.removeAttribute("popover");
  Object.assign(menu, { hidePopover: vi.fn() });
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit server" }));
}
const settings = () =>
  screen.getByRole<HTMLButtonElement>("button", { name: "Server settings" });

afterEach(() => {
  vi.useRealTimers();
});

test("polling away the final alert and refreshing metadata preserves the editor draft", async () => {
  vi.useFakeTimers();
  const current = { ...configurable };
  const fetch = await openPage(current);
  const pending = Promise.withResolvers<Response>();
  fetch.mockReturnValueOnce(pending.promise);
  fireEvent.click(settings());
  current.name = "Changed during load";
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(screen.getByRole("heading", { name: current.name })).toBeDefined();
  await act(async () => pending.resolve(editorResponse()));
  const name = () => screen.getByLabelText<HTMLInputElement>("Server name");
  expect(name().value).toBe("Game");
  fireEvent.change(name(), { target: { value: "unsaved change" } });
  vi.mocked(listLogAlerts).mockResolvedValue([]);
  current.name = "Live name";
  runtime.busy = true;
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(screen.getByRole("heading", { name: "Live name" })).toBeDefined();
  expect(screen.queryByRole("region", { name: "Needs attention" })).toBeNull();
  expect(name().value).toBe("unsaved change");
  expect(
    screen.getByLabelText<HTMLInputElement>("Enable game integration").disabled,
  ).toBe(true);
  expect(fetch.mock.calls.filter(([url]) => url === editorURL)).toHaveLength(1);
  expect(fetch).not.toHaveBeenCalledWith(fleetURL, expect.anything());
});

test.each(["configure", "access"])(
  "revoking %s closes the editor and restoring permission does not reopen it",
  async (mode) => {
    vi.useFakeTimers();
    const initial =
      mode === "configure"
        ? { ...configurable, can_manage_access: false }
        : { ...server([Permission.ServerView]), can_manage_access: true };
    const current = { ...initial };
    await openPage(current);
    await act(async () => {
      if (mode === "configure") fireEvent.click(settings());
      else editFromMenu();
    });
    if (mode === "configure") {
      fireEvent.change(screen.getByLabelText("Server name"), {
        target: { value: "Unsaved draft" },
      });
    } else {
      expect(screen.getByText("Edit server access")).toBeDefined();
    }

    current.permissions = [Permission.ServerView];
    current.can_manage_access = false;
    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Server settings" }),
    ).toBeNull();
    expect(
      screen.queryByRole("menuitem", { name: "Edit server", hidden: true }),
    ).toBeNull();

    Object.assign(current, initial);
    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(screen.queryByRole("dialog")).toBeNull();
    await act(async () => editFromMenu());
    if (mode === "configure")
      expect(screen.getByDisplayValue("Fresh from fleet")).toBeDefined();
    else expect(screen.getByText("Edit server access")).toBeDefined();
  },
);

test("a poll that finishes after a save can revoke a replacement editor without reverting the rename", async () => {
  vi.useFakeTimers();
  const fetch = await openPage(configurable);
  await act(async () => {
    fireEvent.click(settings());
  });
  fireEvent.change(screen.getByLabelText("Server name"), {
    target: { value: "Renamed game" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  const pending = Promise.withResolvers<Response>();
  fetch.mockReturnValueOnce(pending.promise);
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(fetch.mock.calls.at(-1)?.[0]).toBe("/api/v1/servers/game");
  fetch.mockResolvedValueOnce(
    Response.json({ ...configurable, name: "Renamed game" }),
  );
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  });
  expect(screen.queryByRole("dialog")).toBeNull();
  await act(async () => {
    fireEvent.click(settings());
  });
  expect(screen.getByDisplayValue("Renamed game")).toBeDefined();
  await act(async () =>
    pending.resolve(Response.json(server([Permission.ServerView]))),
  );
  expect(screen.getByRole("heading", { name: "Renamed game" })).toBeDefined();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("button", { name: "Server settings" })).toBeNull();
});

test("losing access management removes the Access step but keeps the configuration draft", async () => {
  vi.useFakeTimers();
  const current = { ...configurable, can_manage_access: true };
  const fetch = await openPage(current);
  await act(async () => editFromMenu());
  fireEvent.change(screen.getByLabelText("Server name"), {
    target: { value: "My draft" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Access" }));
  current.can_manage_access = false;
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(screen.queryByRole("button", { name: "Access" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "General" }));
  expect(screen.getByDisplayValue("My draft")).toBeDefined();
  expect(fetch.mock.calls.filter(([url]) => url === fleetURL)).toHaveLength(1);
});

async function reviewGrantRemoval(withDiscord = false) {
  vi.useFakeTimers();
  const current = { ...configurable, can_manage_access: true };
  const fetch = await openPage(current, false, withDiscord);
  await act(async () => {
    fireEvent.click(settings());
  });
  fireEvent.change(screen.getByLabelText("Server name"), {
    target: { value: "Saved draft" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Access" }));
  fireEvent.click(screen.getByRole("button", { name: "Remove" }));
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  return { current, fetch };
}

test.each([
  "none",
  "before save",
  "restored before save",
  "during save",
  "save response",
  "grant read",
])("saving edited access respects revocation: %s", async (revoked) => {
  const { current, fetch } = await reviewGrantRemoval();
  async function revoke() {
    current.can_manage_access = false;
    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(screen.queryByRole("button", { name: "Access" })).toBeNull();
  }
  if (revoked === "before save") await revoke();
  if (revoked === "restored before save") {
    await revoke();
    current.can_manage_access = true;
    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(screen.getByRole("button", { name: "Access" })).toBeDefined();
    expect(screen.getByRole("dialog").textContent).toContain("guest");
  }
  const pending = Promise.withResolvers<Response>();
  const saved = Response.json({
    ...current,
    name: "Saved draft",
    can_manage_access: current.can_manage_access && revoked !== "save response",
  });
  fetch.mockReturnValueOnce(
    revoked === "during save" ? pending.promise : Promise.resolve(saved),
  );
  if (revoked === "grant read") fetch.mockReturnValueOnce(pending.promise);
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  });
  if (revoked === "during save" || revoked === "grant read") {
    expect(fetch.mock.calls.at(-1)?.[0]).toBe(
      revoked === "grant read" ? accessURL : "/api/v1/servers/game",
    );
    const signal = fetch.mock.calls.at(-1)?.[1]?.signal;
    await revoke();
    if (revoked === "grant read") expect(signal?.aborted).toBe(true);
    await act(async () =>
      pending.resolve(
        revoked === "grant read" ? Response.json({ grants: [grant] }) : saved,
      ),
    );
  }
  expect(
    fetch.mock.calls
      .filter(([url]) => String(url).startsWith(`${accessURL}/`))
      .map(([url, init]) => [url, init?.method]),
  ).toEqual(revoked === "none" ? [[`${accessURL}/grants/7`, "DELETE"]] : []);
  expect(screen.getByRole("heading", { name: "Saved draft" })).toBeDefined();
  if (["during save", "save response", "grant read"].includes(revoked)) {
    expect(
      screen.getByText(/Server saved. Your permissions changed/),
    ).toBeDefined();
    expect(screen.queryByRole("button", { name: "Access" })).toBeNull();
  } else expect(screen.queryByRole("dialog")).toBeNull();
});

test.each([
  ["preflight", 403],
  ["mutation", 403],
  ["mutation", 400],
  ["mutation", 503],
  ["preflight", 503],
] as const)(
  "access %s returning %i after configuration was saved",
  async (step, status) => {
    const { current, fetch } = await reviewGrantRemoval();
    current.name = "Saved draft";
    fetch.mockResolvedValueOnce(Response.json(current));
    if (status === 403) current.can_manage_access = false;
    if (step === "mutation")
      fetch.mockResolvedValueOnce(Response.json({ grants: [grant] }));
    fetch.mockResolvedValueOnce(Response.json({ error: "Failed" }, { status }));
    const submit = () =>
      act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      });
    await submit();
    expect(fetch.mock.calls.at(-1)?.[0]).toBe(
      step === "mutation" ? `${accessURL}/grants/7` : accessURL,
    );
    expect(screen.getByRole("heading", { name: current.name })).toBeDefined();
    fetch.mockClear();
    if (status === 403) {
      expect(screen.queryByRole("button", { name: "Access" })).toBeNull();
      expect(
        screen.getByText(/Server saved. Your permissions changed/),
      ).toBeDefined();
      // The next metadata poll restores ownership. Reload grants, not the removal.
      current.can_manage_access = true;
      await act(() => vi.advanceTimersByTimeAsync(10000));
      expect(fetch).toHaveBeenCalledWith(accessURL, expect.anything());
      expect(screen.getByRole("dialog").textContent).toContain("guest");
    } else if (step === "mutation" && status === 503) {
      await submit();
      expect(fetch).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole("button", { name: "Access" }));
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      });
      expect(
        fetch.mock.calls.map(([url, init]) => [init?.method ?? "GET", url]),
      ).toEqual([["GET", accessURL]]);
      expect(screen.getByRole("dialog").textContent).toContain("guest");
      fireEvent.click(screen.getByRole("button", { name: "Remove" }));
      fireEvent.click(screen.getByRole("button", { name: "Review" }));
    }
    expect(screen.getByRole("button", { name: "Access" })).toBeDefined();
    await submit();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(
      fetch.mock.calls
        .filter(([url]) => String(url).startsWith(`${accessURL}/`))
        .map(([url, init]) => [url, init?.method]),
    ).toEqual(status === 403 ? [] : [[`${accessURL}/grants/7`, "DELETE"]]);
  },
);

test.each([
  ["configure", "load"],
  ["configure", "PUT"],
  ["configure", "preflight"],
  ["configure", "mutation"],
  ["access", "load"],
  ["access", "preflight"],
  ["access", "mutation"],
] as const)(
  "%s editor discards its draft on a %s 404 even if view returns before polling",
  async (mode, step) => {
    vi.useFakeTimers();
    const current = {
      ...(mode === "configure"
        ? configurable
        : server([Permission.ServerView])),
      can_manage_access: true,
    };
    const fetch = await openPage(current);
    const open = () =>
      act(async () => {
        if (mode === "configure") fireEvent.click(settings());
        else editFromMenu();
      });
    const submit = () =>
      act(async () => {
        const name = mode === "configure" ? "Save changes" : "Save access";
        fireEvent.click(screen.getByRole("button", { name }));
      });
    const pending = Promise.withResolvers<Response>();
    if (step !== "load") {
      await open();
      if (mode === "configure")
        fireEvent.click(screen.getByRole("button", { name: "Access" }));
      fireEvent.click(screen.getByRole("button", { name: "Remove" }));
      fireEvent.click(screen.getByRole("button", { name: "Review" }));
      // Hold a metadata read that started before the denial.
      fetch.mockReturnValueOnce(pending.promise);
      await act(() => vi.advanceTimersByTimeAsync(10000));
    }
    const respond = fetch.getMockImplementation()!;
    const deniedURL =
      step === "PUT"
        ? "/api/v1/servers/game"
        : step === "mutation"
          ? `${accessURL}/grants/7`
          : accessURL;
    fetch.mockImplementation(async (url, init) =>
      url === deniedURL ? hiddenServer() : respond(url, init),
    );
    if (step === "load") await open();
    else await submit();
    expect(fetch).toHaveBeenCalledWith(deniedURL, expect.anything());
    fetch.mockImplementation(respond);
    fetch.mockClear();
    expect(screen.queryByRole("dialog")).toBeNull();
    if (step !== "load")
      await act(async () => pending.resolve(Response.json(current)));
    expect(screen.getByRole("alert").textContent).toContain("Server not found");
    expect(
      screen.queryByRole("button", { name: "Server settings" }),
    ).toBeNull();
    expect(
      screen.queryByRole("menuitem", { name: "Edit server", hidden: true }),
    ).toBeNull();

    await act(() => vi.advanceTimersByTimeAsync(10000));
    expect(screen.queryByRole("dialog")).toBeNull();
    await open();
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    expect(screen.getByRole("dialog").textContent).toContain("guest");
    await submit();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(fetch).not.toHaveBeenCalledWith(
      `${accessURL}/grants/7`,
      expect.anything(),
    );
  },
);

function hiddenServer() {
  return Response.json(
    { code: "server.not_found", error: "Server not found" },
    { status: 404 },
  );
}

test("a missing Ember preserves the server draft for correction", async () => {
  const { fetch } = await reviewGrantRemoval();
  fetch.mockResolvedValueOnce(
    Response.json(
      { code: "ember.not_found", error: "Ember not found" },
      { status: 404 },
    ),
  );
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  });
  expect(fetch.mock.calls.at(-1)?.[1]?.method).toBe("PUT");
  expect(screen.getByRole("dialog").textContent).toContain("Ember not found");
  fireEvent.click(screen.getByRole("button", { name: "General" }));
  expect(screen.getByDisplayValue("Saved draft")).toBeDefined();
});

test("losing server visibility during the policy write discards pending grant changes", async () => {
  const { fetch, current } = await reviewGrantRemoval();
  fireEvent.click(screen.getByRole("button", { name: "Backups" }));
  fireEvent.change(screen.getByLabelText("Local copies to keep"), {
    target: { value: "4" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  const confirm = screen.getByRole("dialog", { name: "Save server changes?" });
  fetch
    .mockResolvedValueOnce(Response.json({ ...current, name: "Saved draft" }))
    .mockResolvedValueOnce(hiddenServer());
  await act(async () => {
    fireEvent.click(
      within(confirm).getByRole("button", { name: "Save changes" }),
    );
  });
  expect(fetch.mock.calls.at(-1)?.[0]).toBe(
    "/api/v1/servers/game/backup-policy",
  );
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("alert").textContent).toContain("Server not found");
  await act(() => vi.advanceTimersByTimeAsync(10000));
  await act(async () => {
    fireEvent.click(settings());
  });
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  });
  expect(fetch).not.toHaveBeenCalledWith(
    `${accessURL}/grants/7`,
    expect.anything(),
  );
});

test.each(["server.not_found", "integration.not_found"])(
  "Discord save handles %s without sending pending grants",
  async (code) => {
    const { current, fetch } = await reviewGrantRemoval(true);
    fireEvent.click(screen.getByRole("button", { name: "Integrations" }));
    fireEvent.click(
      screen.getByRole("button", { name: "Edit integration for #public" }),
    );
    fireEvent.click(screen.getByRole("switch", { name: "Enabled" }));
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    fetch
      .mockResolvedValueOnce(Response.json({ ...current, name: "Saved draft" }))
      .mockResolvedValueOnce(
        Response.json({ code, error: "Not found" }, { status: 404 }),
      );
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    });
    expect(fetch.mock.calls.at(-1)?.[0]).toBe(discordURL);
    expect(fetch.mock.calls.at(-1)?.[1]?.method).toBe("PUT");
    expect(fetch).not.toHaveBeenCalledWith(
      `${accessURL}/grants/7`,
      expect.anything(),
    );
    if (code === "server.not_found") {
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(screen.queryByRole("heading", { name: "Saved draft" })).toBeNull();
    } else {
      expect(
        screen.getByRole("heading", { name: "Saved draft" }),
      ).toBeDefined();
      expect(screen.getByRole("dialog").textContent).toContain("Not found");
    }
  },
);

test.each(["editor", "backup-policy", "integrations/discord"])(
  "a hidden server during %s loading closes the editor",
  async (route) => {
    vi.useFakeTimers();
    const fetch = await openPage(configurable);
    const respond = fetch.getMockImplementation()!;
    fetch.mockImplementation(async (url, init) =>
      url === `/api/v1/servers/game/${route}`
        ? hiddenServer()
        : respond(url, init),
    );
    await act(async () => {
      fireEvent.click(settings());
    });
    expect(fetch).toHaveBeenCalledWith(
      `/api/v1/servers/game/${route}`,
      expect.anything(),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("alert").textContent).toContain("Server not found");
  },
);

async function pendingSettingsSave(current: Server) {
  const fetch = await openPage(current);
  await act(async () => {
    fireEvent.click(settings());
  });
  fireEvent.change(screen.getByLabelText("Server name"), {
    target: { value: "Renamed game" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  const pending = Promise.withResolvers<Response>();
  fetch.mockReturnValueOnce(pending.promise);
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  });
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/servers/game",
    expect.objectContaining({ method: "PUT" }),
  );
  return pending;
}

test("a pending save applies the edit without restoring grants revoked by a poll or the save", async () => {
  vi.useFakeTimers();
  const saved = {
    ...configurable,
    name: "Renamed game",
    permissions: [...configurable.permissions, Permission.ServerFilesRead],
    can_manage_access: true,
  };
  const current: Server = {
    ...configurable,
    permissions: [...saved.permissions, Permission.ServerBackupsRead],
    can_manage_access: true,
  };
  const pending = await pendingSettingsSave(current);
  expect(screen.getByRole("link", { name: "Files" })).toBeDefined();
  expect(screen.getByRole("button", { name: "Access" })).toBeDefined();

  current.permissions = [
    ...configurable.permissions,
    Permission.ServerBackupsRead,
  ];
  delete current.can_manage_access;
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(screen.queryByRole("link", { name: "Files" })).toBeNull();
  expect(screen.getByRole("link", { name: "Backups" })).toBeDefined();
  expect(screen.getByRole("dialog").textContent).toContain(saved.name);

  await act(async () => pending.resolve(Response.json(saved)));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("heading", { name: saved.name })).toBeDefined();
  expect(screen.queryByRole("link", { name: "Files" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Backups" })).toBeNull();
  await act(async () => {
    fireEvent.click(settings());
  });
  expect(screen.getByDisplayValue(saved.name)).toBeDefined();
  expect(screen.queryByRole("button", { name: "Access" })).toBeNull();
});

test("a late save cannot restore revoked configuration permissions or close a new editor", async () => {
  vi.useFakeTimers();
  const current = { ...configurable, can_manage_access: true };
  const pending = await pendingSettingsSave(current);
  current.permissions = [Permission.ServerView];
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(screen.queryByRole("dialog")).toBeNull();
  await act(async () => editFromMenu());
  await act(async () => pending.resolve(Response.json(configurable)));
  expect(screen.queryByRole("button", { name: "Server settings" })).toBeNull();
  expect(screen.getByText("Edit server access")).toBeDefined();
});

test("menu preparation fails closed if the fleet no longer grants configure", async () => {
  const current = { ...configurable };
  await openPage(current);
  current.permissions = [Permission.ServerView];
  await act(async () => editFromMenu());
  expect(screen.queryByLabelText("Server name")).toBeNull();
  expect(screen.getByRole("button", { name: "Retry" })).toBeDefined();
  current.permissions = configurable.permissions;
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  });
  expect(screen.getByDisplayValue("Fresh from fleet")).toBeDefined();
});

test("menu edit uses a fresh fleet snapshot and excludes occupied bindings", async () => {
  const fetch = await openPage(configurable);
  editFromMenu();
  await screen.findByDisplayValue("Fresh from fleet");
  expect(fetch.mock.calls.filter(([url]) => url === fleetURL)).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "Resources & ports" }));
  const binding = (port: number) =>
    screen.getByRole<HTMLOptionElement>("option", {
      name: new RegExp(`${port} / TCP`),
    });
  expect(binding(25565).disabled).toBe(false);
  expect(binding(25566).disabled).toBe(true);
  expect(binding(25567).disabled).toBe(false);
});

test("access managers without configure can only edit access from the menu", async () => {
  const fetch = await openPage({
    ...server([Permission.ServerView]),
    can_manage_access: true,
  });
  expect(screen.getByText(alert.title)).toBeDefined();
  expect(screen.queryByRole("button", { name: "Server settings" })).toBeNull();
  editFromMenu();
  await screen.findByText("Edit server access");
  expect(screen.queryByLabelText("Server name")).toBeNull();
  expect(fetch).not.toHaveBeenCalledWith(editorURL, expect.anything());
});

test.each(["load", "save"])(
  "a forbidden access-only %s closes the editor without replacing live metadata",
  async (step) => {
    vi.useFakeTimers();
    const current = {
      ...server([Permission.ServerView]),
      can_manage_access: true,
    };
    const fetch = await openPage(current);
    const forbidden = Response.json({ error: "Forbidden" }, { status: 403 });
    if (step === "load")
      fetch
        .mockResolvedValueOnce(Response.json([current]))
        .mockResolvedValueOnce(forbidden);
    await act(async () => editFromMenu());
    if (step === "save") {
      fireEvent.click(screen.getByRole("button", { name: "Remove" }));
      fireEvent.click(screen.getByRole("button", { name: "Review" }));
      const pending = Promise.withResolvers<Response>();
      fetch.mockReturnValueOnce(pending.promise);
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Save access" }));
      });
      current.name = "Live name";
      await act(() => vi.advanceTimersByTimeAsync(10000));
      await act(async () => pending.resolve(forbidden));
    }
    expect(screen.getByRole("heading", { name: current.name })).toBeDefined();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(
      screen.queryByRole("menuitem", { name: "Edit server", hidden: true }),
    ).toBeNull();
  },
);

test("gaining configure keeps access-only mode and saving access preserves live permissions", async () => {
  vi.useFakeTimers();
  const current = {
    ...server([Permission.ServerView]),
    can_manage_access: true,
  };
  const fetch = await openPage(current);
  await act(async () => editFromMenu());
  fireEvent.click(screen.getByRole("button", { name: "Review" }));
  current.permissions = configurable.permissions;
  await act(() => vi.advanceTimersByTimeAsync(10000));
  expect(settings().disabled).toBe(true);
  expect(fetch).not.toHaveBeenCalledWith(editorURL, expect.anything());
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "Save access" }));
  });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(settings().disabled).toBe(false);
});

test("a busy runtime blocks the settings shortcut", async () => {
  const fetch = await openPage(configurable, true);
  expect(settings().disabled).toBe(true);
  fireEvent.click(settings());
  expect(fetch).not.toHaveBeenCalledWith(editorURL, expect.anything());
});

test("alert preparation times out and can retry without a fleet read", async () => {
  const fetch = await openPage(configurable);
  const deadline = new AbortController();
  const timeout = vi
    .spyOn(AbortSignal, "timeout")
    .mockReturnValueOnce(deadline.signal);
  fetch.mockImplementationOnce(
    (_, init) =>
      new Promise<Response>((_, reject) => {
        const signal = init!.signal!;
        signal.addEventListener("abort", () => reject(signal.reason), {
          once: true,
        });
      }),
  );
  fireEvent.click(settings());
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(editorURL, expect.anything()),
  );
  const signal = fetch.mock.calls.find(([url]) => url === editorURL)![1]!
    .signal!;
  await act(async () =>
    deadline.abort(new DOMException("deadline", "TimeoutError")),
  );
  expect(signal.aborted).toBe(true);
  expect(timeout).toHaveBeenCalledWith(API_READ_TIMEOUT_MS);
  expect(screen.getByText("Connection to Campfire interrupted.")).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await screen.findByLabelText("Server name");
  expect(screen.getByLabelText("Ember").textContent).toContain("Editor Ember");
  expect(screen.getByLabelText("Spark").textContent).toContain("Editor Spark");
  expect(fetch).not.toHaveBeenCalledWith(fleetURL, expect.anything());
});

test.each(["alert", "menu"])(
  "closing a pending %s edit cancels preparation and lets the user reopen",
  async (source) => {
    const fetch = await openPage(configurable);
    const open =
      source === "alert" ? () => fireEvent.click(settings()) : editFromMenu;
    const pending = Promise.withResolvers<Response>();
    fetch.mockReturnValueOnce(pending.promise);
    open();
    await waitFor(() =>
      expect(fetch).toHaveBeenCalledWith(editorURL, expect.anything()),
    );
    const signal = fetch.mock.calls.find(([url]) => url === editorURL)![1]!
      .signal!;
    expect(settings().disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(signal.aborted).toBe(true);
    open();
    const name = await screen.findByLabelText<HTMLInputElement>("Server name");
    fireEvent.change(name, { target: { value: "Second draft" } });
    await act(async () =>
      pending.resolve(
        Response.json({ error: "Late response" }, { status: 500 }),
      ),
    );
    expect(screen.queryByText("Late response")).toBeNull();
    expect(screen.getByLabelText<HTMLInputElement>("Server name").value).toBe(
      "Second draft",
    );
  },
);
