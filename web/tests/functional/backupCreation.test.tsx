import { StrictMode, type ComponentProps, type ReactNode } from "react";
import { expect, test, vi } from "vitest";
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ServerDrawer } from "../../src/drawers/ServerDrawer";
import { BackupImportDrawer } from "../../src/drawers/BackupImportDrawer";
import { StagedServerBackup } from "../../src/drawers/stagedServerBackup";
import {
  beginBackupImport,
  cancelBackupImport,
  prepareStoredBackup,
  publishBackupImport,
  uploadPortableBackup,
  type BackupImport,
} from "../../src/api/backupImports";
import { BackupMode, getBackupPolicy } from "../../src/api/backups";
import { listServers, saveServer, type Server } from "../../src/api/servers";
import { serverOptions } from "../../src/api/access";
import * as copies from "../../src/api/copies";
import { Permission } from "../../src/contracts/permissions";
import { useServerManagement } from "../../src/hooks/useServerManagement";
import { useServerWizardSave } from "../../src/hooks/useServerWizardSave";
import { APIError } from "../../src/api/client";
import { ActionMenu } from "../../src/components/forms/ActionMenu";
import { runtimeStatus } from "../fixtures";
import { previewSchedule, saveSchedule } from "../../src/api/activity";
import { serverAction } from "../../src/api/runtime";
import { BackupStorage, RuntimeState } from "../../src/contracts/domains";

vi.mock("../../src/components/forms/Select", () => ({
  Select: ({
    onValueChange,
    ...props
  }: ComponentProps<"select"> & { onValueChange: (value: string) => void }) => (
    <select {...props} onChange={(e) => onValueChange(e.target.value)} />
  ),
}));

vi.mock("../../src/api/backups", async () => ({
  ...(await vi.importActual("../../src/api/backups")),
  getBackupPolicy: vi.fn(),
}));

vi.mock("../../src/api/activity", async () => ({
  ...(await vi.importActual("../../src/api/activity")),
  saveSchedule: vi.fn(async () => ({ id: "wizard-schedule", revision: 5 })),
  previewSchedule: vi.fn(async () => [Math.floor(Date.now() / 1000) + 3600]),
}));

vi.mock("../../src/api/servers", async () => ({
  ...(await vi.importActual("../../src/api/servers")),
  listServers: vi.fn(),
  saveServer: vi.fn(),
}));
vi.mock("../../src/api/runtime", async () => ({
  ...(await vi.importActual("../../src/api/runtime")),
  serverAction: vi.fn(),
}));

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({
    session: {
      admin: false,
      user_id: 1,
      permissions: [Permission.ServersCreate],
    },
  }),
}));
vi.mock("../../src/api/backupImports", async () => ({
  ...(await vi.importActual("../../src/api/backupImports")),
  beginBackupImport: vi.fn(),
  uploadPortableBackup: vi.fn(),
  cancelBackupImport: vi.fn(async () => {}),
  publishBackupImport: vi.fn(),
}));
vi.mock("../../src/api/access", async () => ({
  ...(await vi.importActual("../../src/api/access")),
  serverOptions: vi.fn(),
  serverAccessOptions: vi.fn(async () => ({
    owner: null,
    subject_users: [],
    roles: [],
    subject_roles: [],
    grants: [],
  })),
}));
vi.mock("../../src/components/layout/Drawer", () => ({
  Drawer: ({
    children,
    footerLeft,
    footerRight,
  }: {
    children: ReactNode;
    footerLeft: ReactNode;
    footerRight: ReactNode;
  }) => (
    <div role="dialog" aria-label="Create server">
      {children}
      {footerLeft}
      {footerRight}
    </div>
  ),
}));

const backup: BackupImport = {
  token: "upload-token",
  mode: BackupMode.Full,
  import_ember: false,
  configuration: {
    name: "Recovered server",
    description: "",
    spark_id: "",
    ember_id: "ember",
    image: "alpine:latest",
    variables: {},
    cpu_limit: 1,
    memory_mb: 1024,
    disk_mb: 0,
    ports: [],
  },
  ember: {
    id: "ember",
    schema: 1,
    name: "Test game",
    description: "",
    images: { Default: "alpine:latest" },
    startup: "./server",
    work_dir: "/home/container",
    user: "1000:1000",
    variables: [],
  },
};

const original: Server = {
  ...backup.configuration,
  id: "existing",
  spark_id: "spark",
  ember_name: backup.ember.name,
  ember_hash: "hash",
  ember_update_available: false,
  owner_user_id: 1,
  permissions: [],
  spark_name: "Spark",
  game_address: "localhost",
  status: RuntimeState.Running,
  created_at: "2026-11-01T00:00:00Z",
};
const spark = {
  id: "spark",
  name: "Spark",
  description: "",
  game_address: "localhost",
  cpu_limit: 8,
  memory_mb: 16384,
  disk_mb: 0,
  port_allocations: [],
  disabled: false,
  connected: true,
  created_at: original.created_at,
};

function copyActions() {
  const source = {
    ...original,
    permissions: [
      Permission.ServerView,
      Permission.ServerConfigure,
      Permission.ServerFilesRead,
    ],
  };
  vi.mocked(listServers).mockResolvedValue([source]);
  vi.mocked(serverOptions).mockResolvedValue({
    sparks: [spark],
    embers: [backup.ember],
    s3_available: false,
  });
  vi.spyOn(copies, "getCopyTemplate").mockResolvedValue({
    server: source,
    ember: backup.ember,
    policy: {
      storage: BackupStorage.Local,
      local_keep_last: 0,
      local_max_age_days: 0,
      remote_keep_last: 0,
      remote_max_age_days: 0,
    },
  });
  function Management({
    state,
    ready = false,
  }: {
    state: RuntimeState;
    ready?: boolean;
  }) {
    const { actions, dialogs } = useServerManagement(
      source,
      runtimeStatus({ server_id: source.id, state, ready }),
      vi.fn(),
    );
    return (
      <>
        <ActionMenu label="Server actions" items={actions} />
        {dialogs}
      </>
    );
  }
  const view = render(<Management state={RuntimeState.Running} />);
  const menu = screen.getByRole("menu", { hidden: true });
  menu.removeAttribute("popover");
  Object.assign(menu, { hidePopover: vi.fn() });
  return (state: RuntimeState, ready = false) =>
    view.rerender(<Management state={state} ready={ready} />);
}

test("quick copy requires a ready or stopped source even after opening", async () => {
  const user = userEvent.setup();
  const setStatus = copyActions();
  const item = screen.getByRole<HTMLButtonElement>("menuitem", {
    name: "Quick copy",
  });
  expect(item.disabled).toBe(true);
  setStatus(RuntimeState.Stopped);
  await user.click(item);
  const submit = await screen.findByRole<HTMLButtonElement>("button", {
    name: "Quick copy",
  });
  expect(submit.disabled).toBe(false);
  setStatus(RuntimeState.Restarting);
  expect(submit.disabled).toBe(true);
  setStatus(RuntimeState.Running, true);
  expect(submit.disabled).toBe(false);
});

test("a file copy cannot submit during startup but can switch to settings only offline", async () => {
  const user = userEvent.setup();
  const setStatus = copyActions();
  await user.click(screen.getByRole("menuitem", { name: "Copy" }));
  const files = await screen.findByRole<HTMLInputElement>("checkbox", {
    name: "Copy game files",
  });
  expect(files.disabled).toBe(true);
  setStatus(RuntimeState.Running, true);
  await user.click(files);
  const review = async () => {
    for (const name of [
      "Next: Resources & ports",
      "Next: Backups",
      "Next: Access",
      "Next: Review",
    ]) {
      await user.click(screen.getByRole("button", { name }));
    }
    return screen.getByRole<HTMLButtonElement>("button", { name: "Copy" });
  };
  const submit = await review();
  expect(submit.disabled).toBe(false);
  setStatus(RuntimeState.Running);
  expect(submit.disabled).toBe(true);
  setStatus(RuntimeState.Offline);
  await user.click(screen.getByRole("button", { name: /General/ }));
  const selected = screen.getByRole<HTMLInputElement>("checkbox", {
    name: "Copy game files",
  });
  expect(selected.checked).toBe(true);
  await user.click(selected);
  expect(selected.disabled).toBe(true);
  expect((await review()).disabled).toBe(false);
});

test("metadata refreshes preserve an open editor's backup policy draft", async () => {
  const user = userEvent.setup();
  vi.mocked(getBackupPolicy).mockResolvedValue({
    s3_available: true,
    policy: {
      storage: BackupStorage.Local,
      local_keep_last: 0,
      local_max_age_days: 0,
      remote_keep_last: 0,
      remote_max_age_days: 0,
      savedata: {
        local_keep_last: 12,
        local_max_age_days: 0,
        remote_keep_last: 0,
        remote_max_age_days: 0,
      },
    },
  });
  const props = {
    server: original,
    sparks: [spark],
    embers: [backup.ember],
    servers: [original],
    s3Configured: false,
    onClose: vi.fn(),
    onSaved: vi.fn(),
  };
  const view = render(<ServerDrawer {...props} />);
  await user.click(screen.getByRole("button", { name: "Backups" }));
  const copies = (await screen.findAllByLabelText("Local copies to keep"))[0]!;
  await user.clear(copies);
  await user.type(copies, "37");
  expect(screen.queryByRole("group", { name: "Save data only" })).toBeNull();
  view.rerender(
    <ServerDrawer
      {...props}
      server={{ ...original, savedata_available: true }}
    />,
  );
  const savedata = screen.getByRole("group", { name: "Save data only" });
  expect(
    (
      within(savedata).getByRole("spinbutton", {
        name: "Local copies to keep",
      }) as HTMLInputElement
    ).valueAsNumber,
  ).toBe(12);
  const toggle = screen.getByRole("switch", { name: "Background S3 sync" });
  expect(screen.queryByLabelText("S3 retention")).toBeNull();
  await user.click(toggle);
  const preset = within(savedata).getByLabelText(
    "S3 retention",
  ) as HTMLSelectElement;
  await user.selectOptions(preset, "daily_3");
  await user.click(toggle);
  expect(screen.queryByLabelText("S3 retention")).toBeNull();
  await user.click(toggle);
  expect(
    (within(savedata).getByLabelText("S3 retention") as HTMLSelectElement)
      .value,
  ).toBe("daily_3");
  expect(getBackupPolicy).toHaveBeenCalledOnce();
  expect((copies as HTMLInputElement).valueAsNumber).toBe(37);
});

test("development effect cleanup keeps the backup token alive until explicit cancellation", async () => {
  const user = userEvent.setup();
  const close = vi.fn();
  render(
    <StrictMode>
      <ServerDrawer
        backup={new StagedServerBackup(backup)}
        server={null}
        sparks={[]}
        embers={[backup.ember]}
        servers={[]}
        s3Configured={false}
        onClose={close}
        onSaved={vi.fn()}
      />
    </StrictMode>,
  );
  await waitFor(() =>
    expect(screen.getByRole("dialog", { name: "Create server" })).toBeTruthy(),
  );
  expect(cancelBackupImport).not.toHaveBeenCalled();
  vi.mocked(cancelBackupImport).mockRejectedValueOnce(
    new Error("Cannot cancel right now."),
  );
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(await screen.findByText("Cannot cancel right now.")).toBeTruthy();
  expect(close).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(cancelBackupImport).toHaveBeenCalledWith("upload-token");
  expect(close).toHaveBeenCalledOnce();
});

test("a failed cancellation preserves the staged archive when replacing a file", async () => {
  const user = userEvent.setup();
  const onReady = vi.fn();
  vi.mocked(beginBackupImport).mockResolvedValueOnce(backup.token);
  vi.mocked(uploadPortableBackup).mockResolvedValueOnce(backup);
  render(<BackupImportDrawer onClose={vi.fn()} onReady={onReady} />);
  const input = screen.getByLabelText("Backup archive");
  await user.upload(
    input,
    new File(["first"], "first.tar.gz", { type: "application/gzip" }),
  );
  await screen.findByText(backup.configuration.name);
  vi.mocked(cancelBackupImport).mockRejectedValueOnce(
    new Error("Permission denied."),
  );
  await user.upload(
    input,
    new File(["next"], "next.tar.gz", { type: "application/gzip" }),
  );
  expect((await screen.findByRole("alert")).textContent).toContain(
    "Permission denied.",
  );
  await user.click(screen.getByRole("button", { name: "Continue" }));
  expect(onReady).toHaveBeenCalledWith(backup);
});

test("retrying backup recovery saves edited settings on the already-created server", async () => {
  const user = userEvent.setup();
  const close = vi.fn();
  const created: Server = {
    ...backup.configuration,
    id: "recovered",
    spark_id: "spark",
    ember_id: "imported-ember",
    ember_name: backup.ember.name,
    ember_hash: "hash",
    ember_update_available: false,
    owner_user_id: 1,
    permissions: [],
    spark_name: "Spark",
    game_address: "localhost",
    status: RuntimeState.NotInstalled,
    created_at: "2026-11-01T00:00:00Z",
  };
  vi.mocked(saveServer).mockResolvedValue(created);
  let failPublication: (error: Error) => void = () => {};
  const publication = new Promise<string>((_, reject) => {
    failPublication = reject;
  });
  vi.mocked(publishBackupImport)
    .mockReturnValueOnce(publication)
    .mockResolvedValue("full-recovered.tar.gz");
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
    Response.json({
      ...backup,
      configuration: { ...backup.configuration, variables: null, ports: null },
    }),
  );
  const prepared = await prepareStoredBackup(
    "archive",
    new AbortController().signal,
  );
  render(
    <ServerDrawer
      backup={new StagedServerBackup(prepared)}
      server={null}
      sparks={[
        {
          id: "spark",
          name: "Spark",
          description: "",
          game_address: "localhost",
          cpu_limit: 8,
          memory_mb: 16384,
          disk_mb: 0,
          port_allocations: [],
          disabled: false,
          connected: true,
          created_at: created.created_at,
        },
      ]}
      embers={[backup.ember]}
      servers={[]}
      s3Configured={false}
      onClose={close}
      onSaved={vi.fn()}
    />,
  );
  for (const name of [
    "Next: Resources & ports",
    "Next: Backups",
    "Next: Access",
    "Next: Review",
  ]) {
    await user.click(screen.getByRole("button", { name }));
    if (name === "Next: Backups") {
      expect(
        screen.queryByRole("group", { name: "Save data only" }),
      ).toBeNull();
      expect(screen.queryByLabelText("Cron schedule")).toBeNull();
      await user.click(
        screen.getByRole("checkbox", { name: "Create a backup schedule" }),
      );
      expect(screen.getByText("Checking schedule…")).toBeTruthy();
      expect(screen.queryByRole("alert")).toBeNull();
      expect(
        (
          screen.getByRole("button", {
            name: "Next: Access",
          }) as HTMLButtonElement
        ).disabled,
      ).toBe(true);
      expect(screen.queryByRole("checkbox", { name: "Recurring" })).toBeNull();
      expect(screen.queryByLabelText("Run at")).toBeNull();
      await user.click(
        screen.getByRole("button", { name: "Every 15 minutes" }),
      );
      const cron = screen.getByLabelText("Cron schedule") as HTMLInputElement;
      expect(cron.value).toBe("*/15 * * * *");
      await user.clear(cron);
      await user.type(cron, "20 5 * * 2,4");
      await user.selectOptions(
        screen.getByLabelText("Time zone"),
        "Asia/Tokyo",
      );
      expect(
        (
          screen.getByRole("button", {
            name: "Next: Access",
          }) as HTMLButtonElement
        ).disabled,
      ).toBe(true);
      await screen.findByText("Next runs");
      const checkbox = screen.getByRole("checkbox", {
        name: "Create a backup schedule",
      });
      await user.click(checkbox);
      vi.mocked(previewSchedule).mockRejectedValueOnce(
        new Error("Preview unavailable"),
      );
      await user.click(checkbox);
      const next = screen.getByRole("button", {
        name: "Next: Access",
      }) as HTMLButtonElement;
      expect(next.disabled).toBe(true);
      await screen.findByText("Preview unavailable");
      expect(next.disabled).toBe(true);
      await user.click(checkbox);
      await user.click(checkbox);
      await screen.findByText("Next runs");
      expect(next.disabled).toBe(false);
      expect(
        screen.queryByRole("combobox", { name: "Schedule retention" }),
      ).toBeNull();
      expect(saveSchedule).not.toHaveBeenCalled();
    }
  }
  await user.click(screen.getByRole("button", { name: "Create server" }));
  const progress = screen.getByRole("progressbar", {
    name: "Creating the server and preparing its backup for restoration…",
  });
  expect(progress.hasAttribute("value")).toBe(false);
  expect(progress.closest(".operation-progress")).not.toBeNull();
  await act(async () => {
    failPublication(new Error("Connection interrupted"));
  });
  await screen.findByText("Connection interrupted");
  await user.click(screen.getByRole("button", { name: /General/ }));
  const name = screen.getByLabelText("Server name", { exact: true });
  await user.clear(name);
  await user.type(name, "Updated recovery");
  for (const label of [
    "Next: Resources & ports",
    "Next: Backups",
    "Next: Access",
    "Next: Review",
  ]) {
    await user.click(screen.getByRole("button", { name: label }));
  }
  await user.click(screen.getByRole("button", { name: "Create server" }));
  await waitFor(() => expect(close).toHaveBeenCalledOnce());
  expect(saveSchedule).toHaveBeenCalledTimes(2);
  expect(saveSchedule).toHaveBeenNthCalledWith(
    1,
    expect.objectContaining({
      enabled: false,
      server_id: created.id,
      initial_backup: true,
      cron_expression: "20 5 * * 2,4",
      time_zone: "Asia/Tokyo",
    }),
  );
  expect(saveSchedule).toHaveBeenNthCalledWith(
    2,
    expect.objectContaining({ enabled: true, cron_expression: "20 5 * * 2,4" }),
    { id: "wizard-schedule", revision: 5 },
  );
  expect(saveServer).toHaveBeenLastCalledWith(
    expect.objectContaining({
      name: "Updated recovery",
      ember_id: "imported-ember",
    }),
    created.id,
    undefined,
    [],
  );
  expect(serverAction).toHaveBeenCalledOnce();
});

test.each(["activate", "remove"])(
  "after a lost draft response and intervening edit, finish without retrying %s",
  async (change) => {
    vi.mocked(saveServer).mockResolvedValue(original);
    const writes = vi
      .mocked(saveSchedule)
      .mockClear()
      .mockRejectedValueOnce(new Error("lost acknowledgement"))
      .mockRejectedValueOnce(new APIError("Schedule changed", 412));
    const { result } = renderHook(() => useServerWizardSave(vi.fn()));
    const finish = (enabled: boolean) =>
      result.current.save({
        target: { kind: "create", backupToken: undefined },
        draft: { ...original, ports: [] },
        ports: [],
        onPortsAllocated: vi.fn(),
        schedule: enabled
          ? { cron_expression: "0 2 * * *", time_zone: "UTC" }
          : null,
        policy: null,
        saveIntegrations: null,
        access: null,
      });
    await act(async () => {
      await expect(finish(true)).rejects.toThrow(/lost acknowledgement/);
    });
    const enabled = change === "activate";
    await act(async () => {
      await expect(finish(enabled)).rejects.toThrow(/Review it in Schedules/);
    });
    expect(result.current.scheduleStatus).toBe("conflict");
    await act(() => finish(enabled));
    expect(writes).toHaveBeenCalledTimes(2);
    expect(saveServer).toHaveBeenLastCalledWith(
      expect.anything(),
      original.id,
      undefined,
      [],
    );
  },
);

test("finishing setup after a backup schedule conflict leaves the newer schedule alone", async () => {
  vi.mocked(saveServer).mockResolvedValue(original);
  const writes = vi.mocked(saveSchedule).mockClear();
  writes
    .mockImplementationOnce(async (input) => ({
      ...input,
      id: "draft",
      revision: 1,
      created_at: 1,
      run_as_user_id: 1,
      username: "admin",
      next_run_at: 0,
    }))
    .mockRejectedValueOnce(new APIError("Stale", 412));
  const { result } = renderHook(() => useServerWizardSave(vi.fn()));
  const finish = () =>
    result.current.save({
      target: { kind: "create", backupToken: undefined },
      draft: { ...original, ports: [] },
      ports: [],
      onPortsAllocated: vi.fn(),
      schedule: { cron_expression: "0 2 * * *", time_zone: "UTC" },
      policy: null,
      saveIntegrations: null,
      access: null,
    });
  await act(async () => {
    await expect(finish()).rejects.toThrow(/Review it in Schedules/);
  });
  await act(finish);
  expect(writes).toHaveBeenCalledTimes(2);
  expect(saveServer).toHaveBeenLastCalledWith(
    expect.anything(),
    original.id,
    undefined,
    [],
  );
});
