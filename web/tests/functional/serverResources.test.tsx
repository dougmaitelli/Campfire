import type { ComponentProps } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import * as servers from "../../src/api/servers";
import * as backups from "../../src/api/backups";
import * as copies from "../../src/api/copies";
import {
  BackupStorage,
  NetworkProtocol,
  RestartPolicy,
  RuntimeState,
} from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerResourcesStep } from "../../src/components/servers/ServerResourcesStep";
import { ServerDrawer } from "../../src/drawers/ServerDrawer";
import { writableServerConfiguration } from "../../src/utils/serverConfiguration";
import { serverFixture } from "../fixtures";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({
    session: {
      user_id: 1,
      permissions: [Permission.ServersCreate, Permission.SparksManage],
    },
  }),
}));
vi.mock("../../src/api/access", async () => ({
  ...(await vi.importActual("../../src/api/access")),
  serverAccessOptions: vi.fn(async () => ({
    owner: null,
    subject_users: [],
    roles: [],
    subject_roles: [],
    grants: [],
  })),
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

const port = {
  bind_ip: "0.0.0.0",
  container_port: 25565,
  host_port: 25566,
  protocol: NetworkProtocol.TCP,
};
const ember = {
  id: "game",
  schema: 2,
  name: "Game",
  description: "",
  images: { Default: "game:latest" },
  startup: "./server",
  work_dir: "/home/container",
  user: "1000:1000",
  variables: [],
  required_ports: [
    { container: port.container_port, protocol: port.protocol, primary: true },
  ],
};
const server = serverFixture({
  id: "existing",
  name: "Existing",
  spark_id: "spark",
  spark_name: "Spark",
  game_address: "localhost",
  ember_id: ember.id,
  ember_name: ember.name,
  ember_update_available: true,
  permissions: [],
  image: ember.images.Default,
  variables: {},
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 0,
  ports: [port],
  status: RuntimeState.Running,
  created_at: "2026-11-01T00:00:00Z",
});
const policy = {
  storage: BackupStorage.Local,
  local_keep_last: 0,
  local_max_age_days: 0,
  remote_keep_last: 0,
  remote_max_age_days: 0,
};
const props = {
  sparks: [
    {
      id: server.spark_id,
      name: server.spark_name,
      description: "",
      game_address: "localhost",
      cpu_limit: 8,
      memory_mb: 16384,
      disk_mb: 0,
      disabled: false,
      connected: true,
      created_at: server.created_at,
      port_allocations: [
        {
          bind_ip: port.bind_ip,
          protocol: port.protocol,
          start: 25566,
          end: 25568,
        },
      ],
    },
  ],
  embers: [ember],
  servers: [server],
  s3Configured: false,
  onClose: vi.fn(),
  onSaved: vi.fn(),
};

const button = (name: string) =>
  screen.getByRole<HTMLButtonElement>("button", { name });
const host = () =>
  screen.getByRole<HTMLSelectElement>("combobox", { name: "Host port" });

const step = {
  value: { cpu_limit: 1, memory_mb: 1024, disk_mb: 0, ports: [port] },
  disabled: false,
  sparkName: "Spark",
  declared: ember.required_ports,
  emberSchema: ember.schema,
  allocations: props.sparks[0]!.port_allocations,
  portIssue: null,
  portError: null,
  getPortOptions: () => ({
    declaration: ember.required_ports[0],
    used: [],
    newBinds: ["::1"],
    targetChange: undefined,
    hostChange: undefined,
  }),
  onLimitsChange: vi.fn(),
  onPortsChange: vi.fn(),
};

test("the resources step reports typed host edits without changing the supplied mappings", async () => {
  const user = userEvent.setup();
  const onPortsChange = vi.fn();
  render(<ServerResourcesStep {...step} onPortsChange={onPortsChange} />);
  await user.selectOptions(
    host(),
    screen.getByRole("option", { name: /Add to Spark on create/ }),
  );
  expect(onPortsChange).toHaveBeenCalledWith([
    { ...port, bind_ip: "::1", host_port: 25565, allocateOnCreate: true },
  ]);
  expect(host().selectedOptions[0]?.textContent).toContain("25566 / TCP");
  await user.click(button("Remove mapping 1"));
  expect(onPortsChange).toHaveBeenLastCalledWith([]);
  await user.click(button("Add mapping"));
  expect(onPortsChange).toHaveBeenLastCalledWith([
    port,
    {
      container_port: 0,
      host_port: 0,
      bind_ip: "",
      protocol: NetworkProtocol.TCP,
    },
  ]);
});

test("the resources step reports edits and displays only the limits supplied by its parent", async () => {
  const user = userEvent.setup();
  const onLimitsChange = vi.fn();
  const view = render(
    <ServerResourcesStep {...step} onLimitsChange={onLimitsChange} />,
  );
  const cpu = screen.getByRole<HTMLInputElement>("spinbutton", {
    name: "CPU cores",
  });
  await user.type(cpu, "2");
  expect(onLimitsChange).toHaveBeenCalledWith({ cpu_limit: 12 });
  expect(cpu.value).toBe("1");
  view.rerender(
    <ServerResourcesStep {...step} value={{ ...step.value, cpu_limit: 3 }} />,
  );
  expect(cpu.value).toBe("3");
});

test("a managed-only revision marks Variables and Review without exposing hidden fields", async () => {
  const user = userEvent.setup();
  render(
    <ServerDrawer
      {...props}
      server={{ ...server, ember_review_required: true }}
      applyRevision
      emberConfiguration={server}
      emberManagedChanges={1}
    />,
  );
  expect(button("General").hasAttribute("aria-description")).toBe(false);
  expect(button("Resources & ports").hasAttribute("aria-description")).toBe(
    false,
  );
  for (const name of ["Variables", "Review"]) {
    const step = button(name);
    expect(step.getAttribute("aria-description")).toBeTruthy();
    await user.click(step);
    expect(
      screen.getByText(/1 additional Ember-managed variable change/),
    ).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
  }
});

test("a stale Ember review keeps the draft open without retrying against a newer definition", async () => {
  const user = userEvent.setup();
  const onClose = vi.fn();
  const onSaved = vi.fn();
  const proposal = { ...server, cpu_limit: 3 };
  const requests = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
    Response.json(
      {
        error: "The Ember changed. Reopen the server review.",
        code: "ember.changed",
      },
      { status: 412 },
    ),
  );
  render(
    <ServerDrawer
      {...props}
      server={{
        ...server,
        ember_hash: "deployed",
        ember_review_required: true,
      }}
      embers={[{ ...ember, revision: "reviewed" }]}
      applyRevision
      emberConfiguration={proposal}
      onClose={onClose}
      onSaved={onSaved}
    />,
  );
  await user.click(button("Review"));
  await user.click(button("Update Ember"));
  expect(await screen.findByText(/Reopen the server review/)).toBeTruthy();
  expect(onClose).not.toHaveBeenCalled();
  expect(onSaved).not.toHaveBeenCalled();
  expect(requests).toHaveBeenCalledOnce();
  const [url, init] = requests.mock.calls[0]!;
  expect(url).toBe(`/api/v1/servers/${server.id}/ember`);
  expect(init?.method).toBe("POST");
  expect(new Headers(init?.headers).get("If-Match")).toBe('"reviewed"');
  expect(JSON.parse(String(init?.body))).toEqual(
    writableServerConfiguration(proposal),
  );
  await user.click(button("Resources & ports"));
  expect(screen.getByRole("spinbutton", { name: "CPU cores" })).toMatchObject({
    value: "3",
  });
});

test.each(["initial", "switch", "custom"])(
  "new servers inherit the selected Ember's defaults (%s)",
  async (mode) => {
    const user = userEvent.setup();
    const selected = {
      ...ember,
      id: "other",
      name: "Other game",
      images: { Default: "other:latest", Alternate: "other:stable" },
      startup_commands: { Play: "./other" },
      variables: [
        { name: "WORLD", default: "forest", required: true, editable: true },
      ],
      required_ports: [
        { container: 25567, protocol: port.protocol, primary: true },
      ],
    };
    const embers = mode === "initial" ? [selected, ember] : [ember, selected];
    const saveServer = vi
      .spyOn(servers, "saveServer")
      .mockResolvedValueOnce(server);
    render(<ServerDrawer {...props} server={null} embers={embers} />);
    if (mode !== "initial") {
      if (mode === "custom")
        await user.type(screen.getByLabelText("Server name"), " night");
      await user.type(screen.getByDisplayValue("./server"), " --old");
      await user.selectOptions(screen.getByLabelText("Ember"), selected.id);
    }
    expect(screen.getByDisplayValue("./other")).toBeTruthy();
    for (const name of [
      "Next: Variables",
      "Next: Resources & ports",
      "Next: Backups",
      "Next: Access",
      "Next: Review",
      "Create server",
    ]) {
      await user.click(button(name));
    }
    expect(saveServer.mock.calls[0]?.[0]).toMatchObject({
      name: mode === "custom" ? "Game night" : selected.name,
      ember_id: selected.id,
      image: "other:latest",
      startup_command: "Play",
      startup_override: "",
      variables: { WORLD: "forest" },
      ports: [{ ...port, container_port: 25567, host_port: 25567 }],
    });
  },
);

test("a Spark manager can reserve a declared port on create but cannot reuse an occupied allocation", async () => {
  const user = userEvent.setup();
  const allocated = { ...port, host_port: 25565 };
  const saveServer = vi.spyOn(servers, "saveServer").mockResolvedValueOnce({
    ...server,
    id: "new",
    ports: [allocated],
  });
  render(<ServerDrawer {...props} server={null} />);
  await user.click(button("Next: Resources & ports"));
  expect(button("Next: Backups").disabled).toBe(true);
  expect(
    screen.getByRole<HTMLOptionElement>("option", { name: /25566 \/ TCP/ })
      .disabled,
  ).toBe(true);
  await user.selectOptions(
    host(),
    screen.getByRole("option", {
      name: /Add to Spark on create: .*25565 \/ TCP/,
    }),
  );
  for (const name of [
    "Next: Backups",
    "Next: Access",
    "Next: Review",
    "Create server",
  ]) {
    await user.click(button(name));
  }
  expect(saveServer).toHaveBeenCalledWith(
    expect.objectContaining({ ports: [allocated] }),
    undefined,
    undefined,
    [0],
  );
});

test("a copy can change its free host allocation but cannot reserve a new one", async () => {
  const user = userEvent.setup();
  const source = { ...server, ember_update_available: false };
  const selected = { ...port, host_port: 25568 };
  const create = vi.spyOn(copies, "createServerCopy").mockResolvedValueOnce({
    ...source,
    id: "copy",
    ports: [selected],
  });
  render(
    <ServerDrawer
      {...props}
      server={null}
      copy={{
        server: source,
        ember,
        policy,
        canCopy: true,
        canCopyFiles: false,
        filesIssue: "No file access",
        signal: new AbortController().signal,
      }}
    />,
  );
  await user.click(button("Next: Resources & ports"));
  expect(host().selectedOptions[0]?.textContent).toContain("25567 / TCP");
  expect(
    screen.queryByRole("option", { name: /Add to Spark on create/ }),
  ).toBeNull();
  await user.selectOptions(
    host(),
    screen.getByRole("option", { name: "Select host port" }),
  );
  expect(button("Next: Backups").disabled).toBe(true);
  await user.selectOptions(
    host(),
    screen.getByRole("option", { name: /25568 \/ TCP/ }),
  );
  for (const name of [
    "Next: Backups",
    "Next: Access",
    "Next: Review",
    "Copy",
  ]) {
    await user.click(button(name));
  }
  expect(create).toHaveBeenCalledWith(
    source.id,
    {
      name: "Existing (copy)",
      description: source.description,
      spark_id: source.spark_id,
      ember_id: source.ember_id,
      image: source.image,
      startup_command: "",
      startup_override: "",
      restart_policy: RestartPolicy.UnlessStopped,
      game_address: source.game_address,
      game_integration: false,
      cpu_limit: source.cpu_limit,
      memory_mb: source.memory_mb,
      disk_mb: source.disk_mb,
      variables: {},
      ports: [selected],
    },
    false,
    null,
    undefined,
  );
});

test("retry after a backup policy failure keeps the created server's Ember, Spark and allocated port", async () => {
  const user = userEvent.setup();
  const allocated = { ...port, host_port: 25565 };
  const created = {
    ...server,
    id: "created",
    name: ember.name,
    ports: [allocated],
  };
  const saveServer = vi.spyOn(servers, "saveServer");
  const requests = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json(created, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ ...created, name: "Renamed" }));
  const savePolicy = vi
    .spyOn(backups, "saveBackupPolicy")
    .mockRejectedValueOnce(new Error("policy unavailable"))
    .mockResolvedValueOnce({ ...policy, local_keep_last: 2 });
  const onClose = vi.fn();
  const otherEmber = {
    ...ember,
    id: "other-ember",
    name: "Other game",
    images: { Default: "other:latest" },
    required_ports: [{ ...ember.required_ports[0]!, container: 25567 }],
  };
  const otherSpark = {
    ...props.sparks[0]!,
    id: "other-spark",
    name: "Other Spark",
  };
  render(
    <ServerDrawer
      {...props}
      server={null}
      onClose={onClose}
      embers={[ember, otherEmber]}
      sparks={[...props.sparks, otherSpark]}
    />,
  );
  const selector = (name: string) =>
    screen.getByRole<HTMLSelectElement>("combobox", { name });
  expect(selector("Ember").disabled).toBe(false);
  expect(selector("Spark").disabled).toBe(false);
  await user.click(button("Next: Resources & ports"));
  await user.selectOptions(
    host(),
    screen.getByRole("option", { name: /Add to Spark on create/ }),
  );
  await user.click(button("Next: Backups"));
  const keep = screen.getByRole("spinbutton", { name: "Local copies to keep" });
  await user.clear(keep);
  await user.type(keep, "2");
  async function submit() {
    for (const name of [
      "Next: Access",
      "Next: Review",
      "Create server",
      "Save changes",
    ]) {
      await user.click(button(name));
    }
  }
  await submit();
  expect(await screen.findByText(/policy unavailable/)).toBeTruthy();
  expect(onClose).not.toHaveBeenCalled();

  await user.click(button("General"));
  await user.selectOptions(selector("Ember"), otherEmber.id);
  await user.selectOptions(selector("Spark"), otherSpark.id);
  expect
    .soft(selector("Ember"))
    .toMatchObject({ disabled: true, value: created.ember_id });
  expect
    .soft(selector("Spark"))
    .toMatchObject({ disabled: true, value: created.spark_id });
  const name = screen.getByLabelText("Server name");
  await user.clear(name);
  await user.type(name, "Renamed");
  await user.click(button("Next: Resources & ports"));
  expect(
    screen.queryByRole("option", { name: /Add to Spark on create/ }),
  ).toBeNull();
  expect.soft(host().selectedOptions[0]?.textContent).toContain("25565 / TCP");

  await user.click(button("Next: Backups"));
  await submit();
  expect(requests.mock.calls.map(([url, init]) => [init?.method, url])).toEqual(
    [
      ["POST", "/api/v1/servers"],
      ["PUT", `/api/v1/servers/${created.id}`],
    ],
  );
  expect(saveServer).toHaveBeenLastCalledWith(
    expect.anything(),
    created.id,
    undefined,
    [],
  );
  const committed = {
    ember_id: created.ember_id,
    spark_id: created.spark_id,
    image: ember.images.Default,
    ports: [allocated],
  };
  expect(JSON.parse(String(requests.mock.calls[0]![1]?.body))).toMatchObject({
    ...committed,
    allocate_port_mappings: [0],
  });
  const retry = JSON.parse(String(requests.mock.calls[1]![1]?.body));
  expect(retry).toMatchObject({ ...committed, name: "Renamed" });
  expect(retry).not.toHaveProperty("allocate_port_mappings");
  expect(savePolicy).toHaveBeenCalledTimes(2);
  expect(onClose).toHaveBeenCalledOnce();
});

test("going back and forward keeps resource edits, the selected allocation and incomplete target text", async () => {
  const user = userEvent.setup();
  render(<ServerDrawer {...props} server={null} />);
  await user.click(button("Next: Resources & ports"));
  const edits = { "CPU cores": "2.5", Memory: "2048", Disk: "4096" };
  for (const [name, value] of Object.entries(edits)) {
    const field = screen.getByRole("spinbutton", { name });
    await user.clear(field);
    await user.type(field, value);
  }
  await user.selectOptions(
    host(),
    screen.getByRole("option", { name: /25567 \/ TCP/ }),
  );
  function targetInput() {
    const input = screen.getByRole<HTMLInputElement>("combobox", {
      name: "Container port",
    });
    // jsdom doesn't implement the Popover API used by EditableCombobox.
    const menu = document.getElementById(input.getAttribute("aria-controls")!)!;
    Object.assign(menu, { showPopover: vi.fn(), hidePopover: vi.fn() });
    return input;
  }
  const target = targetInput();
  await user.clear(target);
  await user.type(target, "1234/");
  await user.click(button("Back"));
  await user.click(button("Next: Resources & ports"));
  for (const [name, value] of Object.entries(edits)) {
    expect(
      screen.getByRole<HTMLInputElement>("spinbutton", { name }).value,
    ).toBe(value);
  }
  expect(host().selectedOptions[0]?.textContent).toContain("25567 / TCP");
  const restored = targetInput();
  expect(restored.value).toBe("1234/");
  expect(screen.getByText(/Enter a port from 1 to 65535/)).toBeTruthy();
  expect(button("Next: Backups").disabled).toBe(true);
  await user.type(restored, "tcp");
  expect(button("Next: Backups").disabled).toBe(false);
});

test("restricted revisions show proposed changes without allowing resource or mapping edits", async () => {
  const user = userEvent.setup();
  render(
    <ServerDrawer
      {...props}
      server={server}
      applyRevision
      runtimeRestricted
      emberConfiguration={{
        ...server,
        cpu_limit: 3,
        ports: [{ ...port, host_port: 25567 }],
      }}
    />,
  );
  await user.click(button("Resources & ports"));
  const cpu = screen.getByRole<HTMLInputElement>("spinbutton", {
    name: "CPU cores",
    description: "Changed",
  });
  expect(cpu.value).toBe("3");
  expect(host().selectedOptions[0]?.textContent).toContain("25567 / TCP");
  expect(
    screen.queryByRole("option", { name: /Add to Spark on create/ }),
  ).toBeNull();
  for (const field of [
    cpu,
    screen.getByLabelText("Memory"),
    screen.getByLabelText("Disk"),
    screen.getByLabelText("Container port"),
    screen.getByRole("combobox", { name: "Host port", description: "Changed" }),
    button("Remove mapping 1"),
    button("Add mapping"),
  ]) {
    expect(field.matches(":disabled")).toBe(true);
  }
});
