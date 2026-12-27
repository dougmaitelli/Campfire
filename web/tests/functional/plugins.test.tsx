import { once } from "node:events";
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { API_READ_TIMEOUT_MS } from "../../src/api/client";
import type {
  Plugin,
  PluginRun,
  PluginSummary,
  PluginUpdate,
} from "../../src/api/plugins";
import { AccountMenu } from "../../src/components/navigation/AccountMenu";
import { ConnectionStatusProvider } from "../../src/components/status/ConnectionStatus";
import {
  NotificationCategory,
  ServerAction,
} from "../../src/contracts/domains";
import {
  AuthenticationProvider,
  useAuthentication,
} from "../../src/hooks/useAuthentication";
import i18n from "../../src/i18n";
import { AuthenticationPage } from "../../src/pages/AuthenticationPage";
import { PluginsPage } from "../../src/pages/PluginsPage";
import { useCurrentRoute } from "../../src/routing/useCurrentPage";
import { authenticatedSession } from "../fixtures";
import { pageFixture } from "../pageFixture";

const installed: Plugin = {
  manifest: {
    schema: 1,
    api_version: 1,
    name: "Event relay",
    id: "relay",
    version: "1.0.0",
    description: "Forward power events",
    author: "Example",
    permissions: ["events.power"],
    subscriptions: [
      {
        category: NotificationCategory.Power,
        rules: [{ type: "", fields: { operation_id: "", state: "running" } }],
      },
    ],
    settings: [
      { key: "message", type: "string", label: "Message" },
      { key: "limit", type: "integer", label: "Limit" },
      { key: "optional", type: "boolean", label: "Optional" },
      { key: "verbose", type: "boolean", label: "Verbose" },
      { key: "credential", type: "secret", label: "Credential" },
    ],
  },
  digest: "package-v1",
  revision: "installed-v1",
  state: "disabled",
  settings: { message: "first\r\nsecond", limit: 12345, verbose: false },
  configured_secrets: ["credential"],
  server_ids: ["one"],
  failures: 0,
  updated_at: 1,
};

const originalDialog = Object.getOwnPropertyDescriptors(
  HTMLDialogElement.prototype,
);
beforeEach(() => {
  vi.useFakeTimers();
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
  for (const name of ["showModal", "close"] as const) {
    const descriptor = originalDialog[name];
    if (descriptor)
      Object.defineProperty(HTMLDialogElement.prototype, name, descriptor);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, name);
  }
});

function button(name: string) {
  return screen.getByRole<HTMLButtonElement>("button", { name });
}
function tab(name: string) {
  fireEvent.click(screen.getByRole("tab", { name }));
}
async function click(target: HTMLElement) {
  await act(async () => {
    fireEvent.click(target);
  });
}
async function chooseAction(name: string) {
  const menu = within(screen.getByRole("dialog")).getByRole("menu", {
    hidden: true,
  });
  Object.assign(menu, { hidePopover: vi.fn() });
  await click(within(menu).getByRole("menuitem", { name, hidden: true }));
}
async function poll() {
  await act(() => vi.advanceTimersByTimeAsync(10000));
}

function fakeReadTimeouts() {
  vi.spyOn(AbortSignal, "timeout").mockImplementation((ms) => {
    const controller = new AbortController();
    const reason = new DOMException("", "TimeoutError");
    setTimeout(() => controller.abort(reason), ms);
    return controller.signal;
  });
}

async function stalledRead(signal: AbortSignal): Promise<Response> {
  await once(signal, "abort");
  throw signal.reason;
}

function PluginManagement() {
  const { session } = useAuthentication();
  return session?.authenticated ? (
    <ConnectionStatusProvider>
      <AccountMenu />
      <PluginsPage />
    </ConnectionStatusProvider>
  ) : (
    <AuthenticationPage />
  );
}

const admin = { ...authenticatedSession, admin: true };

async function open(
  plugin = installed,
  updates: PluginUpdate[] = [],
  session = admin,
) {
  const api = {
    session: vi.fn<() => Response | Promise<Response>>(() =>
      Response.json(admin),
    ),
    inventory: [plugin],
    updates,
    listUpdates: vi.fn((): Response => Response.json(api.updates)),
    list: vi.fn<(signal: AbortSignal) => Promise<Response>>(),
    detail: vi.fn<(signal: AbortSignal) => Response | Promise<Response>>(),
    runs: [] as PluginRun[],
    servers: vi.fn<(signal: AbortSignal) => Response | Promise<Response>>(() =>
      Response.json([
        { id: "one", name: "Survival" },
        { id: "two", name: "Creative" },
      ]),
    ),
    write:
      vi.fn<(url: string, init: RequestInit) => Response | Promise<Response>>(),
  };
  api.session.mockReturnValueOnce(Response.json(session));
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (init.method) return api.write(url, init);
    if (url === "/api/v1/auth/session") return api.session();
    if (url === "/api/v1/plugins") return api.list(init.signal!);
    if (url === "/api/v1/plugins/updates") return api.listUpdates();
    if (url === `/api/v1/plugins/${plugin.manifest.id}`)
      return api.detail(init.signal!);
    if (url === "/api/v1/servers") return api.servers(init.signal!);
    if (url.startsWith("/api/v1/plugins/relay/activity?"))
      return Response.json(pageFixture(api.runs));
    throw new Error(`Unexpected request: ${url}`);
  });
  api.list.mockImplementation(async () =>
    Response.json(
      api.inventory.map((item): PluginSummary => ({
        id: item.manifest.id,
        name: item.manifest.name,
        version: item.manifest.version,
        server_count: item.server_ids?.length ?? 0,
        has_update_url: !!item.manifest.update_url,
        revision: item.revision,
        state: item.state,
        failures: item.failures,
        error: item.error,
        updated_at: item.updated_at,
      })),
    ),
  );
  api.detail.mockImplementation(() => Response.json(api.inventory[0]));
  await act(async () => {
    render(
      <AuthenticationProvider>
        <PluginManagement />
      </AuthenticationProvider>,
    );
  });
  await click(button(plugin.manifest.name));
  return api;
}

function draft() {
  tab("Settings");
  fireEvent.change(screen.getByLabelText("Message"), {
    target: { value: "draft\nmessage" },
  });
  fireEvent.change(screen.getByLabelText("Credential"), {
    target: { value: "replacement" },
  });
}

function expectDraft() {
  expect(screen.getByLabelText<HTMLTextAreaElement>("Message").value).toBe(
    "draft\nmessage",
  );
  expect(screen.getByLabelText<HTMLInputElement>("Credential").value).toBe(
    "replacement",
  );
}

const sourced: Plugin = {
  ...installed,
  manifest: {
    ...installed.manifest,
    update_url: "https://publisher.example/relay.zip",
  },
};
const unchecked: PluginUpdate = {
  id: sourced.manifest.id,
  revision: sourced.revision,
  automatic: false,
  checked_at: 0,
  available: false,
};
const available: PluginUpdate = {
  ...unchecked,
  checked_at: 100,
  available: true,
  version: "2.0.0",
  digest: "release-two",
};

function release() {
  return new Response("reviewed zip", {
    headers: { "Content-Type": "application/zip" },
  });
}

test("inventory checks only sources, one at a time, regardless of consent or state", async () => {
  const api = await open(sourced, [unchecked]);
  await click(screen.getByText("Close"));
  const other = { ...unchecked, id: "other", revision: "r2", automatic: true };
  api.inventory.push(
    {
      ...sourced,
      state: "enabled",
      manifest: { ...sourced.manifest, id: other.id, name: "Other" },
      revision: other.revision,
    },
    {
      ...installed,
      manifest: { ...installed.manifest, id: "local", name: "Local" },
    },
  );
  api.updates.push(other);
  await poll();
  const table = within(screen.getByRole("table", { name: "Plugins" }));
  expect(table.getByRole("row", { name: /Event relay/ }).textContent).toContain(
    "Never checked",
  );
  expect(table.getByRole("row", { name: /Local/ }).textContent).toContain(
    "No update source",
  );
  const first = new EventTarget();
  api.write
    .mockImplementationOnce(async () => {
      await once(first, "ready");
      return Response.json({
        ...unchecked,
        checked_at: 100,
        error: "Package not found.",
      });
    })
    .mockReturnValueOnce(Response.json({ ...other, checked_at: 101 }));
  await click(button("Check updates"));
  expect(api.write).toHaveBeenCalledTimes(1);
  expect(button("Checking updates…").disabled).toBe(true);
  await act(async () => {
    first.dispatchEvent(new Event("ready"));
  });
  expect(
    api.write.mock.calls.map(([url, request]) => [
      url,
      request.method,
      request.body,
      new Headers(request.headers).get("If-Match"),
    ]),
  ).toEqual([
    [
      "/api/v1/plugins/relay/check-update",
      "POST",
      "{}",
      `"${sourced.revision}"`,
    ],
    ["/api/v1/plugins/other/check-update", "POST", "{}", `"${other.revision}"`],
  ]);
  expect(table.getByRole("row", { name: /Other/ }).textContent).toContain(
    "Up to date",
  );
  expect(table.getByRole("row", { name: /Event relay/ }).textContent).toContain(
    "Check failed",
  );
  await click(button("Event relay"));
  screen.getByText("Package not found.");
  screen.getByText("Last checked");
});

test("batch checks use the inventory revision even with stale or missing update statuses", async () => {
  const api = await open(sourced, [{ ...unchecked, revision: "stale" }]);
  await click(screen.getByText("Close"));
  api.inventory.push({
    ...sourced,
    manifest: { ...sourced.manifest, id: "other", name: "Other" },
    revision: "new",
  });
  await poll();
  expect(screen.queryByText("No update source")).toBeNull();
  api.write
    .mockReturnValueOnce(Response.json(available))
    .mockReturnValueOnce(Response.json({ error: "Changed" }, { status: 412 }));
  await click(button("Check updates"));
  expect(
    api.write.mock.calls.map(([url, request]) => [
      url,
      new Headers(request.headers).get("If-Match"),
    ]),
  ).toEqual([
    ["/api/v1/plugins/relay/check-update", `"${sourced.revision}"`],
    ["/api/v1/plugins/other/check-update", '"new"'],
  ]);
  screen.getByText("Could not check for updates: Other.");
});

function dailyChecks() {
  return screen.getByRole<HTMLInputElement>("checkbox", {
    name: "Check daily for updates",
  });
}

test("manual checks never opt in and daily checks require saving Settings", async () => {
  const api = await open(sourced, [unchecked]);
  expect(screen.queryByLabelText("Check daily for updates")).toBeNull();
  api.write.mockReturnValueOnce(Response.json(available));
  await chooseAction("Check for updates");
  const drawer = within(screen.getByRole("dialog"));
  drawer.getByRole("heading", { name: /Event relay.*Update available/ });
  expect(
    drawer.getByRole<HTMLButtonElement>("menuitem", {
      name: "Review update",
      hidden: true,
    }).disabled,
  ).toBe(false);
  tab("Settings");
  expect(dailyChecks().checked).toBe(false);
  await click(dailyChecks());
  expect(api.write).toHaveBeenCalledTimes(1);
  tab("Overview");
  await click(button("Discard changes"));
  tab("Settings");
  expect(dailyChecks().checked).toBe(false);
  await click(dailyChecks());
  api.updates = [available];
  await poll();
  expect(dailyChecks().checked).toBe(true);
  expect(api.write).toHaveBeenCalledTimes(1);
  api.updates = [{ ...available, automatic: true }];
  api.write.mockReturnValueOnce(Response.json(sourced));
  await click(button("Save changes"));
  const [url, request] = api.write.mock.calls[1]!;
  expect(url).toBe("/api/v1/plugins/relay/configuration");
  expect(request.method).toBe("PUT");
  expect(JSON.parse(String(request.body))).toEqual({
    digest: sourced.digest,
    settings: sourced.settings,
    server_ids: sourced.server_ids,
    automatic: true,
  });
  expect(new Headers(request.headers).get("If-Match")).toBe(
    `"${sourced.revision}"`,
  );
  draft();
  expect(dailyChecks().checked).toBe(true);
  drawer.getByText("Update available");
  api.updates = [{ ...unchecked, checked_at: 101, automatic: true }];
  await poll();
  expect(drawer.queryByText("Update available")).toBeNull();
  expectDraft();
  expect(button("Save changes").disabled).toBe(false);
  expect(api.write).toHaveBeenCalledTimes(2);
});

test.each(["Overview", "Settings", "Permissions", "Activity"])(
  "manual checks show publisher failures and subsequent results on %s",
  async (name) => {
    const api = await open(sourced, [unchecked]);
    if (name === "Settings") {
      draft();
      await click(dailyChecks());
    } else if (name !== "Overview") tab(name);
    const drawer = within(screen.getByRole("dialog"));
    api.write
      .mockReturnValueOnce(
        Response.json({
          ...unchecked,
          checked_at: 101,
          error: "Publisher unavailable.",
        }),
      )
      .mockReturnValueOnce(Response.json({ ...unchecked, checked_at: 102 }))
      .mockReturnValueOnce(Response.json(available));
    await chooseAction("Check for updates");
    expect(drawer.getByRole("alert").textContent).toContain(
      "Publisher unavailable.",
    );
    await chooseAction("Check for updates");
    expect(drawer.queryByText("Publisher unavailable.")).toBeNull();
    drawer.getByText("Up to date");
    await chooseAction("Check for updates");
    drawer.getByText("2.0.0 available");
    expect(drawer.queryByText("Up to date")).toBeNull();
    drawer.getByRole("tab", { name, selected: true });
    if (name === "Settings") {
      expectDraft();
      expect(dailyChecks().checked).toBe(true);
    }
  },
);

test("consent and configuration save together and a failed save keeps both edits", async () => {
  const api = await open(sourced, [unchecked]);
  draft();
  await click(dailyChecks());
  expect(api.write).not.toHaveBeenCalled();
  api.write.mockReturnValueOnce(
    Response.json({ error: "Save rejected" }, { status: 400 }),
  );
  await click(button("Save changes"));
  expectDraft();
  expect(dailyChecks().checked).toBe(true);
  expect(api.write).toHaveBeenCalledTimes(1);
  const [url, request] = api.write.mock.calls[0]!;
  expect(url).toBe("/api/v1/plugins/relay/configuration");
  expect(JSON.parse(String(request.body))).toEqual({
    digest: sourced.digest,
    server_ids: ["one"],
    settings: {
      ...sourced.settings,
      message: "draft\nmessage",
      credential: "replacement",
    },
    automatic: true,
  });
});

test("saving unrelated settings leaves another administrator's consent alone", async () => {
  const api = await open(sourced, [unchecked]);
  draft();
  api.updates = [{ ...unchecked, automatic: true }];
  await poll();
  expect(dailyChecks().checked).toBe(true);
  api.write.mockReturnValueOnce(Response.json({ ...sourced, revision: "new" }));
  await click(button("Save changes"));
  const body = JSON.parse(String(api.write.mock.calls[0]![1].body));
  expect(body).not.toHaveProperty("automatic");
});

test("opening package actions from Settings protects an unsaved draft", async () => {
  const api = await open(sourced, [available]);
  draft();
  await chooseAction("Review update");
  await click(button("Cancel"));
  expectDraft();
  expect(api.write).not.toHaveBeenCalled();
  await chooseAction("Update from file");
  await click(button("Discard changes"));
  screen.getByLabelText("Plugin package");
  await click(button("Cancel"));
  expect(screen.getByLabelText<HTMLTextAreaElement>("Message").value).toBe(
    "first\nsecond",
  );
});

test("a downloaded update uses exactly the reviewed bytes and requires a separate disable and fresh approval", async () => {
  const api = await open({ ...sourced, state: "enabled" }, [available]);
  await click(screen.getByText("Close"));
  const row = screen.getByRole("row", { name: /Event relay/ });
  within(row).getByRole("cell", { name: "1.0.0" });
  within(row).getByRole("cell", { name: "Update available" });
  await click(button("Event relay"));
  const manifest = {
    ...sourced.manifest,
    version: available.version,
    update_url: "https://new.example/relay.zip",
    settings: [],
    permissions: ["storage"],
  };
  api.write
    .mockReturnValueOnce(release())
    .mockReturnValueOnce(Response.json(manifest));
  await chooseAction("Review update");
  const [url, request] = api.write.mock.calls[0]!;
  expect(url).toBe("/api/v1/plugins/relay/download-update");
  expect(JSON.parse(String(request.body))).toEqual({
    digest: available.digest,
  });
  expect(new Headers(request.headers).get("If-Match")).toBe(
    `"${sourced.revision}"`,
  );
  const [previewURL, preview] = api.write.mock.calls[1]!;
  expect(previewURL).toBe("/api/v1/plugins/preview");
  expect(await (preview.body as Blob).text()).toBe("reviewed zip");
  expect(screen.queryByLabelText("Plugin package")).toBeNull();
  expect(screen.queryByRole("button", { name: "Update plugin" })).toBeNull();
  expect(
    screen.getByText(sourced.manifest.update_url!).closest("div")?.textContent,
  ).toContain("Removed");
  expect(
    screen.getByText(manifest.update_url).closest("div")?.textContent,
  ).toContain("Added");
  screen.getByText(/Daily checks will be off/);
  expect(screen.getByText("storage").closest("li")?.textContent).toContain(
    "Added",
  );
  expect(screen.getByRole("alert").textContent).toContain("credential");
  await click(button("Disable plugin"));
  const confirm = within(
    screen.getByRole("dialog", { name: "Disable plugin?" }),
  );
  confirm.getByText(/Plugin runs will stop/);
  expect(api.write).toHaveBeenCalledTimes(2);
  api.updates = [{ ...available, revision: "off" }];
  api.write.mockReturnValueOnce(Response.json({ ...sourced, revision: "off" }));
  await click(confirm.getByRole("button", { name: "Disable plugin" }));
  expect(api.write.mock.calls[2]![0]).toBe("/api/v1/plugins/relay/disable");
  expect(api.write).toHaveBeenCalledTimes(3);
  api.updates = [{ ...unchecked, revision: "upgraded" }];
  api.write.mockReturnValueOnce(
    Response.json({
      ...sourced,
      manifest,
      revision: "upgraded",
      digest: available.digest,
    }),
  );
  await click(button("Update plugin"));
  const [packageURL, apply] = api.write.mock.calls[3]!;
  expect(packageURL).toBe("/api/v1/plugins/relay/package");
  expect(apply.body).toBe(preview.body);
  expect(new Headers(apply.headers).get("If-Match")).toBe('"off"');
  expect(button("Review access").disabled).toBe(false);
  expect(
    screen.queryByRole("menuitem", { name: "Review update", hidden: true }),
  ).toBeNull();
  expect(api.write).toHaveBeenCalledTimes(4);
});

test("review compares setting definitions without displaying saved values", async () => {
  const api = await open(sourced, [available]);
  api.write.mockReturnValueOnce(release()).mockReturnValueOnce(
    Response.json({
      ...sourced.manifest,
      version: available.version,
      settings: [
        { key: "message", type: "string", label: "Message", required: true },
        { key: "limit", type: "string", label: "Limit" },
        {
          key: "optional",
          type: "boolean",
          label: "Optional",
          required: false,
        },
        {
          key: "verbose",
          type: "boolean",
          label: "Trace",
          description: "Log requests",
        },
        { key: "new_key", type: "secret", required: true },
      ],
    }),
  );
  await chooseAction("Review update");
  const changes = within(
    screen.getByRole("region", { name: "Settings changes" }),
  );
  const row = (key: string) =>
    changes.getByText(key).closest("div")!.textContent;
  expect(row("new_key")).toMatch(/Added.*secret.*Required/);
  expect(row("message")).toMatch(/Changed.*Required.*Previously.*Optional/);
  expect(row("limit")).toMatch(/Changed.*string.*Previously.*integer/);
  expect(row("verbose")).toMatch(/Trace.*Log requests.*Previously.*Verbose/);
  expect(row("credential")).toMatch(/Removed.*secret/);
  expect(changes.queryByText("optional")).toBeNull();
  expect(screen.getByRole("alert").textContent).toContain("limit, credential");
  expect(changes.queryByText(/first|12345/)).toBeNull();
});

test("a changed candidate refreshes discovery and requires a new review", async () => {
  const api = await open(sourced, [available]);
  api.updates = [{ ...available, version: "3.0.0", digest: "release-three" }];
  api.write.mockReturnValueOnce(
    Response.json({ error: "Publisher package changed" }, { status: 409 }),
  );
  await chooseAction("Review update");
  screen.getByText("Publisher package changed.");
  expect(screen.queryByRole("dialog", { name: "Update plugin" })).toBeNull();
  expect(api.write).toHaveBeenCalledTimes(1);
  api.write
    .mockReturnValueOnce(release())
    .mockReturnValueOnce(
      Response.json({ ...sourced.manifest, version: "3.0.0" }),
    );
  await chooseAction("Review update");
  expect(JSON.parse(String(api.write.mock.calls[1]![1].body))).toEqual({
    digest: "release-three",
  });
  expect(button("Update plugin").disabled).toBe(false);
  api.updates = [available];
  await poll();
  screen.getByText(/available update has changed/);
  expect(button("Update plugin").disabled).toBe(true);
});

test("opening a plugin retries a failed detail read without loading settings on inventory polls", async () => {
  const api = await open();
  await click(screen.getByText("Close"));
  await poll();
  api.detail.mockReturnValueOnce(
    Response.json({ error: "Details unavailable" }, { status: 503 }),
  );
  await click(button(installed.manifest.name));
  expect(screen.getByRole("alert").textContent).toContain(
    "Details unavailable",
  );
  expect(screen.queryByRole("tab", { name: "Settings" })).toBeNull();
  await click(button("Try again"));
  draft();
  await poll();
  expectDraft();
  expect(api.detail).toHaveBeenCalledTimes(3);
});

test("polling preserves drafts across configuration and package changes until an explicit discard", async () => {
  const api = await open();
  draft();
  api.inventory = [
    { ...installed, revision: "other-admin", settings: { message: "remote" } },
  ];
  await poll();
  expectDraft();
  expect(button("Save changes").disabled).toBe(true);
  await click(button("Reload plugin"));
  await click(button("Cancel"));
  expectDraft();
  api.inventory = [
    {
      ...installed,
      revision: "upgrade",
      digest: "package-v2",
      settings: { message: "new package" },
    },
  ];
  await poll();
  expectDraft();
  await click(button("Reload plugin"));
  await click(button("Discard changes"));
  expect(screen.getByLabelText<HTMLTextAreaElement>("Message").value).toBe(
    "new package",
  );
  expect(screen.getByLabelText<HTMLInputElement>("Credential").value).toBe("");
  expect(api.write).not.toHaveBeenCalled();
});

test.each(["open", "reload"])(
  "a stalled server list on %s reconnects automatically and preserves grants",
  async (action) => {
    fakeReadTimeouts();
    const api = await open();
    api.servers.mockImplementationOnce(stalledRead);
    if (action === "open") {
      await click(screen.getByText("Close"));
      await click(button(installed.manifest.name));
    } else {
      api.inventory = [
        { ...installed, revision: "new-grant", server_ids: ["two"] },
      ];
      await poll();
      await click(button("Reload plugin"));
    }
    tab("Settings");
    expect(button("Save changes").disabled).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(API_READ_TIMEOUT_MS));
    expect(button("Save changes").disabled).toBe(true);
    expect(screen.queryByRole("checkbox")).toBeNull();
    screen.getByText("Data unavailable while reconnecting.");
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(button("Save changes").disabled).toBe(false);
    expect(
      screen.queryByText("Data unavailable while reconnecting."),
    ).toBeNull();
    fireEvent.change(screen.getByLabelText("Limit"), {
      target: { value: "10" },
    });
    const current = api.inventory[0]!;
    api.write.mockReturnValueOnce(
      Response.json({ ...current, revision: "saved" }),
    );
    await click(button("Save changes"));
    const request = api.write.mock.calls[0]![1];
    expect(JSON.parse(String(request.body)).server_ids).toEqual(
      current.server_ids,
    );
  },
);

test("a rejected assignment refreshes eligibility without losing the draft or retrying the write", async () => {
  const api = await open();
  draft();
  fireEvent.click(screen.getByRole("checkbox", { name: /Creative/ }));
  api.write.mockReturnValueOnce(
    Response.json(
      { code: "plugin.scope_unavailable", error: "Review server selection" },
      { status: 400 },
    ),
  );
  api.servers.mockReturnValueOnce(
    Response.json({ error: "Servers unavailable" }, { status: 503 }),
  );
  await click(button("Save changes"));
  expectDraft();
  expect(button("Save changes").disabled).toBe(true);
  api.servers.mockReturnValueOnce(
    Response.json([
      { id: "one", name: "Survival" },
      { id: "two", name: "Creative", deletion_pending: true },
      { id: "three", name: "Skyblock" },
    ]),
  );
  await click(button("Try again"));
  expectDraft();
  expect(screen.queryByRole("checkbox", { name: /Creative/ })).toBeNull();
  screen.getByText(/Server two is unavailable/);
  expect(button("Save changes").disabled).toBe(false);
  expect(api.write).toHaveBeenCalledTimes(1);
  api.write.mockReturnValueOnce(
    Response.json({ ...installed, revision: "saved" }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[1]![1].body))).toEqual({
    digest: installed.digest,
    server_ids: ["one"],
    settings: {
      ...installed.settings,
      message: "draft\nmessage",
      credential: "replacement",
    },
  });
});

test("reload waits for a fresh server list and preserves grants added by another administrator", async () => {
  const api = await open();
  tab("Settings");
  const current = {
    ...installed,
    revision: "new-grant",
    server_ids: ["one", "three"],
  };
  api.inventory = [current];
  await poll();
  api.servers.mockReturnValueOnce(
    Response.json({ error: "Servers unavailable" }, { status: 503 }),
  );
  fireEvent.click(button("Reload plugin"));
  expect(button("Save changes").disabled).toBe(true);
  expect(screen.queryByRole("checkbox", { name: /Survival/ })).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(button("Save changes").disabled).toBe(true);
  expect(screen.getByRole("alert").textContent).toContain(
    "Servers unavailable",
  );
  api.servers.mockReturnValueOnce(
    Response.json([
      { id: "one", name: "Survival" },
      { id: "three", name: "Skyblock" },
    ]),
  );
  await click(button("Try again"));
  expect(
    screen.getByRole<HTMLInputElement>("checkbox", { name: /Skyblock/ })
      .checked,
  ).toBe(true);
  fireEvent.change(screen.getByLabelText("Limit"), { target: { value: "10" } });
  api.write.mockReturnValueOnce(
    Response.json({ ...current, revision: "saved" }),
  );
  await click(button("Save changes"));
  const request = api.write.mock.calls[0]![1];
  expect(new Headers(request.headers).get("If-Match")).toBe(
    `"${current.revision}"`,
  );
  expect(JSON.parse(String(request.body)).server_ids).toEqual(["one", "three"]);
});

test("removal preserves a dirty drawer and one confirmed browser navigation discards it", async () => {
  const previous = window.location.href;
  try {
    history.replaceState(null, "", "#plugins");
    const route = renderHook(useCurrentRoute);
    const api = await open();
    draft();
    api.inventory = [];
    await poll();
    expect(screen.getByRole("alert").textContent).toMatch(
      /plugin has been removed/,
    );
    expectDraft();
    expect(button("Save changes").disabled).toBe(true);
    const message = screen.getByLabelText<HTMLTextAreaElement>("Message");
    message.focus();
    expect(document.activeElement).toBe(message);
    expect(message.readOnly).toBe(true);
    fireEvent.submit(message.form!);
    expect(api.write).not.toHaveBeenCalled();
    history.replaceState(null, "", "#dashboard");
    act(() => {
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await click(button("Discard changes"));
    expect(route.result.current).toBe("dashboard");
    expect(
      screen.queryByRole("dialog", { name: "Discard changes" }),
    ).toBeNull();
  } finally {
    history.replaceState(null, "", previous);
  }
});

const issuer = "https://login.example.org/tenant/campfire";
const callbackURL =
  "https://panel.example.test/api/v1/auth/plugins/example.login/callback";
const loginPlugin: Plugin = {
  ...installed,
  auth_callback_url: callbackURL,
  manifest: {
    ...installed.manifest,
    id: "example.login",
    name: "Team ID",
    permissions: ["auth.provider"],
    auth_provider: { issuer },
    settings: [],
    subscriptions: [],
  },
  server_ids: [],
  settings: { _auth_client_id: "campfire-panel" },
  configured_secrets: [],
};

const provider = {
  id: loginPlugin.manifest.id,
  name: loginPlugin.manifest.name,
  issuer,
  revision: "approved",
  linked: false,
  auto_link_email: false,
};

test("enabling and disabling a provider updates account links without signing in again", async () => {
  const api = await open(loginPlugin);
  await click(button("Review access"));
  await click(button("Enable plugin"));
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, state: "enabled", revision: "approved" }),
  );
  api.session.mockReturnValueOnce(
    Response.json({ ...admin, login_providers: [provider] }),
  );
  await click(button("Approve and enable"));
  await click(screen.getByText("Close"));
  await click(button("Account options for Friend"));
  button(`Link Team ID ${issuer}`);
  await click(button("Account options for Friend"));

  api.inventory = [{ ...loginPlugin, state: "enabled", revision: "approved" }];
  await click(button("Team ID"));
  await click(button("Disable plugin"));
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, revision: "disabled" }),
  );
  const confirm = within(
    screen.getByRole("dialog", { name: "Disable plugin?" }),
  );
  confirm.getByText(/signs out.*push subscriptions/i);
  await click(confirm.getByRole("button", { name: "Disable plugin" }));
  await click(screen.getByText("Close"));
  await click(button("Account options for Friend"));
  expect(screen.queryByRole("button", { name: /Link Team ID/ })).toBeNull();
});

test("a pending configuration refresh cannot hide a subsequently enabled provider", async () => {
  const api = await open(loginPlugin);
  const replies = new EventTarget();
  api.session
    .mockImplementationOnce(async () => {
      await once(replies, "configured");
      return Response.json(admin);
    })
    .mockImplementationOnce(async () => {
      await once(replies, "enabled");
      return Response.json({ ...admin, login_providers: [provider] });
    });
  tab("Settings");
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, revision: "configured" }),
  );
  await click(button("Save changes"));
  await click(button("Enable plugin"));
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, state: "enabled", revision: "approved" }),
  );
  await click(button("Approve and enable"));
  await act(async () => {
    replies.dispatchEvent(new Event("configured"));
  });
  await act(async () => {
    replies.dispatchEvent(new Event("enabled"));
  });
  await click(screen.getByText("Close"));
  await click(button("Account options for Friend"));
  expect(
    screen.queryByRole("button", { name: `Link Team ID ${issuer}` }),
  ).not.toBeNull();
});

test("deletion warns about account links even when neither retained version offers sign-in", async () => {
  await open({
    ...installed,
    previous_manifest: { ...installed.manifest, version: "0.9.0" },
  });
  await click(button("Delete"));
  const dialog = screen.getByRole("dialog", { name: "Delete plugin?" });
  expect(dialog.textContent).toMatch(/permanently removes.*account links/i);
});

test.each(["Delete", "Roll back"])(
  "%s removes stale account links when the provider disappears",
  async (action) => {
    const previous = {
      ...installed.manifest,
      id: loginPlugin.manifest.id,
      version: "0.9.0",
    };
    const api = await open(
      { ...loginPlugin, previous_manifest: previous },
      [],
      { ...admin, login_providers: [provider] },
    );
    if (action === "Delete") {
      await click(button("Delete"));
      api.write.mockReturnValueOnce(new Response(null, { status: 204 }));
      const dialog = screen.getByRole("dialog", { name: "Delete plugin?" });
      expect(dialog.textContent).toMatch(/permanently removes.*account links/i);
      await click(within(dialog).getByRole("button", { name: action }));
    } else {
      await chooseAction(action);
      api.write.mockReturnValueOnce(
        Response.json({
          ...installed,
          manifest: previous,
          revision: "rolled-back",
        }),
      );
      await click(button(action));
      await click(screen.getByText("Close"));
    }
    await click(button("Account options for Friend"));
    expect(screen.queryByRole("button", { name: /Link Team ID/ })).toBeNull();
  },
);

test("a failed provider recheck hides management until Retry verifies the session", async () => {
  const plugin: Plugin = { ...loginPlugin, state: "enabled" };
  const api = await open(plugin);
  tab("Settings");
  api.write.mockReturnValueOnce(
    Response.json({ ...plugin, revision: "saved" }),
  );
  api.session.mockRejectedValueOnce(new TypeError("offline"));
  await click(button("Save changes"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("button", { name: /Account options/ })).toBeNull();
  expect(api.listUpdates).toHaveBeenCalledTimes(1);
  api.session.mockReturnValueOnce(
    Response.json({
      authenticated: false,
      setup_required: false,
      local_login: true,
      login_providers: [{ ...provider, revision: "saved" }],
    }),
  );
  await click(button("Retry"));
  button(`Sign in with Team ID ${issuer}`);
  expect(api.write).toHaveBeenCalledTimes(1);
});

test("saving a provider that revokes this session returns to sign-in without another privileged read", async () => {
  const plugin: Plugin = { ...loginPlugin, state: "enabled" };
  const api = await open(plugin);
  tab("Settings");
  expect(screen.queryByRole("alert")?.textContent).toMatch(
    /every time you save.*browser sessions.*push subscriptions.*including your own/i,
  );
  api.write.mockReturnValueOnce(
    Response.json({ ...plugin, revision: "saved" }),
  );
  api.session.mockReturnValueOnce(
    Response.json({
      authenticated: false,
      setup_required: false,
      local_login: true,
      login_providers: [{ ...provider, revision: "saved" }],
    }),
  );
  await click(button("Save changes"));
  button(`Sign in with Team ID ${issuer}`);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(api.write).toHaveBeenCalledTimes(1);
  expect(api.listUpdates).toHaveBeenCalledTimes(1);
});

test.each(["Update plugin", "Roll back"])(
  "%s warns about saved credentials only when the issuer changes",
  async (action) => {
    const target = {
      ...loginPlugin.manifest,
      version: action === "Roll back" ? "0.9.0" : "2.0.0",
      auth_provider: { issuer: "https://login.example.org/other" },
    };
    const api = await open({
      ...loginPlugin,
      configured_secrets: ["_auth_client_secret"],
      previous_manifest: target,
    });
    await chooseAction(
      action === "Update plugin" ? "Update from file" : action,
    );
    if (action === "Update plugin") {
      async function preview(nextIssuer: string) {
        api.write.mockReturnValueOnce(
          Response.json({ ...target, auth_provider: { issuer: nextIssuer } }),
        );
        await act(async () => {
          fireEvent.change(screen.getByLabelText("Plugin package"), {
            target: {
              files: [new File(["package"], "example.login.campfire-plugin")],
            },
          });
        });
      }
      await preview(issuer);
      expect(button(action).disabled).toBe(false);
      expect(screen.queryByRole("alert")).toBeNull();
      await preview(target.auth_provider.issuer);
    }
    const warning = screen.queryByRole("alert")?.textContent;
    expect(warning).toMatch(
      /issuer.*permanently delete.*Client ID.*Client secret/i,
    );
    expect(warning).not.toContain("campfire-panel");
    expect(
      screen.queryByRole("region", { name: "Settings changes" }),
    ).toBeNull();
  },
);

test("provider approval shows the full issuer and panel-wide trust without a server scope", async () => {
  const previous = "https://login.example.org/old";
  const api = await open({
    ...loginPlugin,
    previous_manifest: {
      ...loginPlugin.manifest,
      version: "0.9.0",
      auth_provider: { issuer: previous },
    },
  });
  screen.getByText(callbackURL);
  await chooseAction("Roll back");
  expect(screen.queryByText(/\/api\/v1\/auth\/plugins\//)).toBeNull();
  const warning = screen.getByRole("alert").textContent;
  expect(warning).toContain("Client ID");
  expect(warning).not.toContain("Client secret");
  expect(screen.getByText(issuer).closest("div")?.textContent).toContain(
    "Removed",
  );
  expect(screen.getByText(previous).closest("div")?.textContent).toContain(
    "Added",
  );
  screen.getByText(/trust this issuer/i);
  await click(button("Cancel"));
  await click(button("Review access"));
  screen.getByText(issuer);
  screen.getByText(/trust this issuer/i);
  await click(button("Enable plugin"));
  const dialog = screen.getByRole("dialog", { name: "Enable plugin?" });
  expect(dialog.textContent).toContain(issuer);
  expect(dialog.textContent).toContain(callbackURL);
  expect(dialog.textContent).toMatch(/linked accounts.*server selection/i);
  expect(dialog.textContent).not.toContain("Select servers");
  expect(api.servers).not.toHaveBeenCalled();
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, state: "enabled", revision: "approved" }),
  );
  await click(button("Approve and enable"));
  expect(
    JSON.parse(String(api.write.mock.calls[0]![1].body)).permissions,
  ).toEqual(["auth.provider"]);
});

test("provider configuration requires a client ID for approval and never echoes the optional secret", async () => {
  const api = await open({ ...loginPlugin, settings: {} });
  tab("Permissions");
  expect(button("Enable plugin").disabled).toBe(true);
  await click(button("Configure"));
  expect(screen.queryByText(/push subscriptions/i)).toBeNull();
  screen.getByText(callbackURL);
  button("Copy URL for Team ID");
  screen.getByText(issuer);
  const client = screen.getByLabelText<HTMLInputElement>("Client ID");
  expect(client.type).toBe("text");
  fireEvent.change(client, { target: { value: "campfire-panel" } });
  const secret = screen.getByLabelText<HTMLInputElement>("Client secret");
  expect(secret.type).toBe("password");
  expect(secret.required).toBe(false);
  fireEvent.change(secret, { target: { value: "secret-for-issuer" } });
  const saved = {
    ...loginPlugin,
    revision: "saved",
    configured_secrets: ["_auth_client_secret"],
  };
  api.write.mockReturnValueOnce(Response.json(saved));
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[0]![1].body)).settings).toEqual(
    {
      _auth_client_id: "campfire-panel",
      _auth_client_secret: "secret-for-issuer",
    },
  );
  expect(button("Enable plugin").disabled).toBe(false);
  tab("Settings");
  expect(screen.getByLabelText<HTMLInputElement>("Client secret").value).toBe(
    "",
  );
  api.write.mockReturnValueOnce(
    Response.json({ ...saved, revision: "preserved" }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[1]![1].body)).settings).toEqual(
    loginPlugin.settings,
  );
  tab("Settings");
  fireEvent.click(
    screen.getByRole("checkbox", {
      name: "Remove saved secret: Client secret",
    }),
  );
  api.write.mockReturnValueOnce(
    Response.json({ ...loginPlugin, revision: "cleared" }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[2]![1].body)).settings).toEqual(
    { ...loginPlugin.settings, _auth_client_secret: "" },
  );
  expect(button("Enable plugin").disabled).toBe(false);
});

test("missing public origin explains unavailable sign-in without blocking other plugin access", async () => {
  await open({
    ...installed,
    manifest: {
      ...installed.manifest,
      id: "example.login",
      permissions: ["auth.provider", "events.power"],
      auth_provider: { issuer },
    },
    settings: { ...installed.settings, ...loginPlugin.settings },
  });
  const warning =
    /sign-in is unavailable.*CAMPFIRE_PUBLIC_URL.*HTTPS.*loopback/i;
  screen.getByText(warning);
  expect(screen.queryByText(/\/api\/v1\/auth\/plugins\//)).toBeNull();
  expect(screen.queryByRole("button", { name: /Copy URL/ })).toBeNull();
  tab("Settings");
  screen.getByText(warning);
  expect(screen.queryByText(/register the callback URL/i)).toBeNull();
  expect(
    screen.getByRole<HTMLInputElement>("checkbox", { name: /Creative/ })
      .disabled,
  ).toBe(false);
  tab("Permissions");
  screen.getByText(warning);
  expect(button("Enable plugin").disabled).toBe(false);
  await click(button("Enable plugin"));
  const dialog = screen.getByRole("dialog", { name: "Enable plugin?" });
  within(dialog).getByText(warning);
  expect(button("Approve and enable").disabled).toBe(false);
  await act(() => i18n.changeLanguage("pt-BR"));
  within(dialog).getByText(
    /login pelo plugin.*indisponível.*CAMPFIRE_PUBLIC_URL/i,
  );
});

test("package fields cannot impersonate Campfire’s provider credentials", async () => {
  await open({
    ...installed,
    manifest: {
      ...installed.manifest,
      id: "example.login",
      permissions: ["auth.provider", "events.power"],
      auth_provider: { issuer },
      settings: [{ key: "credential", type: "secret", label: "Client secret" }],
    },
  });
  tab("Settings");
  within(screen.getByRole("group", { name: "Campfire only" })).getByLabelText(
    "Client secret",
  );
  within(
    screen.getByRole("group", {
      name: "Plugin settings",
      description: /never enter.*client secret/i,
    }),
  ).getByLabelText("Shared with plugin: Client secret");
  screen.getByRole("checkbox", { name: /Creative/ });
});

test("webhook keys gate approval, preserve UTF-8 bytes and stay out of later scope changes", async () => {
  const plugin: Plugin = {
    ...installed,
    manifest: {
      ...installed.manifest,
      actions: [{ id: "deploy", name: "Deploy", triggers: ["webhook"] }],
    },
  };
  const api = await open(plugin);
  const endpoint = `${window.location.origin}/api/v1/public/plugins/relay/webhooks/deploy/`;
  screen.getByText(`${endpoint}one`);
  expect(screen.queryByText(`${endpoint}two`)).toBeNull();
  tab("Permissions");
  expect(button("Enable plugin").disabled).toBe(true);
  await click(button("Configure"));
  const input = screen.getByLabelText<HTMLInputElement>("Webhook signing key");
  expect(input.type).toBe("password");
  const key = "é".repeat(16);
  fireEvent.change(input, { target: { value: key.slice(1) } });
  await click(button("Save changes"));
  expect(api.write).not.toHaveBeenCalled();
  fireEvent.change(input, { target: { value: key } });
  const saved: Plugin = {
    ...plugin,
    revision: "saved",
    configured_secrets: ["credential", "_webhook_secret"],
  };
  api.write.mockReturnValueOnce(Response.json(saved));
  await click(button("Save changes"));
  const first = JSON.parse(String(api.write.mock.calls[0]![1].body));
  expect(first.settings).toEqual({ ...plugin.settings, _webhook_secret: key });
  expect(button("Enable plugin").disabled).toBe(false);
  tab("Settings");
  expect(
    screen.getByLabelText<HTMLInputElement>("Webhook signing key").value,
  ).toBe("");
  fireEvent.click(screen.getByRole("checkbox", { name: /Creative/ }));
  api.write.mockReturnValueOnce(
    Response.json({ ...saved, revision: "scope", server_ids: ["one", "two"] }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[1]![1].body)).settings).toEqual(
    plugin.settings,
  );
});

test("a plugin copying the signing key prompt cannot disguise a shared secret", async () => {
  const label = "Webhook signing key";
  const plugin: Plugin = {
    ...installed,
    manifest: {
      ...installed.manifest,
      actions: [{ id: "deploy", name: "Deploy", triggers: ["webhook"] }],
      settings: [
        {
          key: "credential",
          type: "secret",
          required: true,
          label,
          description: i18n.t("plugins.webhookKeyHelp"),
        },
      ],
    },
    settings: {},
    configured_secrets: ["_webhook_secret", "credential"],
  };
  const api = await open(plugin);
  tab("Settings");
  function campfire() {
    return within(screen.getByRole("group", { name: "Campfire only" }));
  }
  const shared = within(
    screen.getByRole("group", {
      name: "Plugin settings",
      description: /can read every value.*Never enter the webhook signing key/,
    }),
  );
  const key = "a".repeat(32);
  fireEvent.change(campfire().getByLabelText(label), {
    target: { value: key },
  });
  fireEvent.change(shared.getByLabelText(`Shared with plugin: ${label}`), {
    target: { value: "plugin credential" },
  });
  api.write.mockReturnValueOnce(
    Response.json({ ...plugin, revision: "rotated" }),
  );
  await click(button("Save changes"));
  const rotated = JSON.parse(String(api.write.mock.calls[0]![1].body));
  expect(rotated.settings).toEqual({
    _webhook_secret: key,
    credential: "plugin credential",
  });

  tab("Settings");
  fireEvent.click(
    campfire().getByRole("checkbox", {
      name: `Remove saved secret: ${label}`,
    }),
  );
  api.write.mockReturnValueOnce(
    Response.json({
      ...plugin,
      revision: "cleared",
      configured_secrets: ["credential"],
    }),
  );
  await click(button("Save changes"));
  const cleared = JSON.parse(String(api.write.mock.calls[1]![1].body));
  expect(cleared.settings).toEqual({ _webhook_secret: "" });
  expect(button("Enable plugin").disabled).toBe(true);
});

test("multiline secret pastes and drops are rejected before the password field strips line breaks", async () => {
  const api = await open();
  tab("Settings");
  const input = screen.getByLabelText<HTMLInputElement>("Credential");
  expect(input.type).toBe("password");
  expect(
    fireEvent.paste(input, {
      clipboardData: { getData: () => "first\r\nsecond" },
    }),
  ).toBe(false);
  expect(screen.getByRole("alert").textContent).toMatch(/Line breaks/);
  expect(input.value).toBe("");
  fireEvent.change(input, { target: { value: "replacement" } });
  expect(screen.queryByRole("alert")).toBeNull();
  expect(
    fireEvent.drop(input, {
      dataTransfer: { getData: () => "first\nsecond" },
    }),
  ).toBe(false);
  expect(screen.getByRole("alert").textContent).toMatch(/Line breaks/);
  expect(input.value).toBe("replacement");
  fireEvent.change(input, { target: { value: "corrected" } });
  api.write.mockReturnValueOnce(
    Response.json({ ...installed, revision: "saved" }),
  );
  await click(button("Save changes"));
  expect(
    JSON.parse(String(api.write.mock.calls[0]![1].body)).settings.credential,
  ).toBe("corrected");
});

test.each(["installed", "disabled", "faulted"] as const)(
  "%s plugins can save scope before required settings are complete",
  async (state) => {
    const plugin: Plugin = {
      ...installed,
      state,
      manifest: {
        ...installed.manifest,
        settings: [
          { key: "message", type: "string", required: true },
          { key: "limit", type: "integer", required: true },
          { key: "credential", type: "secret", required: true },
        ],
      },
      settings: {},
      configured_secrets: [],
    };
    const api = await open(plugin);
    api.write.mockReturnValueOnce(
      Response.json({ ...plugin, revision: "saved", server_ids: [] }),
    );
    tab("Settings");
    fireEvent.click(screen.getByRole("checkbox", { name: /Survival/ }));
    await click(button("Save changes"));
    expect(JSON.parse(String(api.write.mock.calls[0]![1].body))).toEqual({
      digest: plugin.digest,
      settings: {},
      server_ids: [],
    });
    expect(button("Enable plugin").disabled).toBe(true);
  },
);

test.each([404, 409, 412])(
  "a stalled refresh after a %i releases the drawer without losing edits",
  async (status) => {
    const api = await open();
    draft();
    api.write.mockReturnValueOnce(
      Response.json({ error: "Stale plugin" }, { status }),
    );
    api.list.mockImplementationOnce(stalledRead);
    fakeReadTimeouts();
    await click(button("Save changes"));
    const close = screen.getByText<HTMLButtonElement>("Close");
    expect(close.disabled).toBe(true);
    await act(() => vi.advanceTimersByTimeAsync(API_READ_TIMEOUT_MS));
    expectDraft();
    expect(close.disabled).toBe(false);
    await click(close);
    await click(button("Discard changes"));
    expect(screen.queryByRole("dialog")).toBeNull();
  },
);

test("saving scope preserves raw values and leaves unset switches and saved secrets omitted", async () => {
  const api = await open();
  api.write.mockReturnValueOnce(
    Response.json({
      ...installed,
      revision: "saved",
      server_ids: ["one", "two"],
    }),
  );
  tab("Settings");
  fireEvent.click(screen.getByRole("checkbox", { name: /Creative/ }));
  await click(button("Save changes"));
  const request = api.write.mock.calls[0]![1];
  expect(new Headers(request.headers).get("If-Match")).toBe(
    `"${installed.revision}"`,
  );
  expect(JSON.parse(String(request.body))).toEqual({
    digest: installed.digest,
    settings: installed.settings,
    server_ids: ["one", "two"],
  });
  draft();
  const toggle = screen.getByRole("switch", { name: "Optional" });
  fireEvent.click(toggle);
  fireEvent.click(toggle);
  api.inventory = [{ ...installed, revision: "concurrent" }];
  api.write.mockReturnValueOnce(
    Response.json({ error: "Conflict" }, { status: 412 }),
  );
  await click(button("Save changes"));
  const stale = api.write.mock.calls[1]![1];
  expect(new Headers(stale.headers).get("If-Match")).toBe('"saved"');
  expect(JSON.parse(String(stale.body)).settings).toEqual({
    ...installed.settings,
    optional: false,
    message: "draft\nmessage",
    credential: "replacement",
  });
  expectDraft();
  expect(screen.getByRole("alert").textContent).toMatch(/plugin has changed/);
});

test("approval describes field presence and cannot follow a changed revision with the same digest", async () => {
  const api = await open();
  for (const item of screen.getAllByRole("tab")) {
    const panel = document.getElementById(item.getAttribute("aria-controls")!);
    expect(panel?.getAttribute("aria-labelledby")).toBe(item.id);
    expect(panel?.hidden).toBe(item.getAttribute("aria-selected") === "false");
  }
  tab("Permissions");
  await click(button("Enable plugin"));
  const approval = screen.getByRole("dialog", { name: "Enable plugin?" });
  expect(approval.textContent).toContain("operation_id: field exists");
  expect(approval.textContent).toContain("state = running");
  api.inventory = [{ ...installed, revision: "reconfigured" }];
  await poll();
  expect(button("Approve and enable").disabled).toBe(true);
  expect(within(approval).getByRole("alert").textContent).toMatch(
    /plugin has changed/,
  );
  await click(button("Cancel"));
  await click(button("Reload plugin"));
  await click(button("Enable plugin"));
  api.write.mockReturnValueOnce(
    Response.json({ ...installed, state: "enabled", revision: "approved" }),
  );
  await click(button("Approve and enable"));
  const request = api.write.mock.calls[0]![1];
  expect(new Headers(request.headers).get("If-Match")).toBe('"reconfigured"');
  expect(JSON.parse(String(request.body))).toEqual({
    digest: installed.digest,
    permissions: installed.manifest.permissions,
    hosts: [],
  });
});

const guide = { id: "guide", name: "Camp guide", entry: "ui/index.html" };
const sidebar: Plugin = {
  ...installed,
  manifest: {
    ...installed.manifest,
    permissions: ["ui.pages"],
    subscriptions: [],
    settings: [],
    pages: [{ ...guide, location: "sidebar" }],
  },
  server_ids: [],
  settings: {},
  configured_secrets: [],
};

test("a sidebar-only plugin with an update URL can opt out without configuring servers", async () => {
  const api = await open(
    {
      ...sidebar,
      manifest: {
        ...sidebar.manifest,
        update_url: "https://publisher.example/relay.zip",
      },
    },
    [{ ...unchecked, automatic: true }],
  );
  tab("Settings");
  await click(dailyChecks());
  expect(api.write).not.toHaveBeenCalled();
  api.updates = [unchecked];
  api.write.mockReturnValueOnce(Response.json(api.inventory[0]));
  await click(button("Save changes"));
  expect(api.servers).not.toHaveBeenCalled();
  expect(JSON.parse(String(api.write.mock.calls[0]![1].body))).toEqual({
    digest: sidebar.digest,
    settings: {},
    server_ids: [],
    automatic: false,
  });
  tab("Settings");
  expect(dailyChecks().checked).toBe(false);
});

test("sidebar-only approval discloses browser code and does not require server assignments", async () => {
  const api = await open(sidebar);
  expect(screen.getByText("Camp guide").closest("div")?.textContent).toContain(
    "Sidebar page",
  );
  expect(screen.queryByRole("tab", { name: "Settings" })).toBeNull();
  await click(button("Review access"));
  expect(screen.getByText(/all signed-in users/).textContent).toContain(
    "isolated frame",
  );
  await click(button("Enable plugin"));
  const dialog = screen.getByRole("dialog", { name: "Enable plugin?" });
  expect(dialog.textContent).toContain("Camp guide");
  expect(dialog.textContent).toContain("authors you trust");
  expect(dialog.textContent).not.toContain("Select servers");
  expect(dialog.textContent).not.toContain("secrets");
  api.write.mockReturnValueOnce(
    Response.json({ ...sidebar, state: "enabled", revision: "approved" }),
  );
  await click(button("Approve and enable"));
  const request = api.write.mock.calls[0]![1];
  expect(JSON.parse(String(request.body)).permissions).toEqual(["ui.pages"]);
  await click(button("Disable plugin"));
  const disable = screen.getByRole("dialog", { name: "Disable plugin?" });
  expect(disable.textContent).toContain("no longer be available");
  expect(disable.textContent).not.toMatch(/runs|schedules/i);
});

test("a plugin with a sidebar and an event handler can configure its handler", async () => {
  const api = await open({
    ...sidebar,
    manifest: {
      ...sidebar.manifest,
      permissions: ["ui.pages", "events.power"],
      settings: [
        { key: "title", type: "string", label: "Title", required: true },
      ],
    },
  });
  await click(button("Configure"));
  fireEvent.click(screen.getByRole("checkbox", { name: /Creative/ }));
  fireEvent.change(screen.getByLabelText("Title"), {
    target: { value: "Summer" },
  });
  api.write.mockReturnValueOnce(
    Response.json({
      ...api.inventory[0],
      settings: { title: "Summer" },
      server_ids: ["two"],
      revision: "configured",
    }),
  );
  await click(button("Save changes"));
  const request = api.write.mock.calls[0]![1];
  expect(JSON.parse(String(request.body))).toMatchObject({
    settings: { title: "Summer" },
    server_ids: ["two"],
  });
  expect(button("Enable plugin").disabled).toBe(false);
  await click(button("Enable plugin"));
  const dialog = screen.getByRole("dialog", { name: "Enable plugin?" });
  expect(dialog.textContent).toContain("WebAssembly handler");
  expect(dialog.textContent).toContain("all signed-in users");
});

test("moving a sidebar page to a server tab changes the reviewed audience and allows assignments", async () => {
  const api = await open({
    ...sidebar,
    manifest: {
      ...sidebar.manifest,
      pages: [{ ...guide, location: "server" }],
    },
    previous_manifest: { ...sidebar.manifest, version: "0.9.0" },
  });
  await chooseAction("Roll back");
  const page = screen.getByText("Camp guide").closest("div");
  expect(page?.textContent).toContain("Changed");
  expect(page?.textContent).toContain("Sidebar page");
  expect(screen.getByText(/all signed-in users/)).toBeTruthy();
  await click(button("Cancel"));
  tab("Settings");
  expect(screen.getByText(/everyone who can view/).textContent).toContain(
    "assigned servers",
  );
  fireEvent.click(screen.getByRole("checkbox", { name: /Creative/ }));
  api.write.mockReturnValueOnce(
    Response.json({
      ...api.inventory[0],
      server_ids: ["two"],
      revision: "assigned",
    }),
  );
  await click(button("Save changes"));
  await click(button("Enable plugin"));
  const dialog = screen.getByRole("dialog", { name: "Enable plugin?" });
  expect(dialog.textContent).toContain("Server console tab");
  expect(dialog.textContent).toContain("Creative (two)");
  expect(dialog.textContent).toContain(
    "everyone who can view the assigned servers",
  );
  expect(dialog.textContent).not.toContain("all signed-in users");
});

test("required false and zero values can be saved and approved", async () => {
  const plugin: Plugin = {
    ...installed,
    manifest: {
      ...installed.manifest,
      settings: [
        { key: "limit", type: "integer", label: "Limit", required: true },
        { key: "verbose", type: "boolean", label: "Verbose", required: true },
      ],
    },
    settings: {},
  };
  const api = await open(plugin);
  tab("Settings");
  fireEvent.change(screen.getByLabelText("Limit"), { target: { value: "0" } });
  const settings = { limit: 0, verbose: false };
  api.write.mockReturnValueOnce(
    Response.json({ ...plugin, settings, revision: "saved" }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[0]![1].body)).settings).toEqual(
    settings,
  );
  expect(button("Enable plugin").disabled).toBe(false);
});

test("clearing an optional integer omits it rather than sending zero", async () => {
  const api = await open();
  tab("Settings");
  fireEvent.change(screen.getByLabelText("Limit"), { target: { value: "" } });
  await click(screen.getByRole("switch", { name: "Verbose" }));
  const settings = { message: installed.settings.message, verbose: true };
  api.write.mockReturnValueOnce(
    Response.json({ ...installed, settings, revision: "saved" }),
  );
  await click(button("Save changes"));
  expect(JSON.parse(String(api.write.mock.calls[0]![1].body)).settings).toEqual(
    settings,
  );
});

test("a missing required setting named constructor blocks approval", async () => {
  await open({
    ...installed,
    manifest: {
      ...installed.manifest,
      settings: [{ key: "constructor", type: "string", required: true }],
    },
    settings: {},
  });
  tab("Permissions");
  expect(button("Enable plugin").disabled).toBe(true);
});

test.each(["Update plugin", "Roll back"])(
  "%s warns only about incompatible configured keys, not their values",
  async (action) => {
    const target = [
      { key: "message", type: "integer" },
      { key: "limit", type: "integer" },
      { key: "verbose", type: "boolean" },
    ] as const;
    const actions = [
      {
        id: "report",
        name: "Send report",
        triggers: ["schedule" as const],
        suggested_cron: "0 7 * * *",
      },
    ];
    const api = await open({
      ...installed,
      manifest: {
        ...installed.manifest,
        actions: [
          {
            id: "report",
            name: "Send report",
            triggers: ["manual", "webhook"],
          },
          { id: "check", name: "Run check", triggers: ["schedule"] },
        ],
      },
      configured_secrets: ["credential", "_webhook_secret"],
      previous_manifest: {
        ...installed.manifest,
        version: "0.9.0",
        actions,
        settings: [...target],
      },
    });
    await chooseAction(
      action === "Update plugin" ? "Update from file" : action,
    );
    if (action === "Update plugin") {
      api.write.mockReturnValueOnce(
        Response.json({
          ...installed.manifest,
          version: "2.0.0",
          actions,
          settings: target,
        }),
      );
      const file = new File(["package"], "relay.campfire-plugin");
      await act(async () => {
        fireEvent.change(screen.getByLabelText("Plugin package"), {
          target: { files: [file] },
        });
      });
    }
    expect(
      screen.getByText(/operation_id: field exists/).textContent,
    ).toContain("state = running");
    const report = screen.getByText("Send report").closest("div")!;
    expect(report.textContent).toContain("Changed");
    expect(report.textContent).toContain("Scheduled");
    expect(report.textContent).toContain("0 7 * * *");
    expect(screen.getByText("Run check").closest("div")?.textContent).toContain(
      "Removed",
    );
    const warning = screen.getByRole("alert").textContent;
    expect(warning).toContain("permanently delete");
    expect(warning).toContain("message, credential");
    expect(warning).toContain("Webhook signing key");
    expect(warning).not.toMatch(/first|second|limit|optional|verbose/);
    api.write.mockReturnValueOnce(
      Response.json({ ...installed, revision: "replaced" }),
    );
    await click(button(action));
    expect(
      new Headers(api.write.mock.calls.at(-1)![1].headers).get("If-Match"),
    ).toBe(`"${installed.revision}"`);
  },
);

test("a storage write reports execution progress rather than message delivery", async () => {
  const api = await open({
    ...installed,
    state: "enabled",
    manifest: {
      ...installed.manifest,
      permissions: ["events.power", "storage"],
    },
  });
  const run: PluginRun = {
    id: 42,
    revision: "attempt",
    server_id: "one",
    event_id: "power-42",
    type: "power",
    state: "sending",
    attempts: 1,
    can_retry: false,
    created_at: 1,
    updated_at: 1,
  };
  api.runs = [run];
  await click(screen.getByRole("tab", { name: "Activity" }));
  const row = () => screen.getByRole("row", { name: /power-42/ });
  expect(row().textContent).toContain("Running");
  api.runs = [{ ...run, state: "delivered", updated_at: 2 }];
  await poll();
  expect(row().textContent).toContain("Succeeded");
});

test("a successful webhook run can have a blocked server action", async () => {
  const api = await open({
    ...installed,
    state: "enabled",
    manifest: {
      ...installed.manifest,
      permissions: ["servers.power"],
      actions: [{ id: "deploy", name: "Deploy", triggers: ["webhook"] }],
    },
    configured_secrets: ["_webhook_secret"],
  });
  expect(screen.queryByRole("button", { name: "Run now" })).toBeNull();
  api.runs = [
    {
      id: 42,
      revision: "attempt",
      server_id: "one",
      event_id: "webhook-42",
      type: "webhook",
      state: "delivered",
      attempts: 1,
      can_retry: false,
      server_action: ServerAction.Kill,
      server_action_outcome: "cooldown",
      created_at: 1,
      updated_at: 2,
    },
  ];
  await click(screen.getByRole("tab", { name: "Activity" }));
  const row = screen.getByRole("row", { name: /webhook-42/ });
  expect(row.textContent).toContain("Succeeded");
  expect(row.textContent).toContain("Forced stop · Request blocked");
});

test("accepted webhook runs link only to available operations and keep their IDs", async () => {
  const api = await open({ ...installed, state: "enabled" });
  const run: PluginRun = {
    id: 42,
    revision: "attempt",
    server_id: "one",
    event_id: "webhook-42",
    type: "webhook",
    state: "delivered",
    attempts: 1,
    can_retry: false,
    server_action: ServerAction.Restart,
    server_action_outcome: "accepted",
    operation_id: "restart-42",
    created_at: 1,
    updated_at: 2,
  };
  api.runs = [{ ...run, operation_available: true }];
  await click(screen.getByRole("tab", { name: "Activity" }));
  const row = () => within(screen.getByRole("row", { name: /webhook-42/ }));
  expect(
    row()
      .getByRole("link", { name: /Request accepted/ })
      .getAttribute("href"),
  ).toBe("#servers/one/activity?kind=operations&entry=operation%3Arestart-42");

  for (const unavailable of [run, { ...run, operation_available: false }]) {
    api.runs = [unavailable];
    await poll();
    expect(row().queryByRole("link")).toBeNull();
    row().getByText(/Request accepted\. Operation restart-42 is unavailable\./);
  }
});

test("a rate-limited inbox message does not make a successful run retryable", async () => {
  const api = await open({ ...installed, state: "enabled" });
  api.runs = [
    {
      id: 42,
      revision: "attempt",
      server_id: "one",
      event_id: "power-42",
      type: "power",
      state: "delivered",
      attempts: 1,
      can_retry: false,
      notice_outcome: "rate_limited",
      created_at: 1,
      updated_at: 2,
    },
  ];
  await click(screen.getByRole("tab", { name: "Activity" }));
  const row = screen.getByRole("row", { name: /power-42/ });
  expect(row.textContent).toContain("Succeeded");
  expect(row.textContent).toContain(
    "Notification suppressed: rate limit reached",
  );
  expect(within(row).queryByRole("button")).toBeNull();
});

test("a queue that fills after review refreshes activity, not the plugin draft", async () => {
  const api = await open({ ...installed, state: "enabled" });
  const failed: PluginRun = {
    id: 42,
    revision: "attempt",
    server_id: "one",
    event_id: "power-42",
    type: "power",
    state: "failed",
    attempts: 1,
    can_retry: true,
    created_at: 1,
    updated_at: 1,
  };
  api.runs = [failed];
  await click(screen.getByRole("tab", { name: "Activity" }));
  api.runs = [
    { ...failed, can_retry: false, retry_blocked: "Queue at capacity" },
  ];
  api.write.mockReturnValueOnce(
    Response.json(
      { code: "plugin.queue_full", error: "Queue filled after review" },
      { status: 409 },
    ),
  );
  await click(button("Retry"));
  expect(screen.getByRole("alert").textContent).toContain("Queue filled");
  screen.getByText("Queue at capacity");
  expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  expect(api.list).toHaveBeenCalledTimes(1);
  api.runs = [failed];
  await poll();
  expect(button("Retry").disabled).toBe(false);
  expect(api.write).toHaveBeenCalledTimes(1);
});

test("retry uses the reviewed revision and stops after a partial failure", async () => {
  const plugin = { ...installed, state: "enabled" } as const;
  const api = await open(plugin);
  api.inventory = [{ ...plugin, failures: 1, error: "Delivery failed" }];
  await poll();
  expect(screen.getByText("Delivery failed")).toBeDefined();
  const run: PluginRun = {
    revision: "failed-run",
    id: 42,
    server_id: "one",
    event_id: "power-42",
    type: "power",
    state: "failed",
    attempts: 1,
    can_retry: true,
    created_at: 1,
    updated_at: 1,
  };
  api.runs = [run];
  await act(async () => {
    tab("Activity");
  });
  const error = "A request failed. Retrying could repeat a completed request.";
  api.runs = [
    {
      ...run,
      revision: "partial-run",
      can_retry: false,
      error,
      retry_blocked: error,
    },
  ];
  api.write.mockImplementation(() => new Response(null, { status: 204 }));
  await click(button("Retry"));
  screen.getByText(error);
  expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  expect(api.write).toHaveBeenCalledTimes(1);
  expect(new Headers(api.write.mock.calls[0]![1].headers).get("If-Match")).toBe(
    '"failed-run"',
  );
});
