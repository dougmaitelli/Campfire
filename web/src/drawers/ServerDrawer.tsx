import {
  useServerWizardSave,
  type ServerWizardDraft,
} from "../hooks/useServerWizardSave";
import { BackupStorage, RestartPolicy } from "../contracts/domains";
import { ResourceLimits } from "../config/policies";
import { useTranslation } from "react-i18next";
import { useScheduleTiming } from "../hooks/useScheduleTiming";
import { InlineMessage } from "../components/status/InlineMessage";
import { Button } from "../components/forms/Button";
import { isEnabledSpark } from "../utils/sparkDestinations";
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { APIError } from "../api/client";
import { isServerNotFound, serverNeedsEmberReview } from "../api/servers";
import type { CopyTemplate } from "../api/copies";
import { canPerformPlatform, canPerformServer } from "../permissions";
import type { Server, ServerConfiguration, ServerPort } from "../api/servers";
import type { PortAllocation, Spark } from "../api/sparks";
import type { Ember } from "../api/embers";
import { Drawer } from "../components/layout/Drawer";
import { Wizard } from "../components/wizard/Wizard";
import { primaryGamePort } from "../utils/gameAddress";
import {
  copyPorts,
  defaultPorts,
  newAllocationBinds,
  occupiedPorts,
  portMappingError,
  type PortRow,
  emberDefaults,
} from "../utils/serverDefaults";
import { getBackupPolicy, type BackupPolicy } from "../api/backups";
import { ConfirmDialog } from "../components/layout/ConfirmDialog";
import { useAuthentication } from "../hooks/useAuthentication";
import {
  listUsers,
  readServerAccess,
  serverAccessOptions,
  type ServerAccess,
  type User,
} from "../api/access";
import { useGrantDraft } from "../hooks/useGrantDraft";
import type { StagedServerBackup } from "./stagedServerBackup";
import { IndeterminateProgress } from "../components/status/IndeterminateProgress";
import { ServerResourcesStep } from "../components/servers/ServerResourcesStep";
import { ServerIntegrationsStep } from "../components/servers/ServerIntegrationsStep";
import { useServerIntegrations } from "../hooks/useServerIntegrations";
import {
  changedServerSteps,
  serverConfigurationChanges,
  type ConfigurationChange,
} from "../utils/serverConfigurationChanges";
import i18n from "../i18n";
import { ServerGeneralStep } from "../components/servers/ServerGeneralStep";
import { ServerVariablesStep } from "../components/servers/ServerVariablesStep";
import { ServerBackupsStep } from "../components/servers/ServerBackupsStep";
import { ServerAccessStep } from "../components/servers/ServerAccessStep";
import { ServerReviewStep } from "../components/servers/ServerReviewStep";

interface ServerDrawerProps {
  copy?:
    | (CopyTemplate & {
        signal: AbortSignal;
        canCopy: boolean;
        canCopyFiles: boolean;
        filesIssue: string | null;
      })
    | undefined;
  backup?: StagedServerBackup | undefined;
  s3Configured: boolean;
  runtimeRestricted?: boolean;
  applyRevision?: boolean;
  emberConfiguration?: ServerConfiguration | undefined;
  emberManagedChanges?: number | undefined;
  accessOnly?: boolean;
  server: Server | null;
  sparks: Spark[];
  embers: Ember[];
  servers: Server[];
  onClose: () => void;
  onAccessDenied?: (cause: APIError) => void;
  onSaved: (server: Server) => void;
}

export function ServerDrawer({
  copy,
  backup: stagedBackup,
  s3Configured,
  runtimeRestricted = false,
  applyRevision = false,
  emberConfiguration,
  emberManagedChanges = 0,
  accessOnly = false,
  server,
  sparks,
  embers,
  servers,
  onClose: closeDrawer,
  onAccessDenied,
  onSaved,
}: ServerDrawerProps) {
  const backup = stagedBackup?.preview;
  const { t } = useTranslation();
  const session = useAuthentication().session;
  const admin = canPerformPlatform(session, "assignServerOwner");
  const canShare =
    !applyRevision && (!server || canPerformServer(server, "manageAccess"));
  const [access, setAccess] = useState<
    (ServerAccess & { signal: AbortSignal }) | null
  >(null);
  const [accessError, setAccessError] = useState<string | null>(null);
  const [accessAttempt, setAccessAttempt] = useState<{
    id: string | undefined;
  }>();
  const [users, setUsers] = useState<User[]>([]);
  const [ownerID, setOwnerID] = useState(session?.user_id ?? 0);
  const owner = admin
    ? users.find((user) => user.id === ownerID)
    : access?.owner;
  const { grants, removedGrantIDs, resetGrants, changeGrants, onGrantSaved } =
    useGrantDraft();
  const [accessDirty, setAccessDirty] = useState(false);
  const serverID = server?.id;
  const accessID = serverID ?? accessAttempt?.id;
  const canConfigureIntegrations =
    !!server &&
    !copy &&
    !applyRevision &&
    !accessOnly &&
    canPerformServer(server, "configure");
  const integrations = useServerIntegrations(
    server,
    canConfigureIntegrations,
    onAccessDenied,
  );
  // A new grant must load a new access draft, never revive pending removals.
  if (!canShare && (access || accessError || accessDirty)) {
    setAccess(null);
    setAccessError(null);
    setAccessDirty(false);
    resetGrants([]);
    setUsers([]);
    setOwnerID(0);
  }
  const accessDenied = useEffectEvent((cause: APIError) =>
    onAccessDenied?.(cause),
  );
  useLayoutEffect(() => {
    if (!canShare) return;
    const controller = new AbortController();
    void Promise.all([
      accessID
        ? readServerAccess(accessID, controller.signal).catch(
            (cause: unknown) => {
              if (
                !controller.signal.aborted &&
                cause instanceof APIError &&
                (cause.status === 403 || isServerNotFound(cause))
              )
                accessDenied(cause);
              throw cause;
            },
          )
        : serverAccessOptions(controller.signal),
      admin ? listUsers(controller.signal) : Promise.resolve([]),
    ])
      .then(([next, accounts]) => {
        if (controller.signal.aborted) return;
        setAccess({ ...next, signal: controller.signal });
        resetGrants(next.grants);
        setAccessDirty(false);
        setOwnerID(next.owner?.id ?? (accessID ? 0 : (session?.user_id ?? 0)));
        setUsers(accounts);
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setAccessError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serverDrawer.unableToLoadServerAccess"),
          );
      });
    return () => controller.abort();
  }, [canShare, admin, accessID, session?.user_id, accessAttempt, resetGrants]);
  const [value, setValue] = useState<ServerWizardDraft>(() => {
    if (copy) {
      const spark =
        sparks.find(
          (item) => item.id === copy.server.spark_id && !item.disabled,
        ) ?? sparks.find((item) => !item.disabled);
      const base = Array.from(copy.server.name);
      let name = "";
      for (let number = 1; ; number++) {
        const suffix = number === 1 ? " (copy)" : ` (copy ${number})`;
        name =
          base.slice(0, ResourceLimits.NameLength - suffix.length).join("") +
          suffix;
        if (
          !servers.some(
            (item) => item.name.toLowerCase() === name.toLowerCase(),
          )
        )
          break;
      }
      return {
        ...copy.server,
        name,
        spark_id: spark?.id ?? "",
        ports: copyPorts(spark, copy.server.ports, servers),
      };
    }
    if (backup) {
      const spark = sparks.find((item) => !item.disabled);
      return {
        ...backup.configuration,
        ember_id: backup.ember.id,
        spark_id: spark?.id ?? "",
        ports: defaultPorts(spark, backup.ember, servers),
      };
    }
    if (server) {
      if (!applyRevision)
        return {
          ...server,
          startup_override:
            server.startup_override === ""
              ? undefined
              : server.startup_override,
        };
      return { ...server, ...emberConfiguration };
    }
    const spark = sparks.find((item) => !item.disabled);
    return {
      ...emberDefaults(embers[0], spark, servers),
      description: "",
      game_address: "",
      spark_id: spark?.id ?? "",
      cpu_limit: 1,
      memory_mb: 1024,
      disk_mb: 10240,
      game_integration: false,
    };
  });
  const [operation, setOperation] = useState<"save" | "cancel" | null>(null);
  const busy = operation !== null;
  const {
    save: saveWizard,
    createdServer,
    scheduleStatus,
  } = useServerWizardSave(onSaved, onAccessDenied);

  async function cancel() {
    if (stagedBackup) {
      setOperation("cancel");
      setError(null);
      try {
        await stagedBackup.release();
      } catch (cause) {
        setError(
          cause instanceof Error
            ? cause.message
            : t("backupImports.cancelFailed"),
        );
        setOperation(null);
        return;
      }
    }
    closeDrawer();
  }
  const [error, setError] = useState<string | null>(null);
  const [copyFiles, setCopyFiles] = useState(false);
  // After creation, retries only finish settings on the destination.
  const copyDenied =
    copy && !createdServer && !copy.canCopy ? t("serverCopy.copyDenied") : null;
  const copyIssue =
    copyDenied ??
    (copy && copyFiles && !createdServer ? copy.filesIssue : null);
  const [backupPolicy, setBackupPolicy] = useState<BackupPolicy | null>(() =>
    copy
      ? copy.policy
      : server
        ? null
        : {
            storage: BackupStorage.Local,
            local_keep_last: 0,
            local_max_age_days: 0,
            remote_keep_last: 0,
            remote_max_age_days: 0,
          },
  );
  const [createSchedule, setCreateSchedule] = useState(false);
  const backupTiming = useScheduleTiming(
    undefined,
    createSchedule && !server && scheduleStatus !== "conflict",
  );
  const [policyError, setPolicyError] = useState<string | null>(null);
  const [s3Available, setS3Available] = useState(s3Configured);
  const [policyDirty, setPolicyDirty] = useState(false);
  const [confirmPolicy, setConfirmPolicy] = useState(false);
  if (confirmPolicy && !policyDirty && !canShare) setConfirmPolicy(false);
  useEffect(() => {
    if (!serverID || applyRevision || accessOnly) return;
    const controller = new AbortController();
    void getBackupPolicy(serverID, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) {
          setBackupPolicy(result.policy);
          setS3Available(result.s3_available);
        }
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        if (isServerNotFound(cause)) return accessDenied(cause);
        setPolicyError(
          cause instanceof Error
            ? cause.message
            : i18n.t("serverDrawer.unableToLoadBackupPolicy"),
        );
      });
    return () => controller.abort();
  }, [serverID, applyRevision, accessOnly]);
  const submitting = useRef(false);
  const sparkChoices = sparks.filter(
    (item) => item.id === server?.spark_id || isEnabledSpark(item),
  );
  const spark = sparkChoices.find((item) => item.id === value.spark_id);
  const defaultRestartOnly =
    spark?.connected && !!spark.protocol && !spark.restart_policy_supported;
  const incompatiblePolicy =
    defaultRestartOnly &&
    value.restart_policy &&
    value.restart_policy !== RestartPolicy.UnlessStopped &&
    value.restart_policy !== server?.restart_policy;
  const ember = embers.find((item) => item.id === value.ember_id);
  const savedataAvailable = server
    ? server.savedata_available === true
    : ((backup?.ember ?? copy?.ember ?? ember)?.savedata_paths?.length ?? 0) >
      0;
  const portIssue = accessOnly
    ? null
    : portMappingError(value.ports, server?.ports);
  const portError =
    portIssue?.field === "count"
      ? t(portIssue.key, {
          limit: ResourceLimits.MaxPorts,
          excess: value.ports.length - ResourceLimits.MaxPorts,
        })
      : portIssue
        ? t("serverDrawer.mappingError", {
            index: portIssue.index + 1,
            reason: t(portIssue.key),
          })
        : null;
  const gameAddress = {
    host:
      spark?.game_address ??
      (value.spark_id === server?.spark_id ? server.game_address_default : ""),
    port: ember
      ? primaryGamePort(value.ports, ember.required_ports)
      : (server?.game_address_port ?? 0),
    spark: spark?.name ?? server?.spark_name,
  };
  const visibleVariables = (ember?.variables ?? []).filter(
    (variable) => !variable.hidden,
  );
  const changes =
    applyRevision && server
      ? serverConfigurationChanges(server, value)
      : undefined;
  const managedChanges = applyRevision ? emberManagedChanges : 0;
  const changed = changedServerSteps(changes, managedChanges);

  function portChange(
    index: number,
    keys: (keyof ServerPort)[],
  ): ConfigurationChange | undefined {
    if (!changes?.fields.ports || !server) return undefined;
    const before = server.ports[index];
    const after = value.ports[index];
    if (!before) return "added";
    return keys.some((key) => before[key] !== after?.[key])
      ? "changed"
      : undefined;
  }
  const [committedAllocations, setCommittedAllocations] = useState<
    PortAllocation[]
  >([]);
  const allocations = [
    ...(spark?.port_allocations ?? []),
    ...committedAllocations,
  ];
  const pendingPorts = value.ports.filter((port) => port.allocateOnCreate);
  const occupied = occupiedPorts(
    spark,
    servers,
    server?.id ?? createdServer?.id,
  );
  const declared = ember?.required_ports ?? [];

  function getPortOptions(port: PortRow, index: number) {
    const declaration = declared.find(
      (p) =>
        p.container === port.container_port && p.protocol === port.protocol,
    );
    const used = [...occupied, ...value.ports.filter((_, i) => i !== index)];
    const newBinds =
      !server &&
      !createdServer &&
      !copy &&
      spark &&
      declaration &&
      canPerformPlatform(session, "manageSparks")
        ? newAllocationBinds(spark, declaration, used)
        : [];
    return {
      declaration,
      used,
      newBinds,
      targetChange: portChange(index, ["container_port", "protocol"]),
      hostChange: portChange(index, ["bind_ip", "host_port", "protocol"]),
    };
  }

  function changeBackupPolicy(next: BackupPolicy) {
    setBackupPolicy(next);
    setPolicyDirty(true);
  }

  function acceptAllocatedPorts(ports: ServerPort[]) {
    // The Spark snapshot predates creation. Keep the new bindings selectable
    // if the user edits the draft after a later save step fails.
    const confirmed = ports.filter(
      (p) =>
        !allocations.some(
          (a) =>
            a.protocol === p.protocol &&
            a.bind_ip === p.bind_ip &&
            a.start <= p.host_port &&
            p.host_port <= a.end,
        ),
    );
    setCommittedAllocations((previous) => [
      ...previous,
      ...confirmed.map((p) => ({
        bind_ip: p.bind_ip,
        protocol: p.protocol,
        start: p.host_port,
        end: p.host_port,
      })),
    ]);
    setValue((current) => ({ ...current, ports }));
  }
  const backupTimingReady =
    !!server ||
    !createSchedule ||
    scheduleStatus !== "draft" ||
    backupTiming.valid;

  function finish() {
    return stagedBackup ? stagedBackup.submit(save) : save();
  }

  async function save() {
    if (submitting.current || copyIssue !== null) return;
    if (portError) {
      setError(portError);
      return;
    }
    if (!backupTimingReady) {
      setError(t("backupAutomation.validateTiming"));
      return;
    }
    const integrationError = integrations.validate();
    if (integrationError) {
      setError(integrationError);
      return;
    }
    if (canShare && accessDirty && (!access || accessError)) {
      setError(accessError ?? i18n.t("serverDrawer.waitForServerAccessToLoad"));
      return;
    }
    submitting.current = true;
    setOperation("save");
    setError(null);
    try {
      await saveWizard({
        target: copy
          ? {
              kind: "copy",
              signal: copy.signal,
              sourceID: copy.server.id,
              files: copyFiles,
              ownerID: admin ? ownerID : undefined,
            }
          : !server
            ? { kind: "create", backupToken: backup?.token }
            : accessOnly
              ? { kind: "access", server }
              : applyRevision
                ? { kind: "revision", server, revision: ember?.revision }
                : { kind: "edit", server },
        draft: value,
        onPortsAllocated: acceptAllocatedPorts,
        schedule: createSchedule ? backupTiming.input : null,
        policy: policyDirty ? backupPolicy : null,
        saveIntegrations: integrations.dirty ? integrations.save : null,
        access:
          canShare && accessDirty && access
            ? {
                // A staged import owns its submission beyond the route lifetime.
                signal: stagedBackup
                  ? undefined
                  : copy
                    ? AbortSignal.any([access.signal, copy.signal])
                    : access.signal,
                grants,
                removedGrantIDs,
                onGrantSaved,
                onReviewRequired: () => {
                  setAccess(null);
                  resetGrants([]);
                  setOwnerID(0);
                  setUsers([]);
                  setAccessError(t("accessGrantFields.reviewChanges"));
                },
                ownerID,
                changeOwner:
                  admin && ownerID !== 0 && ownerID !== access.owner?.id,
                onSaved: () => setAccessDirty(false),
              }
            : null,
      });
      if (stagedBackup) void stagedBackup.release().catch(() => undefined);
      closeDrawer();
    } catch (cause) {
      setError(
        cause instanceof Error
          ? cause.message
          : i18n.t("serverDrawer.unableToSaveServer"),
      );
    } finally {
      submitting.current = false;
      setOperation(null);
    }
  }

  return (
    <Wizard
      allowAllSteps={server !== null}
      busy={busy}
      error={copyDenied ?? error}
      finishLabel={
        copy
          ? t("serverCopy.copy")
          : accessOnly
            ? t("serverDrawer.saveAccess")
            : applyRevision
              ? t("serverDrawer.updateEmber")
              : server
                ? t("common.saveChanges")
                : t("serverDrawer.createServer")
      }
      onFinish={async () => {
        if (
          !copy &&
          (policyDirty ||
            (admin &&
              accessDirty &&
              ownerID !==
                (access?.owner?.id ?? (server ? 0 : session?.user_id))))
        )
          setConfirmPolicy(true);
        else await finish();
      }}
      steps={[
        {
          id: "basics",
          title: t("serverDrawer.general"),
          canAdvance: copyIssue === null,
          changed: changed.general,
          validate: () =>
            copy && serverNeedsEmberReview(copy.server)
              ? i18n.t("serverCopy.updateRequired")
              : applyRevision && !serverNeedsEmberReview(server)
                ? i18n.t("serverDrawer.thisServerAlreadyUsesTheCurrentEmber")
                : !value.name.trim() || !spark || !ember || !value.image
                  ? i18n.t("serverDrawer.chooseANameSparkEmberAndImage")
                  : (!server ||
                        applyRevision ||
                        !serverNeedsEmberReview(server)) &&
                      Object.keys(ember.startup_commands ?? {}).length > 0 &&
                      !ember.startup_commands?.[value.startup_command ?? ""]
                    ? i18n.t("serverDrawer.selectAnAvailableStartupCommand")
                    : incompatiblePolicy
                      ? t("restartPolicy.unsupported")
                      : null,
          content: (
            <ServerGeneralStep
              value={value}
              onChange={setValue}
              server={server}
              created={!!createdServer}
              fromBackup={backup !== undefined}
              applyRevision={applyRevision}
              runtimeRestricted={runtimeRestricted}
              spark={spark}
              sparkChoices={sparkChoices}
              servers={servers}
              ember={ember}
              embers={embers}
              changes={changes}
              defaultRestartOnly={!!defaultRestartOnly}
              copy={
                copy && {
                  source: copy.server,
                  files: copyFiles,
                  canCopyFiles: copy.canCopyFiles,
                  filesIssue: copy.filesIssue,
                  onFilesChange: setCopyFiles,
                }
              }
              gameAddress={gameAddress}
            />
          ),
        },
        ...(visibleVariables.length > 0 ||
        (applyRevision && emberManagedChanges > 0)
          ? [
              {
                id: "variables",
                title: t("serverDrawer.variables"),
                changed: changed.variables,
                content: (
                  <ServerVariablesStep
                    visibleVariables={visibleVariables}
                    managedChanges={managedChanges}
                    changes={changes?.variables}
                    runtimeRestricted={runtimeRestricted}
                    variables={value.variables}
                    onChange={(variables) => setValue({ ...value, variables })}
                  />
                ),
              },
            ]
          : []),
        {
          id: "resources",
          title: t("serverDrawer.resourcesPorts"),
          canAdvance: portIssue === null,
          changed: changed.resources,
          content: (
            <ServerResourcesStep
              value={{
                cpu_limit: value.cpu_limit,
                memory_mb: value.memory_mb,
                disk_mb: value.disk_mb,
                ports: value.ports,
              }}
              disabled={runtimeRestricted}
              sparkName={spark?.name}
              declared={declared}
              emberSchema={ember?.schema}
              allocations={allocations}
              changes={changes?.fields}
              portIssue={portIssue}
              portError={portError}
              getPortOptions={getPortOptions}
              onLimitsChange={(limits) => setValue({ ...value, ...limits })}
              onPortsChange={(ports) => setValue({ ...value, ports })}
            />
          ),
        },
        ...(!applyRevision
          ? [
              {
                id: "backups",
                canAdvance: backupTimingReady,
                title: t("common.backups"),
                content: (
                  <ServerBackupsStep
                    backupPolicy={backupPolicy}
                    policyError={policyError}
                    onChange={changeBackupPolicy}
                    s3Available={s3Available}
                    savedataAvailable={savedataAvailable}
                    server={server}
                    createdID={createdServer?.id}
                    scheduleStatus={scheduleStatus}
                    createSchedule={createSchedule}
                    onScheduleChange={setCreateSchedule}
                    backupTiming={backupTiming}
                    busy={busy}
                  />
                ),
              },
            ]
          : []),
        {
          id: "integrations",
          title: t("integrations.title"),
          validate: integrations.validate,
          content: server && (
            <ServerIntegrationsStep
              server={server}
              state={integrations}
              busy={busy}
            />
          ),
        },
        ...(canShare
          ? [
              {
                id: "access",
                title: t("serverDrawer.access"),
                validate: () =>
                  accessError ??
                  (!access
                    ? i18n.t("serverDrawer.waitForServerAccessToLoad")
                    : null),
                content: (
                  <ServerAccessStep
                    access={access}
                    accessError={accessError}
                    onRetry={() => {
                      setAccessError(null);
                      setError(null);
                      setAccessAttempt({ id: createdServer?.id });
                    }}
                    admin={admin}
                    existing={!!server}
                    users={users}
                    ownerID={ownerID}
                    onOwnerChange={(id) => {
                      setOwnerID(id);
                      setAccessDirty(true);
                    }}
                    grants={grants}
                    onGrantsChange={(next, removedID) => {
                      changeGrants(next, removedID);
                      setAccessDirty(true);
                    }}
                  />
                ),
              },
            ]
          : []),
        {
          id: "review",
          title: t("common.review"),
          changed: changed.review,
          canAdvance:
            copyIssue === null && (!accessDirty || (!!access && !accessError)),
          validate: () => copyIssue ?? portError ?? integrations.validate(),
          content: (
            <ServerReviewStep
              value={value}
              pendingPorts={pendingPorts}
              changes={changes}
              applyRevision={applyRevision}
              emberManagedChanges={emberManagedChanges}
              ember={ember}
              sparkName={spark?.name}
              accessOnly={accessOnly}
              access={canShare && access ? { owner, grants } : null}
              copyFiles={!!copy && copyFiles}
              fromBackup={!!backup}
              existing={!!server}
              gameAddress={gameAddress}
            />
          ),
        },
      ].filter(
        (step) =>
          (step.id !== "integrations" || canConfigureIntegrations) &&
          (!accessOnly || step.id === "access" || step.id === "review"),
      )}
    >
      {(content, actions) => (
        <Drawer
          title={
            copy
              ? i18n.t("serverCopy.copy")
              : accessOnly
                ? i18n.t("serverDrawer.editServerAccess")
                : applyRevision
                  ? i18n.t("serverDrawer.updateEmber")
                  : server
                    ? i18n.t("serverDrawer.editServer")
                    : i18n.t("serverDrawer.createServer")
          }
          description={
            copy
              ? i18n.t("serverCopy.description", { name: copy.server.name })
              : accessOnly
                ? i18n.t("serverDrawer.manageOwnershipAndCollaborators")
                : i18n.t("serverDrawer.chooseWhereItRunsWhatItHostsAndWhoHas")
          }
          busy={busy}
          onClose={() => void cancel()}
          footerLeft={
            <Button type="button" disabled={busy} onClick={() => void cancel()}>
              {i18n.t("common.cancel")}
            </Button>
          }
          footerRight={
            copy && createdServer ? (
              <Button
                disabled={busy || !!accessError}
                onClick={() => void finish()}
              >
                {t("common.tryAgain")}
              </Button>
            ) : (
              actions
            )
          }
        >
          {backup && busy && (
            <div className="panel-content page-inset">
              <IndeterminateProgress
                label={t(
                  operation === "cancel"
                    ? "backupImports.cancelling"
                    : "backupImports.creating",
                )}
              />
            </div>
          )}
          {copy && createdServer ? (
            <div className="panel-content page-inset">
              {error && (
                <InlineMessage role="alert">
                  {accessError ? t("accessGrantFields.reviewCopy") : error}
                </InlineMessage>
              )}
              <p role="status">
                {t("serverCopy.created", { name: createdServer.name })}
              </p>
            </div>
          ) : (
            content
          )}
          {confirmPolicy && (
            <ConfirmDialog
              title={i18n.t("serverDrawer.saveServerChanges")}
              description={
                policyDirty
                  ? i18n.t(
                      "serverDrawer.retentionRunsInTheBackgroundAndPermanentlyDeletesExpiredCopies",
                    )
                  : i18n.t(
                      "serverDrawer.changingOwnershipRemovesThePreviousOwnerSImplicitAccessTo",
                    )
              }
              confirmLabel={i18n.t("common.saveChanges")}
              busy={busy}
              error={null}
              onClose={() => setConfirmPolicy(false)}
              onConfirm={() => {
                setConfirmPolicy(false);
                void finish();
              }}
            >
              {policyDirty &&
                admin &&
                accessDirty &&
                ownerID !==
                  (access?.owner?.id ?? (server ? 0 : session?.user_id)) && (
                  <p>
                    {i18n.t(
                      "serverDrawer.changingOwnershipAlsoRemovesThePreviousOwnerSImplicitAccess",
                    )}
                  </p>
                )}
            </ConfirmDialog>
          )}
        </Drawer>
      )}
    </Wizard>
  );
}
