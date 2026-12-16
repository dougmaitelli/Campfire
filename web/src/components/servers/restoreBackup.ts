import i18n from "../../i18n";
import { APIError } from "../../api/client";
import {
  serverAction,
  serverStatus,
  type RuntimeStatus,
} from "../../api/runtime";
import {
  OperationState,
  RuntimeState,
  ServerAction,
} from "../../contracts/domains";

export type RestorePhase =
  | typeof ServerAction.Stop
  | typeof ServerAction.Restore
  | typeof ServerAction.Start;

export class RestoreUnconfirmed extends Error {}

const unconfirmedKeys = {
  stop: "serverBackups.restoreStopUnconfirmed",
  restore: "serverBackups.restoreUnconfirmed",
  start: "serverBackups.restoreRestartUnconfirmed",
} as const;

export async function restoreBackup(
  serverID: string,
  archive: string,
  options: { stop: boolean; restart: boolean },
  signal: AbortSignal,
  onStatus: (status: RuntimeStatus) => void,
  onPhase: (phase: RestorePhase) => void,
): Promise<RuntimeStatus> {
  async function run(action: RestorePhase, expectedState: RuntimeState) {
    signal.throwIfAborted();
    onPhase(action);
    const unconfirmed = (cause?: unknown) =>
      new RestoreUnconfirmed(i18n.t(unconfirmedKeys[action]), { cause });
    let status: RuntimeStatus;
    try {
      status = await serverAction(
        serverID,
        action === ServerAction.Restore
          ? { action, backup: archive }
          : { action },
      );
    } catch (cause) {
      // Only an explicit rejection tells us the step did not start.
      if (
        cause instanceof APIError &&
        cause.status < 500 &&
        cause.status !== 408
      )
        throw cause;
      throw unconfirmed(cause);
    }
    const operationID = status.operation_id;
    if (!operationID) throw unconfirmed();
    for (;;) {
      if (signal.aborted) throw unconfirmed(signal.reason);
      if (status.operation_id !== operationID)
        throw new RestoreUnconfirmed(
          i18n.t("serverBackups.restoreOperationChanged"),
        );
      onStatus(status);
      if (
        status.error ||
        status.error_code ||
        status.operation_state === OperationState.Failed ||
        status.operation_state === OperationState.Interrupted
      )
        throw new Error(
          status.error ?? i18n.t("serverBackups.restoreOperationFailed"),
        );
      if (!status.busy) {
        if (
          status.operation_state !== OperationState.Succeeded ||
          status.state !== expectedState
        )
          throw unconfirmed();
        return status;
      }
      await new Promise((resolve) => setTimeout(resolve, 1000));
      try {
        signal.throwIfAborted();
        status = await serverStatus(
          serverID,
          AbortSignal.any([signal, AbortSignal.timeout(12000)]),
        );
      } catch (cause) {
        throw unconfirmed(cause);
      }
    }
  }

  signal.throwIfAborted();
  const initial = await serverStatus(
    serverID,
    AbortSignal.any([signal, AbortSignal.timeout(12000)]),
  );
  signal.throwIfAborted();
  if (initial.busy) throw new Error(i18n.t("serverBackups.restoreServerBusy"));
  const running = initial.state === RuntimeState.Running;
  if (running && !options.stop)
    throw new Error(i18n.t("serverBackups.restoreStopNotConfirmed"));
  if (
    !running &&
    initial.state !== RuntimeState.Stopped &&
    initial.state !== RuntimeState.NotInstalled
  )
    throw new Error(i18n.t("serverBackups.restoreServerBusy"));
  if (running) await run(ServerAction.Stop, RuntimeState.Stopped);
  const restored = await run(ServerAction.Restore, RuntimeState.Stopped);
  return running && options.restart
    ? run(ServerAction.Start, RuntimeState.Running)
    : restored;
}
