import type { ComponentProps } from "react";
import { useTranslation } from "react-i18next";
import type { Plugin } from "../../api/plugins";
import type { Server } from "../../api/servers";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { PluginApproval } from "./PluginAccess";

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
  const { id, version } = plugin.manifest;
  const webhook = plugin.manifest.actions?.some(({ triggers }) =>
    triggers.includes("webhook"),
  );
  return (
    <ConfirmDialog
      {...props}
      title={t(`plugins.${action}Title`)}
      description={
        action === "enable"
          ? t(webhook ? "plugins.webhookApproval" : "plugins.approvalHelp", {
              id,
              version,
            })
          : t(`plugins.${action}Help`, { id })
      }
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
