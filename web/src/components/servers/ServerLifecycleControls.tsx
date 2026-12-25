import { RuntimeState } from "../../contracts/domains";
import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { ActionMenu, type ActionMenuItem } from "../forms/ActionMenu";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { type RuntimeStatus, ServerAction } from "../../api/runtime";
import { lifecycleControlState } from "./lifecycleControlState";
import {
  confirmations,
  type ConfirmedAction,
  type ServerControlAction,
} from "./lifecycleConfirmations";

export function ServerLifecycleControls({
  status,
  disabled,
  canReinstall,
  canOperate = true,
  actions = [],
  onMenuOpen,
  onAction,
}: {
  status: RuntimeStatus | undefined;
  disabled: boolean;
  canReinstall: boolean;
  canOperate?: boolean;
  actions?: ActionMenuItem[];
  onMenuOpen?: (() => void) | undefined;
  onAction: (action: ServerControlAction) => void;
}) {
  const { t } = useTranslation();
  const startupPending =
    status?.state === RuntimeState.Starting ||
    status?.state === RuntimeState.Restarting;
  const controls = lifecycleControlState(status, disabled, {
    canOperate,
    canReinstall,
  });
  const { canStop, blocked, running, install, canRestart } = controls;
  function confirmationProps(
    action: ConfirmedAction,
    label = t(confirmations[action].label),
  ) {
    const { tone, enabled } = confirmations[action];
    return {
      label,
      tone,
      disabled: !enabled(controls),
      onSelect: () => onAction(action),
    };
  }
  const items: ActionMenuItem[] = actions.filter(
    (item) => item.tone !== "danger",
  );
  if (canOperate)
    items.push({
      ...confirmationProps(ServerAction.Kill, t("common.kill")),
      icon: "kill",
    });
  if (controls.showGameUpdate) {
    items.push({
      ...confirmationProps(ServerAction.Update),
      icon: "download",
    });
  }
  if (controls.showRuntimeUpdate) {
    items.push({
      ...confirmationProps(ServerAction.UpdateRuntime),
      icon: "download",
    });
  }
  if (canOperate && canReinstall) {
    items.push({
      ...confirmationProps(ServerAction.Reinstall, t("common.reinstall")),
      icon: "download",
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
        <ActionMenu
          label={t("common.moreServerActions")}
          items={items}
          onOpen={onMenuOpen}
        />
      )}
    </>
  );
}
