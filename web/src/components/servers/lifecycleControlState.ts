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
  const running =
    status?.state === RuntimeState.Running ||
    status?.state === RuntimeState.Restarting;
  const install =
    status?.state === RuntimeState.NotInstalled ||
    status?.state === RuntimeState.Deleted;
  return {
    running,
    install,
    canStop: !disabled && (installing || (running && !status.busy)),
    blocked:
      disabled ||
      !status ||
      status.busy ||
      (!running && !install && status.state !== RuntimeState.Stopped),
  };
}
