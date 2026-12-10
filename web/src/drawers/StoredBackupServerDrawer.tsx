import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { serverOptions, type ServerOptions } from "../api/access";
import { listServers, type Server } from "../api/servers";
import {
  cancelBackupImport,
  prepareStoredBackup,
  type BackupImport,
} from "../api/backupImports";
import { Drawer } from "../components/layout/Drawer";
import { InlineMessage } from "../components/status/InlineMessage";
import { ServerDrawer } from "./ServerDrawer";
import { Button } from "../components/forms/Button";
import i18n from "../i18n";

export function StoredBackupServerDrawer({
  archiveID,
  onClose,
  onSaved,
}: {
  archiveID: string;
  onClose: () => void;
  onSaved: (server: Server) => void;
}) {
  const { t } = useTranslation();
  const [prepared, setPrepared] = useState<{
    backup: BackupImport;
    options: ServerOptions;
    servers: Server[];
  } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const token = useRef<string | null>(null);
  const [cancelling, setCancelling] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    void Promise.all([
      prepareStoredBackup(archiveID, controller.signal).then((backup) => {
        if (controller.signal.aborted)
          void cancelBackupImport(backup.token).catch(() => undefined);
        else token.current = backup.token;
        return backup;
      }),
      serverOptions(controller.signal),
      listServers(controller.signal),
    ])
      .then(([backup, options, servers]) => {
        if (!controller.signal.aborted)
          setPrepared({ backup, options, servers });
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setError(
            cause instanceof Error
              ? cause.message
              : i18n.t("backupImports.failed"),
          );
      });
    return () => {
      controller.abort();
      if (token.current) {
        void cancelBackupImport(token.current).catch(() => undefined);
        token.current = null;
      }
    };
  }, [archiveID]);
  async function cancel() {
    if (token.current) {
      setCancelling(true);
      try {
        await cancelBackupImport(token.current);
        token.current = null;
      } catch (cause) {
        setError(
          cause instanceof Error
            ? cause.message
            : t("backupImports.cancelFailed"),
        );
        setCancelling(false);
        return;
      }
    }
    onClose();
  }
  if (prepared && !error && !cancelling)
    return (
      <ServerDrawer
        server={null}
        backup={prepared.backup}
        sparks={prepared.options.sparks}
        embers={[prepared.backup.ember]}
        s3Configured={prepared.options.s3_available}
        servers={prepared.servers}
        onClose={() => {
          // The server wizard releases the staged import on cancel or success.
          token.current = null;
          onClose();
        }}
        onSaved={onSaved}
      />
    );
  return (
    <Drawer
      title={t("backupImports.create")}
      description={t("backupLibrary.prepareDescription")}
      onClose={() => void cancel()}
      busy={cancelling}
      footerLeft={
        <Button disabled={cancelling} onClick={() => void cancel()}>
          {t("common.cancel")}
        </Button>
      }
      footerRight={null}
    >
      {error ? (
        <InlineMessage role="alert">{error}</InlineMessage>
      ) : (
        <p role="status">
          {t(
            cancelling
              ? "backupImports.cancelling"
              : "backupImports.validating",
          )}
        </p>
      )}
    </Drawer>
  );
}
