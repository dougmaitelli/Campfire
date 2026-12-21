import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  runServerPluginAction,
  type ServerPluginActions,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { usePluginAction } from "../../hooks/usePluginAction";
import { Button } from "../forms/Button";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { ContentState } from "../layout/ContentState";
import { PluginActionField } from "../plugins/PluginActionField";
import { PluginField } from "../plugins/PluginField";

export function ServerPluginActionDialog({
  server,
  options,
  loadError,
  refresh,
  onClose,
  onQueued,
}: {
  server: Server;
  options: ServerPluginActions[] | undefined;
  loadError: string | undefined;
  refresh: () => void;
  onClose: () => void;
  onQueued: () => void;
}) {
  const { t } = useTranslation();
  const [pluginID, setPluginID] = useState("");
  const [actionID, setActionID] = useState("");
  const plugin = options?.find((item) => item.plugin_id === pluginID);
  const action = plugin?.actions.find((item) => item.id === actionID);
  const { busy, error, perform, clearError } = usePluginAction(reload);

  function reload() {
    // Even identical IDs can refer to different code after a refresh.
    setActionID("");
    refresh();
  }

  async function run() {
    if (!plugin || !action) return;
    await runServerPluginAction(server.id, plugin, action.id);
    onQueued();
  }

  return (
    <ConfirmDialog
      title={t("plugins.runOnServer")}
      description={t("plugins.runOnServerHelp", { server: server.name })}
      confirmLabel={t("schedulesPage.runNow")}
      busy={busy}
      disabled={!action}
      error={error}
      onClose={onClose}
      onConfirm={() => void perform(run)}
    >
      <div className="confirm-dialog-fields form-stack">
        {options?.length ? (
          <>
            <PluginField
              options={options}
              value={plugin?.plugin_id}
              disabled={busy}
              onChange={(id) => {
                clearError();
                setPluginID(id);
                setActionID("");
              }}
              onRefresh={reload}
            />
            {plugin && (
              <PluginActionField
                actions={plugin.actions}
                value={action}
                disabled={busy}
                onChange={(id) => {
                  clearError();
                  setActionID(id);
                }}
              />
            )}
          </>
        ) : (
          <ContentState
            compact
            resource={t("common.plugins")}
            loading={!loadError && !options}
            error={loadError}
            onRetry={reload}
            emptyMessage={t("plugins.noServerActions")}
            emptyAction={
              <Button onClick={reload}>{t("common.refresh")}</Button>
            }
          />
        )}
      </div>
    </ConfirmDialog>
  );
}
