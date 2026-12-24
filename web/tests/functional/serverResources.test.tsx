import type { ComponentProps } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { saveServer, type Server } from "../../src/api/servers";
import { NetworkProtocol, RuntimeState } from "../../src/contracts/domains";
import { Permission } from "../../src/contracts/permissions";
import { ServerResourcesStep } from "../../src/components/servers/ServerResourcesStep";
import { ServerDrawer } from "../../src/drawers/ServerDrawer";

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
vi.mock("../../src/api/servers", async () => ({
  ...(await vi.importActual("../../src/api/servers")),
  saveServer: vi.fn(),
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
const server: Server = {
  id: "existing",
  name: "Existing",
  description: "",
  spark_id: "spark",
  spark_name: "Spark",
  game_address: "localhost",
  ember_id: ember.id,
  ember_name: ember.name,
  ember_hash: "hash",
  ember_update_available: true,
  owner_user_id: 1,
  permissions: [],
  image: ember.images.Default,
  variables: {},
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 0,
  ports: [port],
  status: RuntimeState.Running,
  created_at: "2026-11-01T00:00:00Z",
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
          end: 25567,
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

test("the resources step reports edits and displays only the limits supplied by its parent", async () => {
  const user = userEvent.setup();
  const onLimitsChange = vi.fn();
  const step = {
    value: { cpu_limit: 1, memory_mb: 1024, disk_mb: 0, ports: [] },
    disabled: false,
    sparkName: "Spark",
    declared: [],
    emberSchema: 2,
    allocations: [],
    portIssue: null,
    portError: null,
    onLimitsChange,
    getPortOptions: vi.fn(),
    onAddPort: vi.fn(),
    onRemovePort: vi.fn(),
    onTargetChange: vi.fn(),
    onHostChange: vi.fn(),
  };
  const view = render(<ServerResourcesStep {...step} />);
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

test("a Spark manager can reserve a declared port on create but cannot reuse an occupied allocation", async () => {
  const user = userEvent.setup();
  const allocated = { ...port, host_port: 25565 };
  vi.mocked(saveServer).mockResolvedValueOnce({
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
