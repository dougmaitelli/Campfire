import { RuntimeState, ServerAction } from "../../contracts/domains";
import type { RuntimeStatus } from "../../api/runtime";

export interface LifecycleControlState {
  showPower: boolean;
  canRestart: boolean;
  showGameUpdate: boolean;
  canUpdateGame: boolean;
  showRuntimeUpdate: boolean;
  canUpdateRuntime: boolean;
  running: boolean;
  install: boolean;
  canStop: boolean;
  blocked: boolean;
}

export function lifecycleControlState(
  status: RuntimeStatus | undefined,
  disabled: boolean,
  {
    canOperate = true,
    canReinstall = false,
    emberReviewRequired = false,
    runtimeUpdateDisabled = false,
  } = {},
): LifecycleControlState {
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
  const blocked =
    disabled ||
    !status ||
    recoveryPending ||
    status.busy ||
    (!running && !install && status.state !== RuntimeState.Stopped);
  const showGameUpdate =
    canReinstall &&
    status?.steamcmd === true &&
    (!install ||
      status.update_incomplete === true ||
      status.operation === ServerAction.Update);
  const showRuntimeUpdate = canReinstall && status?.can_update_runtime === true;
  return {
    showPower: canOperate,
    canRestart: canOperate && !blocked && running,
    showGameUpdate,
    canUpdateGame:
      showGameUpdate &&
      !emberReviewRequired &&
      !blocked &&
      status.state !== RuntimeState.Restarting,
    showRuntimeUpdate,
    canUpdateRuntime:
      showRuntimeUpdate &&
      !runtimeUpdateDisabled &&
      !blocked &&
      !status.file_system_busy &&
      !status.update_incomplete &&
      (status.state === RuntimeState.Running ||
        status.state === RuntimeState.Stopped),
    running,
    install,
    canStop:
      !disabled &&
      (installing || ((running || recoveryPending) && !status.busy)),
    blocked,
  };
}
