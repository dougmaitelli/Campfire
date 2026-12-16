import type { RuntimeStatus } from "../../api/runtime";
import { OperationBanner } from "../status/OperationBanner";
import { WorkProgress } from "../status/WorkProgress";
import { operationMessage } from "./operationMessage";

export interface OperationDismissal {
  dismissed: string | undefined;
  dismiss: (key: string) => void;
}

export function RuntimeOperationBanner({
  status,
  currentOperationID,
  successTitle,
  onExpire,
  dismissal,
  hideFailure = false,
}: {
  status: RuntimeStatus;
  currentOperationID: string | null;
  successTitle?: string | undefined;
  onExpire: () => void;
  dismissal: OperationDismissal;
  hideFailure?: boolean;
}) {
  const message = operationMessage(status, currentOperationID);
  const progress = status.busy && status.work_progress;
  if (!message && !progress) return null;
  const tone = message?.tone ?? "info";
  let onDismiss;
  if (tone === "error" && !status.runtime_recovery_pending) {
    const key =
      status.operation_id ??
      `${status.operation}:${status.error_code}:${status.error}`;
    if (hideFailure || dismissal.dismissed === key) return null;
    onDismiss = () => dismissal.dismiss(key);
  } else if (tone === "success") onDismiss = onExpire;

  return (
    <OperationBanner
      key={status.operation_id}
      tone={tone}
      onDismiss={onDismiss}
    >
      {message && (
        <strong>
          {tone === "success" ? (successTitle ?? message.title) : message.title}
        </strong>
      )}
      {progress && tone === "info" ? (
        <WorkProgress progress={progress} operationID={status.operation_id} />
      ) : (
        message?.detail && <> {message.detail}</>
      )}
    </OperationBanner>
  );
}
