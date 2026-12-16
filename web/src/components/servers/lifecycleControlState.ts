import { RuntimeState, ServerAction } from "../../contracts/domains";
import type { RuntimeStatus } from "../../api/runtime";

export function lifecycleControlState(
  status: RuntimeStatus | undefined,
  disabled: boolean,
) {
  const installing =
    status?.busy === true &&
    [ServerAction.Install, ServerAction.Reinstall, ServerAction.Update].some(
      (value) => value === status.operation,
    );
  const recoveryPending = status?.runtime_recovery_pending === true;
  const running =
    status?.state === RuntimeState.Running ||
    status?.state === RuntimeState.Restarting;
  const install =
    status?.state === RuntimeState.NotInstalled ||
    status?.state === RuntimeState.Deleted;
  return {
    canUpdateRuntime:
      !disabled &&
      status?.can_update_runtime === true &&
      !recoveryPending &&
      !status.busy &&
      !status.file_system_busy &&
      !status.update_incomplete &&
      (status.state === RuntimeState.Running ||
        status.state === RuntimeState.Stopped),
    running,
    install,
    canStop:
      !disabled &&
      (installing || ((running || recoveryPending) && !status.busy)),
    blocked:
      disabled ||
      !status ||
      recoveryPending ||
      status.busy ||
      (!running && !install && status.state !== RuntimeState.Stopped),
  };
}
