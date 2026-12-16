import {
  ServerAction,
  OperationState,
  RuntimeErrorCode,
  RuntimeUpdateResult,
} from "../../src/contracts/domains";
import assert from "node:assert/strict";
import { test } from "vitest";
import { operationMessage } from "../../src/components/servers/operationMessage";

test("operation failures have context and formatted details", () => {
  assert.deepEqual(
    operationMessage({
      operation: ServerAction.Install,
      operation_state: OperationState.Failed,
      busy: false,
      error_code: RuntimeErrorCode.InstallerFailed,
      progress: "Any display text",
      error: "installer script failed",
    }),
    {
      title: "Installation failed.",
      detail: "Installer script failed.",
      tone: "error",
    },
  );
});

test("display text does not decide whether an operation failed", () => {
  const result = operationMessage({
    operation: ServerAction.Start,
    operation_state: OperationState.Running,
    busy: true,
    progress: "Failed is only text",
  });
  assert.equal(result?.tone, "info");
  assert.equal(result?.title, "Server start in progress.");
});

test("an error remains visible when no operation state or code is supplied", () => {
  assert.deepEqual(
    operationMessage({
      operation: ServerAction.Install,
      busy: false,
      progress: "Failed",
      error:
        "docker operation failed; inspect Docker and server logs on the Spark",
    }),
    {
      title: "Installation failed.",
      detail:
        "Docker operation failed; inspect Docker and server logs on the Spark.",
      tone: "error",
    },
  );
});

test("runtime image progress and outcomes use structured results, not log text", () => {
  const status = {
    operation: ServerAction.UpdateRuntime,
    operation_id: "image",
    operation_state: OperationState.Running,
    busy: true,
    progress: "pulling image",
  };
  assert.deepEqual(operationMessage(status), {
    title: "Runtime image update in progress.",
    detail: "Pulling image.",
    tone: "info",
  });
  const complete = {
    ...status,
    operation_state: OperationState.Succeeded,
    busy: false,
    runtime_update_result: RuntimeUpdateResult.Unchanged,
  };
  assert.equal(operationMessage(complete, "other"), null);
  assert.deepEqual(operationMessage(complete, "image"), {
    title: "Already up to date.",
    tone: "success",
  });
  assert.deepEqual(
    operationMessage(
      { ...complete, runtime_update_result: RuntimeUpdateResult.Updated },
      "image",
    ),
    { title: "Runtime image updated.", tone: "success" },
  );
});

test.each([
  [RuntimeUpdateResult.RolledBack, "Previous runtime restored."],
  [RuntimeUpdateResult.RollbackFailed, "Runtime rollback failed."],
] as const)(
  "runtime failure %s preserves the error and recovery outcome",
  (result, recovery) => {
    assert.deepEqual(
      operationMessage({
        operation: ServerAction.UpdateRuntime,
        operation_state: OperationState.Failed,
        runtime_update_result: result,
        busy: false,
        error: "new container failed to start",
      }),
      {
        title: `Runtime image update failed. ${recovery}`,
        detail: "New container failed to start.",
        tone: "error",
      },
    );
  },
);

test("an idle operation is not described as in progress", () => {
  assert.equal(
    operationMessage({
      operation: ServerAction.Install,
      busy: false,
      progress: "Any text",
    })?.title,
    "Server status.",
  );
});

test("interrupted operations keep their own state", () => {
  assert.equal(
    operationMessage({
      operation: ServerAction.Backup,
      operation_state: OperationState.Interrupted,
      busy: false,
      error_code: RuntimeErrorCode.OperationInterrupted,
    })?.title,
    "Backup interrupted.",
  );
});

test("success messages only appear for the operation started in this page session", () => {
  const status = {
    operation: ServerAction.Start,
    operation_id: "start-1",
    operation_state: OperationState.Succeeded,
    busy: false,
  };
  assert.equal(operationMessage(status), null);
  assert.equal(operationMessage(status, "start-2"), null);
  assert.equal(operationMessage({ ...status, busy: true }, "start-1"), null);
  assert.deepEqual(operationMessage(status, "start-1"), {
    title: "Server start completed.",
    tone: "success",
  });
});
