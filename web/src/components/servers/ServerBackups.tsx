import {
  RuntimeState,
  BackupStorage,
  ServerAction,
  BackupState as BackupStatus,
} from "../../contracts/domains";
import i18n, { formattingLocale } from "../../i18n";
import { useTranslation } from "react-i18next";
import { ActionGroup } from "../layout/ActionGroup";
import { Button, ButtonLink } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { useEffect, useRef, useState } from "react";
import {
  deleteBackup,
  listBackups,
  type Backup,
  BackupMode,
} from "../../api/backups";
import { ActionMenu, type ActionMenuItem } from "../forms/ActionMenu";
import {
  serverAction,
  serverStatus,
  type RuntimeStatus,
  type ServerActionRequest,
} from "../../api/runtime";
import type { Server } from "../../api/servers";
import { Panel } from "../layout/Panel";
import { Table } from "../table/Table";
import { BackupState } from "./BackupState";
import { WorkProgress } from "../status/WorkProgress";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { formatBytes } from "../../utils/formatBytes";
import "./backups.css";
import { ListToolbar } from "../layout/ListToolbar";
import { canPerformServer } from "../../permissions";
import { useNavigationGuard } from "../../hooks/useNavigationGuard";
import { BackupImportDrawer } from "../../drawers/BackupImportDrawer";
import { BackupName } from "./BackupName";
import { BackupMetadataActions } from "./BackupMetadataActions";
import { backupDisplayName } from "../../utils/backupDisplayName";
import { OperationBanner } from "../status/OperationBanner";
import {
  RuntimeOperationBanner,
  type OperationDismissal,
} from "./RuntimeOperationBanner";
import { formatErrorMessage } from "../../utils/errors";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { CheckboxField } from "../forms/CheckboxField";
import {
  restoreBackup,
  RestoreUnconfirmed,
  type RestorePhase,
} from "./restoreBackup";
import { useConfirmation } from "../../hooks/useConfirmation";
import { stoppedOrReady } from "./lifecycleControlState";

const restoreProgressKeys = {
  stop: "serverBackups.stoppingForRestore",
  restore: "serverBackups.restoringBackup",
  start: "serverBackups.startingAfterRestore",
} as const;

const restoreFailureKeys = {
  stop: "serverBackups.restoreStopFailed",
  restore: "serverBackups.restoreFailed",
  start: "serverBackups.restoreRestartFailed",
} as const;

export function ServerBackups({
  server,
  dismissal,
  onRestoreStart,
  onRestoreEnd,
}: {
  server: Server;
  dismissal: OperationDismissal;
  onRestoreStart: () => void;
  onRestoreEnd: (result: RuntimeStatus | null, failure?: string) => void;
}) {
  const { t } = useTranslation();
  const confirmation = useConfirmation();
  const [entries, setEntries] = useState<Backup[]>([]);
  const [runtimeError, setRuntimeError] = useState<string | null>(null);
  const canDelete = canPerformServer(server, "deleteBackups");
  const canCreate = canPerformServer(server, "createBackups");
  const canRestore = canPerformServer(server, "restoreBackups");
  const canDownload = canPerformServer(server, "downloadBackups");
  const [status, setStatus] = useState<RuntimeStatus>();
  const [error, setError] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [currentOperationID, setCurrentOperationID] = useState<string | null>(
    null,
  );
  const [importOpen, setImportOpen] = useState(false);
  const [restore, setRestore] = useState<Backup | null>(null);
  const [restartAfterRestore, setRestartAfterRestore] = useState(true);
  const [restoreError, setRestoreError] = useState<string | null>(null);
  const [restorePhase, setRestorePhase] = useState<RestorePhase | null>(null);
  const [restoreWasRunning, setRestoreWasRunning] = useState(false);
  const restoreAbort = useRef<AbortController | null>(null);
  const cancelPoll = useRef<(() => void) | null>(null);
  const creatingBackup = status?.operation === ServerAction.Backup;
  const running = status?.state === RuntimeState.Running;
  const restoreRunning = busy ? restoreWasRunning : running;
  const canOperate = canPerformServer(server, "operate");
  useNavigationGuard(true, busy, false);
  const [refresh, setRefresh] = useState(0);
  const pending = useRef(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      restoreAbort.current?.abort();
    };
  }, []);
  useEffect(() => {
    // Other refreshes must not restart polling between preflight and settlement.
    if (restoreAbort.current) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function poll() {
      try {
        const signal = AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(12000),
        ]);
        const [observed, listed] = await Promise.allSettled([
          serverStatus(server.id, signal),
          listBackups(server.id, signal),
        ]);
        if (listed.status === "rejected") throw listed.reason;
        const backups = listed.value;
        if (!controller.signal.aborted && !pending.current) {
          setStatus(
            observed.status === "fulfilled" ? observed.value : undefined,
          );
          setRuntimeError(
            observed.status === "fulfilled"
              ? null
              : i18n.t(
                  "serverBackups.sparkIsUnavailableOffHostBackupsCanStillBeDownloaded",
                ),
          );
          setLoadError(null);
          setEntries(backups.entries);
        }
      } catch (cause) {
        if (!controller.signal.aborted)
          setLoadError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serverBackups.unableToLoadBackups"),
          );
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
      if (!controller.signal.aborted)
        timer = setTimeout(() => {
          void poll();
        }, 2000);
    }
    cancelPoll.current = () => {
      controller.abort();
      if (timer !== undefined) clearTimeout(timer);
    };
    void poll();
    return cancelPoll.current;
  }, [server.id, refresh]);
  const canChange = !status?.busy && !busy && loadError === null;
  const canCreateNow = canChange && stoppedOrReady(status);
  const canRestoreNow =
    canCreateNow || (canChange && status?.state === RuntimeState.NotInstalled);
  async function remove(entry: Backup, location: BackupStorage) {
    if (
      pending.current ||
      entry.pinned ||
      !canDelete ||
      !(await confirmation.confirm({
        title: t("confirmDialog.deleteBackup"),
        description: i18n.t(
          "serverBackups.permanentlyDeleteTheCopyOfOtherCopiesAreKeptDeleting",
          {
            locationLocalLocal:
              location === BackupStorage.Local ? "local" : "S3",
            entryName: backupDisplayName(entry),
          },
        ),
        confirmLabel: t(
          location === BackupStorage.Local
            ? "serverBackups.deleteLocal"
            : "serverBackups.deleteS3",
        ),
        danger: true,
      }))
    )
      return;
    pending.current = true;
    setBusy(true);
    setError(null);
    try {
      await deleteBackup(server.id, entry.name, location);
      if (mounted.current) setRefresh((value) => value + 1);
    } catch (cause) {
      if (mounted.current)
        setError(
          cause instanceof Error
            ? cause.message
            : i18n.t("serverBackups.unableToDeleteBackup"),
        );
    } finally {
      pending.current = false;
      if (mounted.current) setBusy(false);
    }
  }
  async function submit(
    request: Extract<
      ServerActionRequest,
      { action: ServerAction.Backup | ServerAction.Restore }
    >,
  ) {
    const { action } = request;
    if (
      pending.current ||
      !(action === ServerAction.Backup ? canCreateNow : canRestoreNow) ||
      !(action === ServerAction.Backup ? canCreate : canRestore)
    )
      return;
    if (
      action === ServerAction.Backup &&
      request.backup_mode === BackupMode.Savedata &&
      !server.savedata_available
    )
      return;
    if (action === ServerAction.Restore && running && !canOperate) return;
    pending.current = true;
    setBusy(true);
    setError(null);
    setRestoreError(null);
    setCurrentOperationID(null);
    setRestoreWasRunning(running);
    const workflow: {
      phase: RestorePhase | null;
      result: RuntimeStatus | null;
    } = { phase: null, result: null };
    let failure: string | undefined;
    try {
      let next: RuntimeStatus;
      if (action === ServerAction.Restore) {
        cancelPoll.current?.();
        const controller = new AbortController();
        restoreAbort.current = controller;
        next = await restoreBackup(
          server.id,
          request.backup,
          { stop: running, restart: restartAfterRestore },
          AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(45 * 60 * 1000),
          ]),
          (observed) => {
            if (mounted.current) setStatus(observed);
            // A rejected next step does not undo an already confirmed stop or restore.
            workflow.result = observed.busy ? null : observed;
          },
          (value) => {
            if (!workflow.phase) onRestoreStart();
            workflow.phase = value;
            setRestorePhase(value);
          },
        );
      } else {
        next = await serverAction(server.id, request);
      }
      if (mounted.current) {
        setStatus(next);
        if (action === ServerAction.Restore) setRestore(null);
        else {
          setCurrentOperationID(next.operation_id ?? null);
          setRefresh((value) => value + 1);
        }
      }
    } catch (cause) {
      if (mounted.current) {
        const message =
          cause instanceof Error
            ? cause.message
            : i18n.t("serverBackups.unableToSubmitOperation");
        if (workflow.phase) {
          setRestore(null);
          failure =
            cause instanceof RestoreUnconfirmed
              ? cause.message
              : t(restoreFailureKeys[workflow.phase], {
                  message: formatErrorMessage(message),
                });
        } else if (action === ServerAction.Restore) setRestoreError(message);
        else setError(message);
      }
    } finally {
      pending.current = false;
      restoreAbort.current = null;
      if (workflow.phase) onRestoreEnd(workflow.result, failure);
      if (mounted.current) {
        setBusy(false);
        setRestorePhase(null);
        if (action === ServerAction.Restore) setRefresh((value) => value + 1);
      }
    }
  }
  return (
    <Panel
      title={t("serverBackups.backups", { serverName: server.name })}
      description={t("serverBackups.description")}
    >
      <div className="panel-content">
        {confirmation.dialog}
        {restore && (
          <ConfirmDialog
            title={t("serverBackups.restoreTitle", { serverName: server.name })}
            description={t(
              restore.mode === BackupMode.Savedata
                ? "backupModes.restoreSavedata"
                : "serverBackups.restoreFull",
            )}
            confirmLabel={
              restoreRunning && canOperate
                ? t(
                    restartAfterRestore
                      ? "serverBackups.stopRestoreRestart"
                      : "serverBackups.stopRestore",
                  )
                : t("serverBackups.restore")
            }
            danger
            busy={busy}
            disabled={!canRestoreNow || (running && !canOperate)}
            error={restoreError}
            onClose={() => setRestore(null)}
            onConfirm={() => {
              void submit({
                action: ServerAction.Restore,
                backup: restore.name,
              });
            }}
          >
            <div className="confirm-dialog-fields form-stack">
              <p className="field-help backup-restore-name">
                {t("serverBackups.restoreArchive", {
                  backupName: backupDisplayName(restore),
                })}
              </p>
              <p>
                {t(
                  restoreRunning
                    ? "serverBackups.restoreRunning"
                    : "serverBackups.restoreStopped",
                )}
              </p>
              {restoreRunning &&
                (canOperate ? (
                  <CheckboxField
                    checked={restartAfterRestore}
                    disabled={busy}
                    onChange={(event) =>
                      setRestartAfterRestore(event.target.checked)
                    }
                  >
                    {t("serverBackups.restartAfterRestore")}
                  </CheckboxField>
                ) : (
                  <InlineMessage tone="warning">
                    {t("serverBackups.restoreNeedsOperate")}
                  </InlineMessage>
                ))}
              {restorePhase !== null && (
                <OperationBanner tone="info">
                  {status?.busy && status.work_progress ? (
                    <WorkProgress
                      progress={status.work_progress}
                      operationID={status.operation_id}
                    />
                  ) : (
                    t(restoreProgressKeys[restorePhase])
                  )}
                </OperationBanner>
              )}
            </div>
          </ConfirmDialog>
        )}
        {importOpen && (
          <BackupImportDrawer
            serverID={server.id}
            onClose={() => setImportOpen(false)}
            onReady={() => {
              setImportOpen(false);
              setRefresh((value) => value + 1);
            }}
          />
        )}
        {canCreate && (
          <ListToolbar className="backup-toolbar">
            <ActionGroup>
              <Button disabled={!canChange} onClick={() => setImportOpen(true)}>
                {t("backupImports.upload")}
              </Button>
              <ActionMenu
                label={t("serverBackups.createBackup")}
                iconOnly={false}
                variant="primary"
                disabled={!canCreateNow}
                items={[
                  {
                    label: t("serverBackups.fullBackup"),
                    icon: "backups",
                    onSelect: () => {
                      void submit({
                        action: ServerAction.Backup,
                        backup_mode: BackupMode.Full,
                      });
                    },
                  },
                  ...(server.savedata_available
                    ? [
                        {
                          label: t("backupModes.savedata"),
                          icon: "folder",
                          onSelect: () => {
                            void submit({
                              action: ServerAction.Backup,
                              backup_mode: BackupMode.Savedata,
                            });
                          },
                        } satisfies ActionMenuItem,
                      ]
                    : []),
                ]}
              />
            </ActionGroup>
          </ListToolbar>
        )}
        {runtimeError && (
          <InlineMessage tone="warning">{runtimeError}</InlineMessage>
        )}
        {loadError && entries.length > 0 && (
          <InlineMessage role="alert">{loadError}</InlineMessage>
        )}
        {error && (
          <OperationBanner onDismiss={() => setError(null)}>
            {error}
          </OperationBanner>
        )}
        {creatingBackup && !status.runtime_recovery_pending && (
          <RuntimeOperationBanner
            status={status}
            currentOperationID={currentOperationID}
            successTitle={t("serverBackups.backupCreated")}
            onExpire={() => setCurrentOperationID(null)}
            dismissal={dismissal}
          />
        )}
        <Table
          className="server-backups-table table-stacked"
          empty={entries.length === 0}
          loading={loading}
          error={loadError}
          resource={t("serverBackups.backups2")}
          onRetry={() => {
            setLoading(true);
            setRefresh((value) => value + 1);
          }}
        >
          <caption className="visually-hidden">
            {t("serverBackups.serverBackups")}
          </caption>
          <thead>
            <tr>
              <th>{t("serverBackups.archive")}</th>
              <th>{t("serverBackups.created")}</th>
              <th>{t("serverBackups.size")}</th>
              <th>{t("serverBackups.storage")}</th>
              <th>{t("common.status")}</th>
              <th className="table-actions">
                <span className="visually-hidden">{t("common.actions")}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {entries.map((entry) => (
              <tr key={entry.name}>
                <td className="backup-archive">
                  <BackupName backup={entry} />
                  {entry.error && (
                    <span className="row-description" role="alert">
                      {entry.error}
                    </span>
                  )}
                </td>
                <td className="backup-created">
                  {new Date(entry.modified_at).toLocaleString(
                    formattingLocale(),
                  )}
                </td>
                <td className="backup-size">{formatBytes(entry.size)}</td>
                <td className="backup-storage">
                  {[
                    entry.local ? i18n.t("serverBackups.local") : null,
                    entry.remote ? "S3" : null,
                  ]
                    .filter(Boolean)
                    .join(" · ") || "—"}
                </td>
                <td className="backup-state">
                  <BackupState state={entry.state} />
                  {entry.state === BackupStatus.Syncing &&
                    entry.work_progress && (
                      <WorkProgress progress={entry.work_progress} />
                    )}
                </td>
                <td className="table-actions">
                  <ActionGroup>
                    {canDownload &&
                      !busy &&
                      entry.state !== BackupStatus.Deleting &&
                      (entry.remote ||
                        (entry.local && status && !status.busy)) && (
                        <ButtonLink
                          href={`/api/v1/servers/${encodeURIComponent(server.id)}/backups/${encodeURIComponent(entry.name)}`}
                          download
                          iconOnly
                          aria-label={i18n.t("serverBackups.download", {
                            entryName: backupDisplayName(entry),
                          })}
                          title={i18n.t("serverBackups.downloadBackup")}
                        >
                          <NavigationIcon name="download" />
                        </ButtonLink>
                      )}
                    {canRestore && (
                      <Button
                        iconOnly
                        aria-label={t("serverBackups.restore")}
                        title={t("serverBackups.restore")}
                        disabled={
                          !canRestoreNow ||
                          (status?.state === RuntimeState.NotInstalled &&
                            !entry.portable) ||
                          entry.state === BackupStatus.Deleting ||
                          (!entry.local && !entry.remote)
                        }
                        onClick={() => {
                          setRestoreError(null);
                          setRestartAfterRestore(true);
                          setRestore(entry);
                        }}
                      >
                        <NavigationIcon name="restore" />
                      </Button>
                    )}
                    {canDelete && entry.local && (
                      <Button
                        variant="danger"
                        iconOnly
                        aria-label={t("serverBackups.deleteLocal")}
                        title={t("serverBackups.deleteLocal")}
                        disabled={
                          busy ||
                          entry.pinned ||
                          status?.busy === true ||
                          entry.state === BackupStatus.Deleting
                        }
                        onClick={() => {
                          void remove(entry, BackupStorage.Local);
                        }}
                      >
                        <NavigationIcon name="delete" />
                      </Button>
                    )}
                    {canDelete && entry.remote && (
                      <Button
                        variant="danger"
                        disabled={
                          busy ||
                          entry.pinned ||
                          status?.busy === true ||
                          entry.state === BackupStatus.Deleting
                        }
                        onClick={() => {
                          void remove(entry, BackupStorage.S3);
                        }}
                      >
                        {i18n.t("serverBackups.deleteS3")}
                      </Button>
                    )}
                    {canCreate && (
                      <BackupMetadataActions
                        backup={entry}
                        disabled={busy || entry.state === BackupStatus.Deleting}
                        onSaved={(updated) => {
                          setEntries((current) =>
                            current.map((item) =>
                              item.name === updated.name ? updated : item,
                            ),
                          );
                          setRefresh((value) => value + 1);
                        }}
                        onError={setError}
                      />
                    )}
                  </ActionGroup>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
        <p className="page-inset">
          {t("serverBackups.backupsExcludeLinksAndSpecialFilesAndAreLimitedTo")}
        </p>
      </div>
    </Panel>
  );
}
