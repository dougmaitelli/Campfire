import { render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { ServerOperationFeedback } from "../../src/components/servers/ServerOperationFeedback";
import {
  OperationState,
  RuntimeState,
  ServerAction,
} from "../../src/contracts/domains";
import { runtimeStatus } from "../fixtures";

test.each([ServerAction.UpdateRuntime, ServerAction.Stop, ServerAction.Kill])(
  "after a failed %s, losing contact with Spark does not clear recovery instructions",
  (operation) => {
    const props = {
      currentOperationID: null,
      requestedAction: null,
      requestError: null,
      supersededID: undefined,
      dismissRequestError: vi.fn(),
      management: { error: null, dismissError: vi.fn() },
      restoringInDialog: false,
      dismissal: { dismissed: undefined, dismiss: vi.fn() },
      onExpire: vi.fn(),
    };
    const failed = runtimeStatus({
      state: RuntimeState.Paused,
      ready: false,
      operation,
      operation_state: OperationState.Failed,
      runtime_recovery_pending: true,
    });
    const view = render(
      <ServerOperationFeedback {...props} status={undefined} />,
    );
    const instructions = /restart Spark to retry recovery/;
    for (const status of [
      failed,
      undefined,
      runtimeStatus({ state: RuntimeState.Unknown, ready: false }),
    ]) {
      view.rerender(<ServerOperationFeedback {...props} status={status} />);
      expect(screen.getByRole("alert").textContent).toMatch(instructions);
      expect(
        screen.queryByRole("button", { name: "Dismiss operation message" }),
      ).toBeNull();
    }
    view.rerender(
      <ServerOperationFeedback
        {...props}
        status={runtimeStatus({ state: RuntimeState.Stopped })}
      />,
    );
    expect(screen.queryByText(instructions)).toBeNull();
  },
);
