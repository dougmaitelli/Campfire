import { useRef, useState } from "react";
import {
  requiresGrantReview,
  saveAccessGrants,
  transferOwner,
  type DraftGrant,
  type GrantSaved,
  type ServerAccess,
} from "../api/access";
import { isScheduleConflict, type ScheduleInput } from "../api/activity";
import { publishBackupImport } from "../api/backupImports";
import { saveBackupPolicy, type BackupPolicy } from "../api/backups";
import { APIError } from "../api/client";
import { createServerCopy } from "../api/copies";
import {
  syncInitialBackupSchedule,
  type InitialBackupAttempt,
} from "../api/initialBackupSchedule";
import { serverAction, ServerAction } from "../api/runtime";
import {
  applyServerEmber,
  isServerNotFound,
  saveServer,
  type Server,
  type ServerConfiguration,
  type ServerPort,
} from "../api/servers";
import { BackupMode, ScheduleAction } from "../contracts/domains";
import i18n from "../i18n";
import { canPerformServer } from "../permissions";
import type { PortRow } from "../utils/serverDefaults";
import { writableServerConfiguration } from "../utils/serverConfiguration";

export type ServerWizardDraft = Omit<ServerConfiguration, "ports"> & {
  ports: PortRow[];
};

type Target =
  | { kind: "create"; backupToken: string | undefined }
  | {
      kind: "copy";
      signal: AbortSignal;
      sourceID: string;
      files: boolean;
      ownerID: number | undefined;
    }
  | { kind: "edit" | "access"; server: Server }
  | { kind: "revision"; server: Server; revision: string | undefined };

interface SaveRequest {
  target: Target;
  draft: ServerWizardDraft;
  onPortsAllocated: (ports: ServerPort[]) => void;
  schedule: Pick<
    ScheduleInput,
    "cron_expression" | "time_zone" | "next_run_at"
  > | null;
  policy: BackupPolicy | null;
  saveIntegrations: (() => Promise<void>) | null;
  access: {
    signal: AbortSignal | undefined;
    grants: DraftGrant[];
    onReviewRequired: () => void;
    removedGrantIDs: number[];
    onGrantSaved: GrantSaved;
    transferTo: number | undefined;
    onSaved: (transferred?: ServerAccess) => void;
  } | null;
}

async function persistConfiguration(
  { target, draft, policy }: SaveRequest,
  created: Server | null,
) {
  if (target.kind === "access") return target.server;
  if (target.kind === "copy" && created) return created;

  const input = writableServerConfiguration(draft);
  if (created) input.ember_id = created.ember_id;
  if (target.kind === "copy")
    return createServerCopy(
      target.sourceID,
      input,
      target.files,
      policy,
      target.ownerID,
    );
  if (target.kind === "revision")
    return applyServerEmber(
      target.server.id,
      target.server.ember_id,
      input,
      target.revision,
    );
  return saveServer(
    input,
    target.kind === "edit" ? target.server.id : created?.id,
    target.kind === "create" && !created ? target.backupToken : undefined,
    draft.ports.flatMap((port, index) =>
      port.allocateOnCreate ? [index] : [],
    ),
  );
}

export function useServerWizardSave(
  onSaved: (server: Server) => void,
  onAccessDenied?: (cause: APIError) => void,
) {
  const [createdServer, setCreatedServer] = useState<Server | null>(null);
  const [scheduleStatus, setScheduleStatus] = useState<
    "draft" | "saved" | "conflict"
  >("draft");
  const scheduleAttempt = useRef<InitialBackupAttempt>({});
  const publishedBackup = useRef<string | null>(null);

  async function save(request: SaveRequest) {
    const { target, schedule, policy, saveIntegrations, access } = request;
    const copySignal = target.kind === "copy" ? target.signal : undefined;
    copySignal?.throwIfAborted();
    const existing = "server" in target;
    // Any stage can report loss of visibility. Never publish an earlier PUT
    // or keep a retryable grant draft when the server itself is hidden.
    function checkVisibility(cause: unknown) {
      if (
        access &&
        !access.signal?.aborted &&
        (requiresGrantReview(cause) || isServerNotFound(cause))
      )
        access.onReviewRequired();
      if (existing && isServerNotFound(cause)) {
        onAccessDenied?.(cause);
        throw cause;
      }
    }
    const saved = await persistConfiguration(request, createdServer).catch(
      (cause: unknown) => {
        checkVisibility(cause);
        throw cause;
      },
    );

    // Never start destination writes for a copy that has since been closed.
    copySignal?.throwIfAborted();

    // Discard stale grants now, even if another setting fails before access.
    const revoked =
      access !== null &&
      (target.kind === "edit"
        ? !canPerformServer(saved, "manageAccess")
        : !existing && saved.can_manage_access === false);
    if (revoked && !access.signal?.aborted) access.onReviewRequired();

    // The server exists even if one of its settings fails. Refresh the caller's
    // inventory, report which setting failed, and leave the wizard open to retry.
    async function saveSetting<T>(
      run: () => Promise<T>,
      message: (detail: string, cause: unknown) => string,
      fallback = "",
    ) {
      try {
        await run();
      } catch (cause) {
        checkVisibility(cause);
        onSaved(saved);
        throw new Error(
          message(cause instanceof Error ? cause.message : fallback, cause),
          { cause },
        );
      }
    }

    if (target.kind === "create" || target.kind === "copy") {
      setCreatedServer(saved);
      if (request.draft.ports.some((port) => port.allocateOnCreate))
        request.onPortsAllocated(saved.ports);
      if (scheduleStatus === "draft") {
        await saveSetting(
          () =>
            syncInitialBackupSchedule(
              scheduleAttempt.current,
              schedule && {
                server_id: saved.id,
                name: i18n.t("backupAutomation.name"),
                action: ScheduleAction.Backup,
                backup_mode: BackupMode.Full,
                ...schedule,
                command: "",
                enabled: true,
                only_when_running: false,
              },
              copySignal,
            ),
          (detail, cause) => {
            if (isScheduleConflict(cause)) {
              setScheduleStatus("conflict");
              return i18n.t("backupAutomation.changed");
            }
            return i18n.t("backupAutomation.saveFailed", { cause: detail });
          },
        );
        if (schedule) setScheduleStatus("saved");
      }
    }
    if (target.kind !== "copy" && policy)
      await saveSetting(
        () => saveBackupPolicy(saved.id, policy),
        (causeInstanceofError) =>
          i18n.t(
            "serverDrawer.serverSavedButBackupSettingsFailedRetrySavingToApply",
            { causeInstanceofError },
          ),
      );
    if (saveIntegrations)
      await saveSetting(
        saveIntegrations,
        (error) => i18n.t("serverIntegrations.saveFailed", { error }),
        i18n.t("integrations.failed"),
      );
    if (access) {
      let transferred: ServerAccess | undefined;
      try {
        if (revoked) throw new Error(i18n.t("serverDrawer.accessChanged"));
        await saveAccessGrants(
          `/api/v1/servers/${encodeURIComponent(saved.id)}/access`,
          access.grants,
          access.removedGrantIDs,
          access.signal,
          access.onGrantSaved,
        );
        access.signal?.throwIfAborted();
        if (access.transferTo !== undefined)
          transferred = await transferOwner(saved.id, access.transferTo);
      } catch (cause) {
        // A denial supersedes the PUT's permissions, not its configuration.
        checkVisibility(cause);
        const denied = cause instanceof APIError && cause.status === 403;
        if (target.kind === "access") {
          if (denied) onAccessDenied?.(cause);
        } else onSaved(denied ? { ...saved, can_manage_access: false } : saved);
        throw new Error(
          denied || revoked || access.signal?.aborted
            ? i18n.t("serverDrawer.accessChanged")
            : i18n.t(
                "serverDrawer.serverSavedButAccessChangesCouldNotBeFullySaved",
                {
                  causeInstanceofError:
                    cause instanceof Error ? cause.message : "",
                },
              ),
          { cause },
        );
      }
      access.onSaved(transferred);
    }
    if (target.kind === "create" && target.backupToken !== undefined) {
      publishedBackup.current ??= await publishBackupImport(
        saved.id,
        target.backupToken,
      );
      await serverAction(saved.id, {
        action: ServerAction.Restore,
        backup: publishedBackup.current,
      });
    }
    if (target.kind !== "access") onSaved(saved);
  }

  return { save, createdServer, scheduleStatus };
}
