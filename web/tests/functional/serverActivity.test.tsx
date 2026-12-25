import { Permission } from "../../src/contracts/permissions";
import {
  RuntimeState,
  ActivityFilterKind,
  ExecutionState,
} from "../../src/contracts/domains";
import jobs from "../../../backend/internal/campfire/api/testdata/jobs.json";
import { pageFixture } from "../pageFixture";
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  expect,
  test,
  vi,
} from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StrictMode, type ComponentProps } from "react";
import { ServerActivity } from "../../src/components/servers/ServerActivity";
import { GameEventDetails } from "../../src/components/activity/GameEventDetails";
import { ActivityDetailsDrawer } from "../../src/components/activity/ActivityDetailsDrawer";
import { ActivityFilters } from "../../src/components/activity/ActivityFilters";
import {
  activityFilterFromQuery,
  readActivityDetails,
  serverActivityURL,
  type ActivityFilter,
} from "../../src/api/serverActivity";
import type { AuthState } from "../../src/api/auth";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { authenticatedSession, serverFixture } from "../fixtures";

const authentication = vi.hoisted(() => ({
  session: null as AuthState | null,
}));
vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: authentication.session }),
}));
beforeEach(() => {
  authentication.session = null;
});

vi.mock("../../src/components/forms/Select", () => ({
  Select: ({
    onValueChange,
    ...props
  }: ComponentProps<"select"> & { onValueChange: (value: string) => void }) => (
    <select
      {...props}
      onChange={(event) => onValueChange(event.target.value)}
    />
  ),
}));
const dialogMethods = Object.getOwnPropertyDescriptors(
  HTMLDialogElement.prototype,
);
beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.setAttribute("open", "");
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.removeAttribute("open");
      },
    },
  });
});
afterAll(() => {
  for (const name of ["showModal", "close"]) {
    const original = dialogMethods[name];
    if (original)
      Object.defineProperty(HTMLDialogElement.prototype, name, original);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, name);
  }
});
afterEach(() => vi.useRealTimers());
const server = serverFixture({
  id: "game",
  name: "Test server",
  permissions: [Permission.ServerView],
  status: RuntimeState.Running,
});
const choices = {
  game: {
    types: ["game.announcement", "player.joined"],
    fields: { message: ["<script>alert(1)</script>"], player: ["Alex"] },
    field_labels: {
      "game.announcement": { message: "Announcement text" },
      "player.joined": { player: "Player name" },
    },
  },
};
const event = {
  id: 3,
  server_id: "game",
  spark_id: "node",
  event_id: "event-3",
  type: "game.announcement",
  title: "A new adventure",
  occurred_at: "2026-10-24T00:00:00Z",
  received_at: 1792800000,
  data: { message: "<script>alert(1)</script>" },
  field_labels: { message: "Announcement text" },
};
const entry = {
  key: "game_event:3",
  kind: "game",
  source_available: false,
  created_at: event.received_at,
  title: event.title,
  state: "",
  notification_count: 0,
};
const details = {
  ...entry,
  game_event: event,
  can_retry_operation: false,
};
const operation = {
  id: "old",
  schedule_id: "",
  retry_of: "",
  trigger: "manual",
  recurring: false,
  server_id: "game",
  server_name: "Test",
  user_id: 1,
  username: "admin",
  action: "restart",
  state: "failed",
  message: "Original attempt failed",
  created_at: 1700000000,
  started_at: 1700000000,
  finished_at: 1700000001,
};
function start(filter: ActivityFilter = {}) {
  replaceCurrentRoute(serverActivityURL("game", filter).slice(1));
  return render(<ServerActivity server={server} />);
}

test("Activity paginates, keeps game filters in its URL and renders event data as text", async () => {
  const queries: URL[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), "https://panel.test");
    if (url.pathname.endsWith("/filters")) return Response.json(choices);
    if (!url.pathname.endsWith("/activity")) return Response.json(details);
    queries.push(url);
    return Response.json(
      url.searchParams.get("page") === "2"
        ? pageFixture([], 2, 51)
        : pageFixture([entry], 1, 51),
    );
  });
  const user = userEvent.setup();
  const view = start();
  await screen.findByRole("button", { name: event.title });
  await user.click(screen.getByRole("button", { name: event.title }));
  await screen.findByRole("dialog", { name: event.title });
  expect(screen.getByText("<script>alert(1)</script>")).toBeDefined();
  expect(screen.getByText("Announcement text")).toBeDefined();
  expect(view.container.querySelector("script")).toBeNull();
  await user.click(screen.getAllByRole("button", { name: "Close" }).at(-1)!);
  await user.click(screen.getByRole("button", { name: "Next" }));
  await screen.findByRole("heading", {
    name: "No activity matches these filters.",
  });
  expect(queries.at(-1)?.searchParams.get("page")).toBe("2");
  await user.click(screen.getByRole("button", { name: "Previous" }));
  await screen.findByRole("button", { name: event.title });
  await user.selectOptions(screen.getByLabelText("Activity type"), "game");
  await user.selectOptions(
    await screen.findByLabelText("Event type"),
    "player.joined",
  );
  await user.click(screen.getByRole("button", { name: "Add field filter" }));
  expect(
    screen.getByRole("option", { name: "Player name" }).getAttribute("value"),
  ).toBe("player");
  await user.selectOptions(screen.getByLabelText("Event field"), "player");
  await user.selectOptions(screen.getByLabelText("Field value"), "Alex");
  await user.click(screen.getByRole("button", { name: "Apply filters" }));
  await waitFor(() =>
    expect(queries.at(-1)?.searchParams.get("data.player")).toBe("Alex"),
  );
  expect(queries.at(-1)?.searchParams.get("type")).toBe("player.joined");
  expect(queries.at(-1)?.searchParams.get("page")).toBe("1");
});

test("Activity reports request failures and retries", async () => {
  let failed = false;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      if (String(input).includes("/filters?")) return Response.json(choices);
      if (!failed) {
        failed = true;
        throw new TypeError("Connection unavailable");
      }
      return Response.json(pageFixture([entry]));
    });
  start();
  expect((await screen.findByRole("alert")).textContent).toContain(
    "Connection to Campfire interrupted.",
  );
  await userEvent
    .setup()
    .click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByRole("button", { name: event.title });
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("game details render protected image and clip attachments without autoplay", () => {
  const view = render(
    <GameEventDetails
      event={{
        ...event,
        attachments: [
          {
            id: "shot",
            name: "world.png",
            content_type: "image/png",
            size: 1024,
          },
          {
            id: "clip",
            name: "moment.webm",
            content_type: "video/webm",
            size: 4096,
          },
        ],
      }}
    />,
  );
  expect(
    screen.getByRole("img", { name: "world.png" }).getAttribute("src"),
  ).toBe("/api/v1/servers/game/events/3/media/shot");
  expect(screen.getByText("1 KiB")).toBeDefined();
  expect(screen.getByText("4 KiB")).toBeDefined();
  expect(
    screen
      .getByRole("link", { name: "Download world.png" })
      .getAttribute("href"),
  ).toBe("/api/v1/servers/game/events/3/media/shot?download=1");
  const video = view.container.querySelector("video");
  expect(video?.hasAttribute("controls")).toBe(true);
  expect(video?.hasAttribute("autoplay")).toBe(false);
  expect(video?.getAttribute("preload")).toBe("metadata");
  expect(video?.querySelector("source")?.getAttribute("src")).toBe(
    "/api/v1/servers/game/events/3/media/clip",
  );
});

test("related notifications distinguish text, image and video messages", async () => {
  const messages = [
    {},
    { attachment_name: "world.png", attachment_content_type: "image/png" },
    { attachment_name: "moment.webm", attachment_content_type: "video/webm" },
  ].map((attachment, index) => ({
    ...entry,
    ...attachment,
    key: `integration_message:${index + 1}`,
    kind: "notification",
    state: "delivered",
    provider: "discord",
    destination: "400",
  }));
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) =>
    Response.json(
      new URL(String(input), "https://panel.test").pathname.endsWith(
        "/notifications",
      )
        ? pageFixture(messages)
        : { ...details, notification_count: 3 },
    ),
  );
  render(
    <ActivityDetailsDrawer
      server={server}
      entryKey={entry.key}
      onOpen={vi.fn()}
      onClose={vi.fn()}
      onChanged={async () => {}}
    />,
  );
  const table = await screen.findByRole("table", { name: "Notifications" });
  expect(within(table).getByText("Text message")).toBeDefined();
  expect(within(table).getByText("Image · world.png")).toBeDefined();
  expect(within(table).getByText("Video · moment.webm")).toBeDefined();
});

test("job details show the job columns and omit the current server from the row", async () => {
  const job = jobs.find((item) => item.type === "transfer")!;
  const key = `job:${job.id}`;
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    Response.json({
      ...entry,
      key,
      kind: "job",
      title: job.type,
      state: job.status,
      job,
    }),
  );
  render(
    <ActivityDetailsDrawer
      server={server}
      entryKey={key}
      onOpen={vi.fn()}
      onClose={vi.fn()}
      onChanged={async () => {}}
    />,
  );
  const table = within(await screen.findByRole("table", { name: "Jobs" }));
  const headers = table.getAllByRole("columnheader");
  expect(headers.map((cell) => cell.textContent)).toEqual([
    "Job",
    "Status",
    "Created",
    "Actions",
  ]);
  for (const header of headers)
    expect(header.getAttribute("scope")).toBe("col");
  expect(table.getByRole("row", { name: `Transfer ${job.id}` })).toBeDefined();
  expect(table.queryByText(job.source_name)).toBeNull();
});

test.each([true, false])(
  "operation initiator resource link respects user-management access %s",
  async (allowed) => {
    authentication.session = {
      ...authenticatedSession,
      admin: allowed,
      permissions: allowed ? [Permission.UsersManage] : [],
    };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        ...entry,
        key: "operation:old",
        kind: "operation",
        title: "restart",
        state: "failed",
        operation,
        can_retry_operation: false,
      }),
    );
    render(
      <ActivityDetailsDrawer
        server={server}
        entryKey="operation:old"
        onOpen={vi.fn()}
        onClose={vi.fn()}
        onChanged={async () => {}}
      />,
    );
    await screen.findByText("admin");
    const link = screen.queryByRole("link", { name: "admin" });
    if (allowed) expect(link?.getAttribute("href")).toBe("#users/1");
    else expect(link).toBeNull();
  },
);

test("monitoring alerts are source activity with related notification delivery", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) =>
    Response.json(
      new URL(String(input), "https://panel.test").pathname.endsWith(
        "/notifications",
      )
        ? pageFixture([
            {
              ...entry,
              key: "notification:1",
              kind: "notification",
              title: "Test server — CPU alert",
              state: "created",
              source_key: "monitoring_alert:cpu",
              source_available: true,
            },
          ])
        : {
            ...entry,
            key: "monitoring_alert:cpu",
            kind: "alert",
            state: "raised",
            title: "Test server — CPU alert",
            notification_count: 1,
            monitoring_alert: {
              id: "cpu",
              target_type: "server",
              target_id: server.id,
              code: "CPU",
              kind: "alert",
              severity: "warning",
              title: "Test server — CPU alert",
              body: "CPU usage exceeded the configured threshold.",
              created_at: entry.created_at,
            },
            can_retry_operation: false,
          },
    ),
  );
  render(
    <ActivityDetailsDrawer
      server={server}
      entryKey="monitoring_alert:cpu"
      onOpen={vi.fn()}
      onClose={vi.fn()}
      onChanged={async () => {}}
    />,
  );
  expect(
    await screen.findByText("CPU usage exceeded the configured threshold."),
  ).toBeDefined();
  expect(screen.getByText("Raised")).toBeDefined();
  expect(
    await screen.findByRole("table", { name: "Notifications" }),
  ).toBeDefined();
  expect(screen.queryByRole("button", { name: "Dismiss alert" })).toBeNull();
});

test.each([
  {
    ...details,
    game_event: {
      ...event,
      attachments: [
        {
          id: "https://evil.test/shot",
          name: "world.svg",
          content_type: "image/svg+xml",
          size: 1024,
        },
      ],
    },
  },
  { ...details, game_event: { ...event, server_id: "other" } },
  { ...details, game_event: { ...event, id: 4 } },
  { ...entry, alert: { id: "different-alert" } },
  {
    ...entry,
    can_retry_operation: false,
    notification: {
      message_id: 1,
      name: "Discord",
      body: "",
      attempts: 0,
      next_attempt_at: 0,
      delivered_at: 0,
      error: "",
      can_retry: false,
      external_url: "javascript:alert(1)",
    },
  },
])(
  "Activity rejects invalid media, foreign server data and unsafe external links",
  async (value) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(value));
    await expect(
      readActivityDetails("game", entry.key, new AbortController().signal),
    ).rejects.toThrow("Unexpected activity response");
  },
);

test("filter choices retry independently while Activity remains available", async () => {
  let failed = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    if (!String(input).includes("/filters?"))
      return Response.json(pageFixture([entry]));
    if (!failed) {
      failed = true;
      throw new TypeError("Choices unavailable");
    }
    return Response.json(choices);
  });
  start({ kind: ActivityFilterKind.Game });
  await screen.findByRole("button", { name: event.title });
  await screen.findByText("Connection to Campfire interrupted.");
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Try again" }));
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  await user.selectOptions(screen.getByLabelText("Activity type"), "game");
  await user.click(
    await screen.findByRole("button", { name: "Add field filter" }),
  );
  await user.selectOptions(screen.getByLabelText("Event field"), "player");
  await user.selectOptions(screen.getByLabelText("Field value"), "Alex");
  await user.selectOptions(screen.getByLabelText("Event field"), "message");
  expect(
    (screen.getByLabelText("Field value") as HTMLSelectElement).value,
  ).toBe("");
});

test.each([
  ["", {}],
  ["page=0&page_size=0", {}],
  ["page=1.5&page_size=bad", {}],
  ["page=21474837&page_size=1", { page_size: 1 }],
  ["page=3&page_size=101", { page: 3 }],
  ["page=1&page_size=20", { page: 1, page_size: 20 }],
  ["page=21474836&page_size=100", { page: 21474836, page_size: 100 }],
])("Activity keeps only valid page fields from '%s'", (query, expected) => {
  const filter = activityFilterFromQuery(
    new URLSearchParams(`search=restart&${query}`),
  );
  expect(filter).toStrictEqual({ kind: "", search: "restart", ...expected });
});

test.each(["9007199254740991", "253402300800", "-1", "Infinity", "NaN", "1.5"])(
  "invalid Activity date %s is ignored without breaking the filters",
  (value) => {
    const filter = activityFilterFromQuery(
      new URLSearchParams({ from: value, to: value }),
    );
    expect(filter.from).toBeUndefined();
    expect(filter.to).toBeUndefined();
    render(
      <ActivityFilters filter={filter} choices={undefined} onApply={vi.fn()} />,
    );
    expect(
      (screen.getByLabelText("Recorded after") as HTMLInputElement).value,
    ).toBe("");
  },
);

test("valid Activity date bounds survive URL parsing", () => {
  const filter = activityFilterFromQuery(
    new URLSearchParams("from=1&to=253402300799"),
  );
  expect(filter.from).toBe(1);
  expect(filter.to).toBe(253402300799);
});

test("selected event fields and values remain visible after discovery expires", async () => {
  const apply = vi.fn();
  const filter = {
    kind: ActivityFilterKind.Game,
    type: "player.joined",
    fields: { player: "Retired player" },
  };
  const view = render(
    <ActivityFilters filter={filter} choices={choices} onApply={apply} />,
  );
  expect(
    (screen.getByLabelText("Field value") as HTMLSelectElement).value,
  ).toBe("Retired player");
  expect(screen.getByRole("option", { name: "Player name" })).toBeDefined();
  view.rerender(
    <ActivityFilters
      filter={filter}
      choices={{ ...choices, game: { types: [], fields: {} } }}
      onApply={apply}
    />,
  );
  expect(
    (screen.getByLabelText("Event field") as HTMLSelectElement).value,
  ).toBe("player");
  expect(
    (screen.getByLabelText("Field value") as HTMLSelectElement).value,
  ).toBe("Retired player");
  await userEvent
    .setup()
    .click(screen.getByRole("button", { name: "Apply filters" }));
  expect(apply).toHaveBeenCalledWith(
    expect.objectContaining({ fields: filter.fields }),
  );
});

test("operations can be filtered by queued status", async () => {
  const apply = vi.fn();
  const kind = ActivityFilterKind.Operations;
  render(
    <ActivityFilters filter={{ kind }} choices={choices} onApply={apply} />,
  );
  const user = userEvent.setup();
  await user.selectOptions(screen.getByLabelText("Status"), "Queued");
  await user.click(screen.getByRole("button", { name: "Apply filters" }));
  expect(apply).toHaveBeenCalledWith(
    expect.objectContaining({ kind, state: ExecutionState.Queued }),
  );
});

test("queued operations refresh promptly until they finish", async () => {
  vi.useFakeTimers();
  let state = ExecutionState.Queued;
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    Response.json(
      pageFixture([
        {
          ...entry,
          key: "operation:old",
          kind: "operation",
          title: "restart",
          state,
        },
      ]),
    ),
  );
  await act(async () => {
    start({ kind: ActivityFilterKind.Operations });
  });
  expect(screen.getByRole("table").textContent).toContain("Queued");
  state = ExecutionState.Succeeded;
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2000);
  });
  expect(screen.getByRole("table").textContent).toContain("Succeeded");
});

test.each([
  { state: "pending", label: "Pending", deliveryCheckPending: false },
  { state: "uncertain", label: "Unconfirmed", deliveryCheckPending: true },
])(
  "older Activity pages poll $state deliveries while work is active",
  async ({ state, label, deliveryCheckPending }) => {
    vi.useFakeTimers();
    let requests = 0;
    const queued = {
      ...entry,
      key: "integration_message:1",
      kind: "notification",
      title: "Queued delivery",
      state,
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      if (String(input).includes("/filters?")) return Response.json(choices);
      requests++;
      return Response.json(
        pageFixture(
          [
            {
              ...queued,
              state: requests >= 4 ? "delivered" : state,
              delivery_check_pending: deliveryCheckPending && requests < 4,
            },
          ],
          2,
          51,
        ),
      );
    });
    await act(async () => {
      start({ page: 2 });
    });
    expect(screen.getByRole("table").textContent).toContain(label);
    const initial = requests;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(requests).toBeGreaterThan(initial);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(4000);
    });
    expect(screen.getByRole("table").textContent).toContain("Delivered");
    const finished = requests;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(35000);
    });
    expect(requests).toBeGreaterThan(finished);
  },
);

test("Activity offers source filters and discovers choices only for game events", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) =>
      Response.json(
        String(input).includes("/filters?") ? choices : pageFixture([entry]),
      ),
    );
  start();
  await screen.findByRole("button", { name: event.title });
  const discovery = () =>
    fetch.mock.calls.filter(([input]) => String(input).includes("/filters?"));
  expect(discovery()).toHaveLength(0);
  const user = userEvent.setup();
  await user.selectOptions(
    screen.getByLabelText("Activity type"),
    "operations",
  );
  await user.selectOptions(screen.getByLabelText("Activity type"), "alert");
  expect(discovery()).toHaveLength(0);
  await user.selectOptions(screen.getByLabelText("Activity type"), "game");
  await waitFor(() => expect(discovery()).toHaveLength(1));
  expect(String(discovery()[0]![0])).toContain("kind=game");
  expect(screen.queryByRole("option", { name: "Notifications" })).toBeNull();
  expect(screen.queryByLabelText("Provider")).toBeNull();
  expect(screen.queryByLabelText("Destination")).toBeNull();
  await user.selectOptions(screen.getByLabelText("Activity type"), "");
  expect(discovery()).toHaveLength(1);
  expect(
    activityFilterFromQuery(
      new URLSearchParams(
        "kind=notification&provider=discord&destination=400&source=game_event:3&state=failed",
      ),
    ),
  ).toEqual({ kind: "" });
});

test("an unscheduled plugin restart identifies the plugin and approving administrator", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    Response.json({
      ...entry,
      key: "operation:old",
      kind: "operation",
      title: "restart",
      state: "failed",
      operation: { ...operation, trigger: "plugin", plugin_id: "relay" },
      can_retry_operation: false,
    }),
  );
  render(
    <ActivityDetailsDrawer
      server={server}
      entryKey="operation:old"
      onClose={vi.fn()}
      onOpen={vi.fn()}
      onChanged={vi.fn()}
    />,
  );
  await screen.findByText("Requested by plugin relay");
  screen.getByText("admin");
  expect(screen.queryByText("Manual")).toBeNull();
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
});

test("a missing operation stops polling without blocking retries on a new entry", async () => {
  vi.useFakeTimers();
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json({ error: "Gone" }, { status: 404 }))
    .mockResolvedValueOnce(Response.json({ error: "Busy" }, { status: 503 }))
    .mockImplementation(async () => Response.json(details));
  const drawer = (entryKey: string) => (
    <ActivityDetailsDrawer
      server={server}
      entryKey={entryKey}
      onClose={vi.fn()}
      onOpen={vi.fn()}
      onChanged={vi.fn()}
    />
  );
  const view = render(drawer("operation:old"));
  await act(() => vi.advanceTimersByTimeAsync(30000));
  screen.getByText("This activity is unavailable.");
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);

  await act(async () => view.rerender(drawer(entry.key)));
  screen.getByRole("button", { name: "Try again" });
  expect(screen.queryByText("This activity is unavailable.")).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(2000));
  screen.getByRole("dialog", { name: event.title });
});

test("an operation disappearing during review clears stale details and retry actions", async () => {
  vi.useFakeTimers();
  let missing = false;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    missing
      ? Response.json({ error: "Gone" }, { status: 404 })
      : Response.json({
          ...entry,
          key: "operation:old",
          kind: "operation",
          title: "restart",
          state: "failed",
          operation,
          can_retry_operation: true,
        }),
  );
  await act(async () => {
    render(
      <ActivityDetailsDrawer
        server={server}
        entryKey="operation:old"
        onClose={vi.fn()}
        onOpen={vi.fn()}
        onChanged={vi.fn()}
      />,
    );
  });
  screen.getByText(operation.message);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  screen.getByRole("dialog", { name: "Retry operation?" });
  const reads = fetch.mock.calls.length;
  missing = true;
  await act(() => vi.advanceTimersByTimeAsync(10000));
  screen.getByText("This activity is unavailable.");
  expect(screen.queryByText(operation.message)).toBeNull();
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  expect(screen.queryByRole("dialog", { name: "Retry operation?" })).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(30000));
  expect(fetch).toHaveBeenCalledTimes(reads + 1);
});

test("operation retry requires confirmation and opens the new attempt", async () => {
  const onOpen = vi.fn();
  const onChanged = vi.fn(async () => {});
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (_input, init) =>
      Response.json(
        init?.method === "POST"
          ? {
              ...operation,
              id: "new",
              retry_of: "old",
              state: "running",
              message: "",
            }
          : {
              ...entry,
              key: "operation:old",
              kind: "operation",
              title: "restart",
              state: "failed",
              operation,
              can_retry_operation: true,
            },
        { status: init?.method === "POST" ? 202 : 200 },
      ),
    );
  render(
    <ActivityDetailsDrawer
      server={server}
      entryKey="operation:old"
      onClose={vi.fn()}
      onOpen={onOpen}
      onChanged={onChanged}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Retry operation?",
  });
  const posts = () =>
    fetch.mock.calls.filter(([, init]) => init?.method === "POST");
  expect(posts()).toHaveLength(0);
  fireEvent.click(within(confirmation).getByRole("button", { name: "Cancel" }));
  expect(posts()).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Retry operation?" }),
    ).getByRole("button", { name: "Try again" }),
  );
  await waitFor(() => expect(onOpen).toHaveBeenCalledWith("operation:new"));
  expect(posts()).toHaveLength(1);
  expect(onChanged).toHaveBeenCalledTimes(1);
});

test("older related notifications load inside the source drawer without changing feed filters", async () => {
  const message = {
    ...entry,
    key: "notification:1",
    kind: "notification",
    title: "Newer message",
    state: "created",
    source_key: entry.key,
    source_available: true,
  };
  const older = { ...message, key: "notification:2", title: "Older message" };
  const requests: URL[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), "https://panel.test");
    if (url.pathname.endsWith("/filters")) return Response.json(choices);
    if (url.pathname.endsWith("/notifications")) {
      requests.push(url);
      return Response.json(
        url.searchParams.get("page") === "2"
          ? pageFixture([older], 2, 21)
          : pageFixture([message], 1, 21),
      );
    }
    if (url.pathname.endsWith("/activity")) {
      return Response.json(pageFixture([entry]));
    }
    return Response.json({
      ...details,
      notification_count: 51,
    });
  });
  start({
    kind: ActivityFilterKind.Game,
    type: "player.joined",
    fields: { player: "Morgan" },
    search: "Morgan",
    from: event.received_at - 1,
    to: event.received_at + 1,
    page: 2,
  });
  await userEvent
    .setup()
    .click(await screen.findByRole("button", { name: event.title }));
  const route = window.location.hash;
  await screen.findByRole("button", { name: "Newer message" });
  const notifications = within(
    screen.getByRole("region", { name: "Notifications" }),
  );
  await userEvent
    .setup()
    .click(notifications.getByRole("button", { name: "Next" }));
  await screen.findByRole("button", { name: "Older message" });
  expect(screen.queryByRole("button", { name: "Newer message" })).toBeNull();
  expect(window.location.hash).toBe(`${route}&notification_page=2`);
  expect(
    notifications.getByRole<HTMLButtonElement>("button", { name: "Next" })
      .disabled,
  ).toBe(true);
  expect(requests[0]?.searchParams.get("page")).toBe("1");
  expect(
    requests.every(
      (url) =>
        url.pathname ===
        `/api/v1/servers/${server.id}/activity/${encodeURIComponent(entry.key)}/notifications`,
    ),
  ).toBe(true);
  expect(requests.at(-1)?.searchParams.get("page")).toBe("2");
  expect(requests.at(-1)?.searchParams.has("kind")).toBe(false);
});

test.each(["request", "refresh", "navigation"])(
  "leaving during the retry %s prevents late navigation and drawer refresh",
  async (stage) => {
    replaceCurrentRoute("servers/game/activity?entry=operation%3Aold");
    let finishRequest!: (response: Response) => void;
    let finishRefresh!: () => void;
    const response = new Promise<Response>((resolve) => {
      finishRequest = resolve;
    });
    const refreshed = new Promise<void>((resolve) => {
      finishRefresh = resolve;
    });
    const onOpen = vi.fn();
    const onChanged = vi.fn(() =>
      stage === "refresh" ? refreshed : Promise.resolve(),
    );
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async (_input, init) => {
        if (init?.method === "POST") return response;
        return Response.json({
          ...entry,
          key: "operation:old",
          kind: "operation",
          title: "restart",
          state: "failed",
          operation,
          can_retry_operation: true,
        });
      });
    const view = render(
      <StrictMode>
        <ActivityDetailsDrawer
          server={server}
          entryKey="operation:old"
          onClose={vi.fn()}
          onOpen={onOpen}
          onChanged={onChanged}
        />
      </StrictMode>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
    fireEvent.click(
      within(
        await screen.findByRole("dialog", { name: "Retry operation?" }),
      ).getByRole("button", { name: "Try again" }),
    );
    await waitFor(() =>
      expect(fetch.mock.calls.some(([, init]) => init?.method === "POST")).toBe(
        true,
      ),
    );
    const finish = () =>
      finishRequest(
        Response.json(
          {
            ...operation,
            id: "new",
            retry_of: "old",
            state: "running",
            message: "",
          },
          { status: 202 },
        ),
      );
    if (stage === "refresh") {
      await act(async () => {
        finish();
      });
      expect(onChanged).toHaveBeenCalledTimes(1);
    }
    if (stage === "navigation") replaceCurrentRoute("dashboard");
    else view.unmount();
    const requests = fetch.mock.calls.length;
    await act(async () => {
      if (stage === "refresh") finishRefresh();
      else finish();
    });
    expect(onOpen).not.toHaveBeenCalled();
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledTimes(requests);
  },
);

test.each([
  {
    navigation: "stays on the original page",
    pages: [{ page: 2 }],
  },
  {
    navigation: "moves to another page",
    pages: [{ page: 3 }],
  },
  {
    navigation: "returns to the original page",
    pages: [{ page: 3 }, { page: 2 }],
  },
  {
    navigation: "changes filters on an older page",
    pages: [{ page: 2, search: "Server" }],
  },
  {
    navigation: "changes page and page size with a filter",
    pages: [{ page: 3, page_size: 50, search: "report" }],
  },
])(
  "retry completion respects the current feed when the user $navigation",
  async ({ pages }) => {
    const item = {
      ...entry,
      key: "integration_message:1",
      kind: "notification",
      title: "Server report",
      state: "failed",
    };
    const filter = { page: 2 };
    const reads: URL[] = [];
    let state = item.state;
    let finish!: (response: Response) => void;
    const response = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async (input, init) => {
        const url = new URL(String(input), "https://panel.test");
        if (init?.method === "POST") return response;
        if (url.pathname.endsWith("/filters")) return Response.json(choices);
        if (url.pathname.endsWith("/activity")) {
          reads.push(url);
          return Response.json(
            pageFixture(
              [{ ...item, state }],
              Number(url.searchParams.get("page")),
              151,
              Number(url.searchParams.get("page_size")),
            ),
          );
        }
        return Response.json({
          ...item,
          can_retry_operation: false,
          notification: {
            message_id: 1,
            name: "Discord",
            body: "",
            attempts: 8,
            next_attempt_at: 0,
            delivered_at: 0,
            error: "Delivery failed",
            can_retry: true,
          },
        });
      });
    replaceCurrentRoute(
      serverActivityURL(server.id, filter, item.key).slice(1),
    );
    render(<ServerActivity server={server} />);
    const drawer = await screen.findByRole("dialog", { name: item.title });
    fireEvent.click(within(drawer).getByRole("button", { name: "Try again" }));
    expect(fetch.mock.calls.some(([, init]) => init?.method === "POST")).toBe(
      true,
    );
    let currentFilter: ActivityFilter = filter;
    for (const pageFilter of pages) {
      currentFilter = { ...filter, ...pageFilter };
      await act(async () => {
        replaceCurrentRoute(
          serverActivityURL(server.id, currentFilter).slice(1),
        );
      });
    }
    expect(screen.queryByRole("dialog")).toBeNull();
    const previousReads = reads.length;
    await act(async () => {
      state = "delivered";
      finish(new Response(null, { status: 204 }));
    });
    expect(reads).toHaveLength(previousReads + 1);
    expect(reads.at(-1)?.searchParams.get("page")).toBe(
      String(currentFilter.page),
    );
    expect(reads.at(-1)?.searchParams.get("page_size")).toBe(
      String(currentFilter.page_size ?? 20),
    );
    expect(reads.at(-1)?.searchParams.get("search")).toBe(
      currentFilter.search ?? null,
    );
    expect(screen.getByRole("table").textContent).toContain("Delivered");
    expect(screen.queryByRole("dialog")).toBeNull();
  },
);
