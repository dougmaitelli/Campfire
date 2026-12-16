import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { RuntimeStatus } from "../../api/runtime";
import { RuntimeState, ServerAction } from "../../contracts/domains";
import { OperationBanner } from "../status/OperationBanner";
import { operationMessage } from "./operationMessage";
import {
  RuntimeOperationBanner,
  type OperationDismissal,
} from "./RuntimeOperationBanner";

export function ServerOperationFeedback({
  status,
  currentOperationID,
  requestedAction,
  requestError,
  supersededID,
  dismissRequestError,
  management,
  restoringInDialog,
  dismissal,
  onExpire,
}: {
  status: RuntimeStatus | undefined;
  currentOperationID: string | null;
  requestedAction: ServerAction | null;
  requestError: string | null;
  supersededID: string | undefined;
  dismissRequestError: () => void;
  management: { error: string | null; dismissError: () => void };
  restoringInDialog: boolean;
  dismissal: OperationDismissal;
  onExpire: () => void;
}) {
  const { t } = useTranslation();
  // Losing contact with Spark is not evidence that recovery finished.
  const [recovering, setRecovering] = useState(false);
  const recoveryPending =
    status?.runtime_recovery_pending === true ||
    (recovering && (!status || status.state === RuntimeState.Unknown));
  if (recovering !== recoveryPending) setRecovering(recoveryPending);

  const restore = requestedAction === ServerAction.Restore;
  const rejection =
    requestError &&
    !restore &&
    operationMessage({
      error: requestError,
      busy: false,
      ...(requestedAction && { operation: requestedAction }),
    });
  const recovery =
    recoveryPending &&
    operationMessage({ busy: false, runtime_recovery_pending: true });
  return (
    <>
      {recovery ? (
        <OperationBanner>
          <strong>{recovery.title}</strong> {recovery.detail}
        </OperationBanner>
      ) : (
        status &&
        status.operation !== ServerAction.Backup &&
        !restoringInDialog && (
          <RuntimeOperationBanner
            status={status}
            currentOperationID={currentOperationID}
            successTitle={
              restore
                ? t(
                    status.state === RuntimeState.Running
                      ? "serverBackups.backupRestoredTheServerIsRunning"
                      : "serverBackups.backupRestoredTheServerIsStopped",
                  )
                : undefined
            }
            onExpire={onExpire}
            dismissal={dismissal}
            hideFailure={
              !!rejection &&
              !!supersededID &&
              status.operation_id === supersededID
            }
          />
        )
      )}
      {requestError && (
        <OperationBanner onDismiss={dismissRequestError}>
          {rejection ? (
            <>
              <strong>{rejection.title}</strong> {rejection.detail}
            </>
          ) : (
            requestError
          )}
        </OperationBanner>
      )}
      {management.error && (
        <OperationBanner onDismiss={management.dismissError}>
          {management.error}
        </OperationBanner>
      )}
    </>
  );
}
