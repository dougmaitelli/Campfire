import { RuntimeState, type LifecycleAction } from "../../contracts/domains";
import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { ActionMenu, type ActionMenuItem } from "../forms/ActionMenu";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { type RuntimeStatus, ServerAction } from "../../api/runtime";
import { lifecycleControlState } from "./lifecycleControlState";

export type ServerControlAction = Exclude<
  LifecycleAction,
  ServerAction.Backup | ServerAction.Restore
>;

export function ServerLifecycleControls({
  status,
  disabled,
  canReinstall,
  emberReviewRequired = false,
  runtimeUpdateDisabled = false,
  canOperate = true,
  actions = [],
  onAction,
}: {
  status: RuntimeStatus | undefined;
  disabled: boolean;
  canReinstall: boolean;
  emberReviewRequired?: boolean;
  runtimeUpdateDisabled?: boolean;
  canOperate?: boolean;
  actions?: ActionMenuItem[];
  onAction: (action: ServerControlAction) => void;
}) {
  const { t } = useTranslation();
  const startupPending =
    status?.state === RuntimeState.Starting ||
    status?.state === RuntimeState.Restarting;
  const {
    canStop,
    blocked,
    running,
    install,
    canRestart,
    showGameUpdate,
    canUpdateGame,
    showRuntimeUpdate,
    canUpdateRuntime,
  } = lifecycleControlState(status, disabled, {
    canOperate,
    canReinstall,
    emberReviewRequired,
    runtimeUpdateDisabled,
  });
  const items: ActionMenuItem[] = actions.filter(
    (item) => item.tone !== "danger",
  );
  if (canOperate)
    items.push({
      label: t("common.kill"),
      icon: "kill",
      tone: "danger",
      disabled: !canStop,
      onSelect: () => onAction(ServerAction.Kill),
    });
  if (showGameUpdate) {
    items.push({
      label: t("serverOperationsPage.updateGameFiles"),
      icon: "download",
      tone: "warning",
      disabled: !canUpdateGame,
      onSelect: () => onAction(ServerAction.Update),
    });
  }
  if (showRuntimeUpdate) {
    items.push({
      label: t("serverOperationsPage.updateRuntimeImage"),
      icon: "download",
      tone: "warning",
      disabled: !canUpdateRuntime,
      onSelect: () => onAction(ServerAction.UpdateRuntime),
    });
  }
  if (canOperate && canReinstall) {
    items.push({
      label: t("common.reinstall"),
      icon: "download",
      tone: "warning",
      disabled: blocked || install || running,
      onSelect: () => onAction(ServerAction.Reinstall),
    });
  }
  items.push(...actions.filter((item) => item.tone === "danger"));
  return (
    <>
      {canOperate && (
        <>
          <Button
            iconOnly
            variant="success"
            title={t("common.start")}
            aria-label={t("common.start")}
            disabled={blocked || install || running}
            aria-busy={startupPending}
            onClick={() => onAction(ServerAction.Start)}
          >
            <NavigationIcon name="play" filled />
          </Button>
          <Button
            iconOnly
            variant="warning"
            title={t("common.stop")}
            aria-label={t("common.stop")}
            disabled={!canStop}
            onClick={() => onAction(ServerAction.Stop)}
          >
            <NavigationIcon name="stop" filled />
          </Button>
          <Button
            iconOnly
            variant="secondary"
            title={t("common.restart")}
            aria-label={t("common.restart")}
            disabled={!canRestart}
            onClick={() => onAction(ServerAction.Restart)}
          >
            <NavigationIcon name="restart" />
          </Button>
        </>
      )}
      {items.length > 0 && (
        <ActionMenu label={t("common.moreServerActions")} items={items} />
      )}
    </>
  );
}
