import { expect, test } from "vitest";
import { canEditServerFiles } from "../../src/components/servers/lifecycleControlState";
import { RuntimeState } from "../../src/contracts/domains";
import { runtimeStatus } from "../fixtures";

test.each([
  RuntimeState.Starting,
  RuntimeState.Stopping,
  RuntimeState.Restarting,
  RuntimeState.Running,
  RuntimeState.Stopped,
  RuntimeState.Exited,
  RuntimeState.NotInstalled,
])(
  "file access during %s follows the filesystem lock, not general activity",
  (state) => {
    const status = runtimeStatus({ state, busy: true });
    expect(canEditServerFiles(status)).toBe(true);
    expect(canEditServerFiles({ ...status, file_system_busy: true })).toBe(
      false,
    );
  },
);

test.each([
  RuntimeState.Installing,
  RuntimeState.Reinstalling,
  RuntimeState.Updating,
  RuntimeState.Deleting,
  RuntimeState.Offline,
  RuntimeState.Unknown,
  RuntimeState.Paused,
])("an unlocked filesystem alone does not allow editing while %s", (state) => {
  expect(canEditServerFiles(runtimeStatus({ state }))).toBe(false);
});

test("editing is disabled until runtime status arrives", () => {
  expect(canEditServerFiles(undefined)).toBe(false);
});
