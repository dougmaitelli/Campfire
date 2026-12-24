import type { ComponentProps } from "react";
import { useTranslation } from "react-i18next";
import type { Plugin } from "../../api/plugins";
import type { Server } from "../../api/servers";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { PluginApproval } from "./PluginAccess";
import { hasServerTriggers } from "./pluginFields";

export type PluginLifecycleAction = "enable" | "disable" | "delete";

type Props = Pick<
  ComponentProps<typeof ConfirmDialog>,
  "busy" | "disabled" | "error" | "onClose" | "onConfirm"
> & {
  action: PluginLifecycleAction;
  plugin: Plugin;
  servers: Server[];
};

export function PluginActionDialog({
  action,
  plugin,
  servers,
  ...props
}: Props) {
  const { t } = useTranslation();
  const { manifest } = plugin;
  const { id, version, actions, pages, settings } = manifest;
  let description: string;
  if (action === "enable") {
    description = t("plugins.approvalHelp", { id, version });
    if (settings?.length) description += ` ${t("plugins.settingsApproval")}`;
    if (actions?.some(({ triggers }) => triggers.includes("webhook")))
      description += ` ${t("plugins.webhookApproval")}`;
  } else if (action === "disable") {
    description = t("plugins.disableHelp", { id });
    if (manifest.auth_provider)
      description += ` ${t("plugins.disableProvider")}`;
    if (pages?.length) description += ` ${t("plugins.disablePages")}`;
    if (hasServerTriggers(manifest)) {
      description += ` ${t("plugins.disableRuns")}`;
      if (actions?.some(({ triggers }) => triggers.includes("schedule")))
        description += ` ${t("plugins.disableSchedules")}`;
    }
  } else {
    description = t("plugins.deleteHelp", { id });
  }
  return (
    <ConfirmDialog
      {...props}
      title={t(`plugins.${action}Title`)}
      description={description}
      confirmLabel={t(
        action === "enable"
          ? "plugins.approve"
          : action === "disable"
            ? "plugins.disable"
            : "common.delete",
      )}
      danger={action === "delete"}
      warning={action !== "delete"}
    >
      {action === "enable" && (
        <PluginApproval plugin={plugin} servers={servers} />
      )}
    </ConfirmDialog>
  );
}
