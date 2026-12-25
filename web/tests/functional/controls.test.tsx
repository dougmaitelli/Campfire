import { RuntimeState, ServerAction } from "../../src/contracts/domains";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import busyOperations from "../../../backend/internal/spark/runtime/testdata/busy_operations.json";
import { isEnumValue } from "../../src/utils/validation";
import { RadioField } from "../../src/components/forms/RadioField";
import { ServerQuickControls } from "../../src/components/servers/ServerQuickControls";
import { ServerLifecycleControls } from "../../src/components/servers/ServerLifecycleControls";
import { runtimeStatus } from "../fixtures";

function InstallMode() {
  const [mode, setMode] = useState("keep");
  return (
    <>
      <RadioField
        name="install-mode"
        value="keep"
        checked={mode === "keep"}
        onChange={() => setMode("keep")}
        description="Preserve game files."
      >
        Keep existing files
      </RadioField>
      <RadioField
        name="install-mode"
        value="clean"
        checked={mode === "clean"}
        onChange={() => setMode("clean")}
      >
        Clean install
      </RadioField>
    </>
  );
}

test("radio fields retain native grouping, descriptions, and selection behavior", async () => {
  const user = userEvent.setup();
  render(<InstallMode />);
  const keep = screen.getByRole<HTMLInputElement>("radio", {
    name: /Keep existing files/,
  });
  const clean = screen.getByRole<HTMLInputElement>("radio", {
    name: "Clean install",
  });
  expect(keep.checked).toBe(true);
  expect(keep.name).toBe(clean.name);
  expect(keep.value).toBe("keep");
  expect(screen.getByText("Preserve game files.")).toBeDefined();
  await user.click(clean);
  expect(clean.checked).toBe(true);
  expect(keep.checked).toBe(false);
});

test("disabled radio fields cannot change selection", async () => {
  const change = vi.fn();
  render(
    <RadioField
      name="install-mode"
      value="keep"
      checked
      disabled
      onChange={change}
    >
      Keep files
    </RadioField>,
  );
  await userEvent.setup().click(screen.getByRole("radio"));
  expect(change).not.toHaveBeenCalled();
});

test.each([
  [RuntimeState.Running, false, undefined, true, true, false, false],
  [RuntimeState.Stopped, false, undefined, true, false, true, true],
  [RuntimeState.Stopped, false, ServerAction.Update, true, false, true, true],
  [RuntimeState.Restarting, false, undefined, true, true, false, true],
  [RuntimeState.Running, true, ServerAction.Restart, true, true, true, true],
  [
    RuntimeState.Installing,
    true,
    ServerAction.Install,
    true,
    true,
    false,
    true,
  ],
  [RuntimeState.Stopped, false, undefined, false, true, true, true],
  [RuntimeState.Running, false, undefined, false, true, true, true],
  [RuntimeState.NotInstalled, false, undefined, true, true, true, true],
  [RuntimeState.Unknown, false, undefined, true, true, true, true],
] as const)(
  "quick controls respect %s state and permissions",
  (
    state,
    busy,
    operation,
    canOperate,
    startDisabled,
    stopDisabled,
    restartDisabled,
  ) => {
    render(
      <ServerQuickControls
        id="server/one"
        name="Test world"
        status={runtimeStatus({
          state,
          busy,
          ...(operation ? { operation } : {}),
        })}
        disabled={false}
        canOperate={canOperate}
        onStatus={vi.fn()}
        onError={vi.fn()}
      />,
    );
    if (!canOperate) {
      for (const action of ["Start", "Stop", "Restart"])
        expect(
          screen.queryByRole("button", { name: `${action} Test world` }),
        ).toBeNull();
      return;
    }
    expect(
      screen.getByRole<HTMLButtonElement>("button", {
        name: "Start Test world",
      }).disabled,
    ).toBe(startDisabled);
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: "Stop Test world" })
        .disabled,
    ).toBe(stopDisabled);
    expect(
      screen.getByRole<HTMLButtonElement>("button", {
        name: "Restart Test world",
      }).disabled,
    ).toBe(restartDisabled);
  },
);

test.each(busyOperations)(
  "busy $operation ($state) matches Spark's stop and kill policy",
  async ({ operation, state, interruptible }) => {
    if (
      !isEnumValue(ServerAction, operation) ||
      !isEnumValue(RuntimeState, state)
    ) {
      throw new Error(`Invalid busy operation: ${operation} (${state})`);
    }
    const action = vi.fn();
    const user = userEvent.setup();
    render(
      <ServerLifecycleControls
        status={runtimeStatus({
          state,
          operation,
          busy: true,
          ready: false,
          file_system_busy: true,
        })}
        disabled={false}
        canReinstall
        onAction={action}
      />,
    );
    // jsdom does not implement the browser's popover API.
    const menu = screen.getByRole("menu", { hidden: true });
    menu.removeAttribute("popover");
    Object.assign(menu, { hidePopover: vi.fn() });
    for (const name of ["Start", "Restart"]) {
      expect(
        screen.getByRole<HTMLButtonElement>("button", { name }).disabled,
      ).toBe(true);
    }
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: "Stop" }).disabled,
    ).toBe(!interruptible);
    expect(
      screen.getByRole<HTMLButtonElement>("menuitem", { name: "Kill" })
        .disabled,
    ).toBe(!interruptible);
    expect(
      screen.getByRole<HTMLButtonElement>("menuitem", { name: "Reinstall" })
        .disabled,
    ).toBe(true);
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await user.click(screen.getByRole("menuitem", { name: "Kill" }));
    expect(action.mock.calls).toEqual(
      interruptible ? [["stop"], ["kill"]] : [],
    );
  },
);

test.each([
  [RuntimeState.Running, true, false, false],
  [RuntimeState.Running, false, false, true],
  [RuntimeState.Stopped, false, false, false],
  [RuntimeState.Starting, false, false, true],
  [RuntimeState.Restarting, false, false, true],
  [RuntimeState.NotInstalled, false, false, true],
  [RuntimeState.Running, true, true, true],
] as const)(
  "maintenance respects power state %s, ready=%s and busy=%s",
  (state, ready, busy, disabled) => {
    render(
      <ServerLifecycleControls
        status={runtimeStatus({
          state,
          ready,
          busy,
          steamcmd: true,
          can_update_runtime: true,
          ...(busy ? { operation: ServerAction.UpdateRuntime } : {}),
        })}
        disabled={false}
        canReinstall
        onAction={vi.fn()}
      />,
    );
    expect(
      screen.getByRole<HTMLButtonElement>("menuitem", {
        name: "Update runtime image",
        hidden: true,
      }).disabled,
    ).toBe(disabled);
    if (state !== RuntimeState.NotInstalled) {
      expect(
        screen.getByRole<HTMLButtonElement>("menuitem", {
          name: "Update game files",
          hidden: true,
        }).disabled,
      ).toBe(disabled);
    }
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: "Restart" })
        .disabled,
    ).toBe(disabled || state !== RuntimeState.Running);
    if (state === RuntimeState.Running || state === RuntimeState.Restarting) {
      expect(
        screen.getByRole<HTMLButtonElement>("button", { name: "Stop" })
          .disabled,
      ).toBe(busy);
      expect(
        screen.getByRole<HTMLButtonElement>("menuitem", {
          name: "Kill",
          hidden: true,
        }).disabled,
      ).toBe(busy);
    }
  },
);

test("runtime updates require both Spark eligibility and reinstall permission", () => {
  const props = { disabled: false, onAction: vi.fn() };
  const supported = runtimeStatus({ can_update_runtime: true });
  const menuItem = () =>
    screen.queryByRole<HTMLButtonElement>("menuitem", {
      name: "Update runtime image",
      hidden: true,
    });
  const view = render(
    <ServerLifecycleControls
      {...props}
      canReinstall
      status={runtimeStatus()}
    />,
  );
  expect(menuItem()).toBeNull();
  view.rerender(
    <ServerLifecycleControls
      {...props}
      canReinstall={false}
      status={supported}
    />,
  );
  expect(menuItem()).toBeNull();
  view.rerender(
    <ServerLifecycleControls
      {...props}
      canOperate={false}
      canReinstall
      status={supported}
    />,
  );
  expect(menuItem()?.disabled).toBe(false);
  view.rerender(
    <ServerLifecycleControls
      {...props}
      canReinstall
      status={{ ...supported, update_incomplete: true }}
    />,
  );
  expect(menuItem()?.disabled).toBe(true);
});

test("servers awaiting installation keep Start and Reinstall disabled", () => {
  render(
    <ServerLifecycleControls
      status={runtimeStatus({ state: RuntimeState.NotInstalled })}
      disabled={false}
      canReinstall
      onAction={vi.fn()}
    />,
  );
  expect(
    screen.getByRole<HTMLButtonElement>("button", { name: "Start" }).disabled,
  ).toBe(true);
  expect(
    screen.getByRole<HTMLButtonElement>("menuitem", {
      name: "Reinstall",
      hidden: true,
    }).disabled,
  ).toBe(true);
});

test("server management actions remain available independently of power permission", async () => {
  const edit = vi.fn();
  render(
    <ServerLifecycleControls
      status={runtimeStatus()}
      disabled={false}
      canOperate={false}
      canReinstall={false}
      actions={[{ label: "Edit server", icon: "rename", onSelect: edit }]}
      onAction={vi.fn()}
    />,
  );
  for (const name of ["Start", "Stop", "Restart"])
    expect(screen.queryByRole("button", { name })).toBeNull();
  const menu = screen.getByRole("menu", { hidden: true });
  menu.removeAttribute("popover");
  Object.assign(menu, { hidePopover: vi.fn() });
  expect(screen.queryByRole("menuitem", { name: "Kill" })).toBeNull();
  await userEvent
    .setup()
    .click(screen.getByRole("menuitem", { name: "Edit server" }));
  expect(edit).toHaveBeenCalledOnce();
});

test("Delete remains the last server action after power operations", () => {
  render(
    <ServerLifecycleControls
      status={runtimeStatus({ can_update_runtime: true, steamcmd: true })}
      disabled={false}
      canReinstall
      actions={[
        { label: "Delete", icon: "delete", tone: "danger", onSelect: vi.fn() },
        { label: "Edit server", icon: "rename", onSelect: vi.fn() },
      ]}
      onAction={vi.fn()}
    />,
  );
  expect(
    screen
      .getAllByRole("menuitem", { hidden: true })
      .map((item) => item.textContent),
  ).toEqual([
    "Edit server",
    "Kill",
    "Update game files",
    "Update runtime image",
    "Reinstall",
    "Delete",
  ]);
});
