import {
  OperationState,
  RuntimeState,
  ServerAction,
} from "../../contracts/domains";
import type { RuntimeStatus } from "../../api/runtime";

const editableFileStates: RuntimeState[] = [
  RuntimeState.Running,
  RuntimeState.Stopped,
  RuntimeState.Exited,
  RuntimeState.NotInstalled,
  RuntimeState.Starting,
  RuntimeState.Stopping,
  RuntimeState.Restarting,
];

export function canEditServerFiles(status: RuntimeStatus | undefined) {
  return (
    !!status &&
    !status.file_system_busy &&
    editableFileStates.includes(status.state)
  );
}

export function stoppedOrReady(status: RuntimeStatus | undefined): boolean {
  return (
    status?.state === RuntimeState.Stopped ||
    (status?.state === RuntimeState.Running && status.ready)
  );
}

export interface LifecycleControlState {
  showPower: boolean;
  canRestart: boolean;
  showGameUpdate: boolean;
  canUpdateGame: boolean;
  maintenanceRetry: ServerAction.Update | ServerAction.Reinstall | undefined;
  canRunReinstall: boolean;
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
  { canOperate = true, canReinstall = false } = {},
): LifecycleControlState {
  const interruptibleInstaller =
    status?.busy === true &&
    (status.operation === ServerAction.Install ||
      status.operation === ServerAction.Update ||
      status.operation === ServerAction.Reinstall);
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
  let maintenanceRetry: LifecycleControlState["maintenanceRetry"];
  if (status?.state === RuntimeState.NotInstalled) {
    const failed =
      status.operation_state === OperationState.Failed ||
      status.operation_state === OperationState.Interrupted;
    if (failed && status.operation === ServerAction.Reinstall) {
      maintenanceRetry = ServerAction.Reinstall;
    } else if (
      status.update_incomplete ||
      (failed && status.operation === ServerAction.Update)
    ) {
      maintenanceRetry = status.steamcmd
        ? ServerAction.Update
        : ServerAction.Reinstall;
    }
  }
  const showGameUpdate =
    canReinstall &&
    status?.steamcmd === true &&
    (!install ||
      maintenanceRetry === ServerAction.Update ||
      status.update_incomplete === true);
  const showRuntimeUpdate = canReinstall && status?.can_update_runtime === true;
  const stable = stoppedOrReady(status);
  return {
    showPower: canOperate,
    canRestart: canOperate && !blocked && running && stable,
    maintenanceRetry,
    canRunReinstall:
      canReinstall &&
      !blocked &&
      (status.state === RuntimeState.Stopped || !!maintenanceRetry),
    showGameUpdate,
    canUpdateGame: showGameUpdate && !blocked && (stable || install),
    showRuntimeUpdate,
    canUpdateRuntime:
      showRuntimeUpdate &&
      !blocked &&
      !status.file_system_busy &&
      !status.update_incomplete &&
      stable,
    running,
    install,
    canStop:
      !disabled &&
      (interruptibleInstaller ||
        ((running || recoveryPending) && !status.busy)),
    blocked,
  };
}
