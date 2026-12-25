import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import { useResourceDetails } from "../../hooks/useResourceDetails";
import { serverOptions } from "../../api/access";
import type { APIError } from "../../api/client";
import { canPerformServer } from "../../permissions";
import i18n from "../../i18n";
import {
  listServers,
  isServerNotFound,
  restrictServerAccess,
  type Server,
} from "../../api/servers";
import { ServerDrawer } from "../../drawers/ServerDrawer";
import { ContentState } from "../layout/ContentState";
import { Drawer } from "../layout/Drawer";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";

export type EditorMode = "configure" | "manageAccess" | "updateEmber";
export type EditorInventory = "current" | "fleet";

export function ServerSettingsDrawer({
  server,
  inventory,
  liveServer,
  mode,
  restricted,
  onClose,
  onAccessDenied,
  onSaved,
}: {
  server: Server;
  inventory: EditorInventory;
  liveServer: Server;
  mode: EditorMode;
  restricted: boolean;
  onClose: () => void;
  onAccessDenied: (cause: APIError) => void;
  onSaved: (server: Server) => void;
}) {
  const { t } = useTranslation();
  const load = useCallback(
    async (signal: AbortSignal) => {
      // Panel filters editor bindings. The alert shortcut needs no fleet read.
      const [options, servers] = await Promise.all([
        mode === "manageAccess" ? null : serverOptions(signal, server.id),
        inventory === "fleet" ? listServers(signal) : [server],
      ]);
      const snapshot = servers.find((item) => item.id === server.id);
      // Platform authority for an Ember update is checked by the launcher.
      if (
        !snapshot ||
        !canPerformServer(snapshot, mode === "updateEmber" ? "view" : mode)
      )
        throw new Error(i18n.t("serversPage.unableToLoadServerEditor"));
      return { server: snapshot, servers, options };
    },
    [mode, inventory, server],
  );
  const { data, error, refresh } = useResourceDetails(load, {
    onMissing(cause) {
      if (!isServerNotFound(cause)) return false;
      onAccessDenied(cause);
      return true;
    },
  });
  if (!data)
    return (
      <Drawer
        title={t("logAlerts.settingsAction")}
        busy={false}
        onClose={onClose}
        footerLeft={<Button onClick={onClose}>{t("common.cancel")}</Button>}
        footerRight={
          error && <Button onClick={refresh}>{t("common.retry")}</Button>
        }
      >
        <div className="panel-content page-inset">
          {error ? (
            <InlineMessage>{error}</InlineMessage>
          ) : (
            <ContentState loading compact loadingLabel={t("common.loading")} />
          )}
        </div>
      </Drawer>
    );
  const { options } = data;
  return (
    <ServerDrawer
      server={restrictServerAccess(data.server, liveServer)}
      accessOnly={mode === "manageAccess"}
      applyRevision={mode === "updateEmber"}
      emberConfiguration={options?.ember_configuration}
      emberManagedChanges={options?.ember_managed_changes}
      runtimeRestricted={restricted}
      s3Configured={options?.s3_available ?? false}
      sparks={options?.sparks ?? []}
      embers={options?.embers ?? []}
      servers={data.servers}
      onClose={onClose}
      onAccessDenied={onAccessDenied}
      onSaved={onSaved}
    />
  );
}
