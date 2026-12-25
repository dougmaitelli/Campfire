import { ServerAction, type LifecycleAction } from "../../contracts/domains";
import type { LifecycleControlState } from "./lifecycleControlState";

export type ServerControlAction = Exclude<
  LifecycleAction,
  ServerAction.Backup | ServerAction.Restore
>;

interface LifecycleConfirmation {
  label: string;
  description: string;
  tone: "danger" | "warning";
  enabled: (controls: LifecycleControlState) => boolean;
}

export const confirmations = {
  [ServerAction.Update]: {
    label: "serverOperationsPage.updateGameFiles",
    description: "serverOperationsPage.updateSteamDescription",
    tone: "warning",
    enabled: (controls) => controls.canUpdateGame,
  },
  [ServerAction.UpdateRuntime]: {
    label: "serverOperationsPage.updateRuntimeImage",
    description: "serverOperationsPage.updateRuntimeDescription",
    tone: "warning",
    enabled: (controls) => controls.canUpdateRuntime,
  },
  [ServerAction.Kill]: {
    label: "serverOperationsPage.killServer",
    description:
      "serverOperationsPage.forceTheServerToStopImmediatelyUnsavedGameDataMay",
    tone: "danger",
    enabled: (controls) => controls.showPower && controls.canStop,
  },
  [ServerAction.Reinstall]: {
    label: "serverOperationsPage.reinstallServer",
    description: "serverOperationsPage.reinstallDescription",
    tone: "warning",
    enabled: (controls) => controls.canRunReinstall,
  },
} as const satisfies Partial<
  Record<ServerControlAction, LifecycleConfirmation>
>;

export type ConfirmedAction = keyof typeof confirmations;

export function needsConfirmation(
  action: ServerControlAction,
): action is ConfirmedAction {
  return Object.hasOwn(confirmations, action);
}
