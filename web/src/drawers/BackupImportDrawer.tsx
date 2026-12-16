import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Drawer } from "../components/layout/Drawer";
import { FormField } from "../components/forms/FormField";
import { TextInput } from "../components/forms/TextInput";
import { Button } from "../components/forms/Button";
import { InlineMessage } from "../components/status/InlineMessage";
import { OperationProgress } from "../components/status/OperationProgress";
import { DetailsList, DetailItem } from "../components/layout/DetailsList";
import { formatBytes } from "../utils/formatBytes";
import { BackupMode } from "../api/backups";
import {
  beginBackupImport,
  cancelBackupImport,
  publishBackupImport,
  uploadPortableBackup,
  type BackupImport,
} from "../api/backupImports";

export function BackupImportDrawer({
  serverID,
  libraryOnly = false,
  onClose,
  onReady,
}: {
  serverID?: string;
  libraryOnly?: boolean;
  onClose: () => void;
  onReady: (backup: BackupImport) => void;
}) {
  const { t } = useTranslation();
  const [backup, setBackup] = useState<BackupImport | null>(null);
  const [file, setFile] = useState<File | null>(null);
  const [bytes, setBytes] = useState<number | null>(0);
  const [operation, setOperation] = useState<
    "upload" | "publish" | "cancel" | null
  >(null);
  const busy = operation !== null;
  const publishing = operation === "publish";
  const [error, setError] = useState<string | null>(null);
  const controller = useRef<AbortController | null>(null);
  const token = useRef<string | null>(null);
  useEffect(
    () => () => {
      controller.current?.abort();
      if (token.current)
        void cancelBackupImport(token.current).catch(() => undefined);
    },
    [],
  );
  async function discard(): Promise<boolean> {
    if (!token.current) return true;
    setOperation("cancel");
    setError(null);
    try {
      await cancelBackupImport(token.current);
      token.current = null;
      setBackup(null);
      return true;
    } catch (cause) {
      setError(
        cause instanceof Error
          ? cause.message
          : t("backupImports.cancelFailed"),
      );
      return false;
    } finally {
      setOperation(null);
    }
  }
  async function cancel() {
    controller.current?.abort();
    if (await discard()) onClose();
  }
  async function choose(input: HTMLInputElement) {
    const selected = input.files?.[0];
    if (!selected || busy) return;
    const active = new AbortController();
    controller.current = active;
    if (token.current && !(await discard())) {
      input.value = "";
      return;
    }
    try {
      active.signal.throwIfAborted();
      setBackup(null);
      setFile(selected);
      setBytes(0);
      setError(null);
      setOperation("upload");
      const started = await beginBackupImport(
        selected,
        serverID,
        active.signal,
        libraryOnly,
      );
      if (active.signal.aborted) {
        void cancelBackupImport(started).catch(() => undefined);
        return;
      }
      token.current = started;
      const next = await uploadPortableBackup(
        selected,
        started,
        active.signal,
        setBytes,
      );
      active.signal.throwIfAborted();
      setBackup(next);
    } catch (cause) {
      if (active.signal.aborted) return;
      input.value = "";
      setError(
        cause instanceof Error ? cause.message : t("backupImports.failed"),
      );
      if (token.current) {
        // Keep the upload error. A failed cleanup can be retried on cancel or replacement.
        setOperation("cancel");
        await cancelBackupImport(token.current).then(
          () => {
            token.current = null;
          },
          () => undefined,
        );
      }
    } finally {
      if (!active.signal.aborted) setOperation(null);
    }
  }
  async function finish() {
    if (!backup || busy) return;
    if (!serverID) {
      if (!libraryOnly) token.current = null; // The server wizard owns the staged import.
      onReady(backup);
      return;
    }
    setOperation("publish");
    setError(null);
    try {
      await publishBackupImport(serverID, backup.token);
      onReady(backup);
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : t("backupImports.failed"),
      );
    } finally {
      setOperation(null);
    }
  }
  return (
    <Drawer
      title={t(
        serverID || libraryOnly
          ? "backupImports.upload"
          : "backupImports.create",
      )}
      description={t(
        serverID
          ? "backupImports.serverDescription"
          : "backupImports.description",
      )}
      busy={busy}
      onClose={() => void cancel()}
      footerLeft={
        <Button
          disabled={publishing || operation === "cancel"}
          onClick={() => void cancel()}
        >
          {t("common.cancel")}
        </Button>
      }
      footerRight={
        <Button
          variant="primary"
          disabled={!backup || busy}
          onClick={() => {
            void finish();
          }}
        >
          {t(
            libraryOnly
              ? "backupLibrary.done"
              : serverID
                ? "backupImports.upload"
                : "backupImports.continue",
          )}
        </Button>
      }
    >
      <div className="panel-content form-stack page-inset">
        <FormField label={t("backupImports.archive")}>
          <TextInput
            type="file"
            accept=".tar.gz,application/gzip"
            disabled={busy}
            onChange={(event) => void choose(event.currentTarget)}
          />
        </FormField>
        {error && <InlineMessage role="alert">{error}</InlineMessage>}
        {operation === "cancel" && (
          <p role="status">{t("backupImports.cancelling")}</p>
        )}
        {(operation === "upload" || publishing) && (
          <section aria-label={t("backupImports.progress")}>
            <p role="status">
              {t(
                publishing
                  ? "backupImports.publishing"
                  : bytes === null
                    ? "backupImports.validating"
                    : "backupImports.uploading",
              )}
            </p>
            <OperationProgress
              label={t("backupImports.progress")}
              value={bytes ?? 0}
              total={!publishing && bytes !== null ? file?.size : undefined}
              detail={
                file && bytes !== null && !publishing
                  ? t("fileUploads.transferred", {
                      uploaded: formatBytes(bytes),
                      total: formatBytes(file.size),
                    })
                  : undefined
              }
            />
          </section>
        )}
        {backup && !busy && (
          <>
            <DetailsList>
              <DetailItem label={t("common.name")}>
                {backup.configuration.name}
              </DetailItem>
              <DetailItem label={t("common.ember")}>
                {backup.ember.name}
              </DetailItem>
              <DetailItem label={t("backupModes.label")}>
                {t(
                  backup.mode === BackupMode.Savedata
                    ? "backupModes.savedata"
                    : "backupModes.full",
                )}
              </DetailItem>
            </DetailsList>
            <p>
              {t(
                libraryOnly
                  ? "backupLibrary.uploadedNotice"
                  : serverID
                    ? "backupImports.uploadNotice"
                    : backup.mode === BackupMode.Savedata
                      ? "backupImports.savedataNotice"
                      : "backupImports.fullNotice",
              )}
            </p>
            {!serverID && !libraryOnly && backup.import_ember && (
              <InlineMessage tone="warning">
                {t("backupImports.importEmber")}
              </InlineMessage>
            )}
          </>
        )}
      </div>
    </Drawer>
  );
}
