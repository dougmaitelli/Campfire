import { ExistingBackupSchedules } from "../components/servers/BackupScheduleFields";
import {
  syncInitialBackupSchedule,
  type InitialBackupAttempt,
} from "../api/initialBackupSchedule";
import {
  BackupMode,
  BackupStorage,
  ScheduleAction,
  RestartPolicy,
  VariableType,
} from "../contracts/domains";
import { ResourceLimits } from "../config/policies";
import i18n from "../i18n";
import { BackupRetentionFields } from "../components/servers/BackupRetentionFields";
import { useTranslation, Trans } from "react-i18next";
import { ResourceLink } from "../components/navigation/ResourceLink";
import { useResourceLinks } from "../routing/useResourceLinks";
import { Fieldset } from "../components/forms/Fieldset";
import { FormField } from "../components/forms/FormField";
import { EditableList } from "../components/forms/EditableList";
import { ServerVariableField } from "../components/servers/ServerVariableField";
import "./server-drawer.css";
import { EditableCombobox } from "../components/forms/EditableCombobox";
import { DataAmountField } from "../components/forms/DataAmountField";
import { CpuField } from "../components/forms/CpuField";
import { TextInput } from "../components/forms/TextInput";
import { RecurringTimingFields } from "../components/schedules/ScheduleTimingFields";
import { useScheduleTiming } from "../hooks/useScheduleTiming";
import { CheckboxField } from "../components/forms/CheckboxField";
import { ToggleSwitch } from "../components/forms/ToggleSwitch";
import { Textarea } from "../components/forms/Textarea";
import { InlineMessage } from "../components/status/InlineMessage";
import { Button } from "../components/forms/Button";
import { Select } from "../components/forms/Select";
import { UserSelect } from "../components/forms/UserSelect";
import { formatUserLabel } from "../utils/formatUserLabel";
import { isEnabledSpark } from "../utils/sparkDestinations";
import { useEffect, useRef, useState } from "react";
import {
  applyServerEmber,
  saveServer,
  serverNeedsEmberReview,
} from "../api/servers";
import { createServerCopy, type CopyTemplate } from "../api/copies";
import { canPerformPlatform, canPerformServer } from "../permissions";
import type { Server, ServerConfiguration, ServerPort } from "../api/servers";
import type { PortAllocation, Spark } from "../api/sparks";
import type { Ember } from "../api/embers";
import { Drawer } from "../components/layout/Drawer";
import { Wizard } from "../components/wizard/Wizard";
import { primaryGamePort } from "../utils/gameAddress";
import { GameAddressReading } from "../components/servers/GameAddressReading";
import { ServerReview } from "../components/servers/ServerReview";
import {
  copyPorts,
  defaultPorts,
  blankPort,
  changePortTarget,
  parsePortTarget,
  portTargetText,
  hostAvailable,
  newAllocationBinds,
  occupiedPorts,
  portMappingError,
  serverPorts,
  type PortRow,
  defaultVariables,
} from "../utils/serverDefaults";
import {
  getBackupPolicy,
  saveBackupPolicy,
  type BackupPolicy,
} from "../api/backups";
import { ConfirmDialog } from "../components/layout/ConfirmDialog";
import { useAuthentication } from "../hooks/useAuthentication";
import {
  listUsers,
  readServerAccess,
  serverAccessOptions,
  saveAccessGrants,
  transferOwner,
  type AccessGrant,
  type ServerAccess,
  type User,
} from "../api/access";

import { AccessGrantFields } from "../components/forms/AccessGrantFields";
import { AccessGrantLabel } from "../components/forms/AccessGrantLabel";
import { publishBackupImport } from "../api/backupImports";
import type { StagedServerBackup } from "./stagedServerBackup";
import { serverAction, ServerAction } from "../api/runtime";
import { IndeterminateProgress } from "../components/status/IndeterminateProgress";
import { ServerIntegrationsStep } from "../components/servers/ServerIntegrationsStep";
import { useServerIntegrations } from "../hooks/useServerIntegrations";
import {
  serverConfigurationChanges,
  type ConfigurationChange,
} from "../utils/serverConfigurationChanges";
import { ChangeIndicator } from "../components/status/ChangeIndicator";

interface ServerDrawerProps {
  copy?: CopyTemplate | undefined;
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
  onSaved,
}: ServerDrawerProps) {
  const backup = stagedBackup?.preview;
  const { t } = useTranslation();
  const links = useResourceLinks();
  const session = useAuthentication().session;
  const admin = canPerformPlatform(session, "assignServerOwner");
  const canShare =
    !applyRevision && (!server || canPerformServer(server, "manageAccess"));
  const [access, setAccess] = useState<ServerAccess | null>(null);
  const [accessError, setAccessError] = useState<string | null>(null);
  const [accessAttempt, setAccessAttempt] = useState(0);
  const [users, setUsers] = useState<User[]>([]);
  const [ownerID, setOwnerID] = useState(session?.user_id ?? 0);
  const owner = admin
    ? users.find((user) => user.id === ownerID)
    : access?.owner;
  const [grants, setGrants] = useState<AccessGrant[]>([]);
  const [accessDirty, setAccessDirty] = useState(false);
  const [removedGrantIDs, setRemovedGrantIDs] = useState<number[]>([]);
  const serverID = server?.id;
  const canConfigureIntegrations =
    !!server &&
    !copy &&
    !applyRevision &&
    !accessOnly &&
    canPerformServer(server, "configure");
  const integrations = useServerIntegrations(server, canConfigureIntegrations);
  useEffect(() => {
    if (!canShare) return;
    const controller = new AbortController();
    void Promise.all([
      serverID
        ? readServerAccess(serverID, controller.signal)
        : serverAccessOptions(controller.signal),
      admin ? listUsers(controller.signal) : Promise.resolve([]),
    ])
      .then(([next, accounts]) => {
        if (controller.signal.aborted) return;
        setAccess(next);
        setGrants(next.grants);
        setOwnerID(next.owner?.id ?? (serverID ? 0 : (session?.user_id ?? 0)));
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
  }, [canShare, admin, serverID, session?.user_id, accessAttempt]);
  const [value, setValue] = useState<
    Omit<ServerConfiguration, "ports"> & { ports: PortRow[] }
  >(() => {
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
    const ember = embers[0];
    return {
      name: ember?.name.slice(0, ResourceLimits.NameLength) ?? "",
      description: "",
      game_address: "",
      spark_id: spark?.id ?? "",
      ember_id: ember?.id ?? "",
      image: Object.values(ember?.images ?? {})[0] ?? "",
      startup_command:
        Object.keys(ember?.startup_commands ?? {}).length === 1
          ? (Object.keys(ember?.startup_commands ?? {})[0] ?? "")
          : "",
      variables: defaultVariables(ember),
      cpu_limit: 1,
      memory_mb: 1024,
      disk_mb: 10240,
      game_integration: false,
      ports: defaultPorts(spark, ember, servers),
    };
  });
  const [operation, setOperation] = useState<"save" | "cancel" | null>(null);
  const busy = operation !== null;
  const importedBackupName = useRef<string | null>(null);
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
  const backupTiming = useScheduleTiming(undefined, createSchedule && !server);
  const [scheduleSaved, setScheduleSaved] = useState(false);
  const scheduleAttempt = useRef<InitialBackupAttempt>({});
  const [policyError, setPolicyError] = useState<string | null>(null);
  const [s3Available, setS3Available] = useState(s3Configured);
  const [policyDirty, setPolicyDirty] = useState(false);
  const [confirmPolicy, setConfirmPolicy] = useState(false);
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
        if (!controller.signal.aborted)
          setPolicyError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serverDrawer.unableToLoadBackupPolicy"),
          );
      });
    return () => controller.abort();
  }, [serverID, applyRevision, accessOnly]);
  const submitting = useRef(false);
  const [createdServer, setCreatedServer] = useState<Server | null>(null);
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
  const gameAddressDefault =
    spark?.game_address ??
    (value.spark_id === server?.spark_id ? server.game_address_default : "");
  const mappings = serverPorts(value.ports);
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
  const gameAddressPort = ember
    ? primaryGamePort(mappings, ember.required_ports)
    : (server?.game_address_port ?? 0);
  const gameAddressSpark = spark?.name ?? server?.spark_name;
  const visibleVariables = (ember?.variables ?? []).filter(
    (variable) => !variable.hidden,
  );
  const changes =
    applyRevision && server
      ? serverConfigurationChanges(server, { ...value, ports: mappings })
      : undefined;
  const variablesChanged =
    Object.keys(changes?.variables ?? {}).length > 0 ||
    (applyRevision && emberManagedChanges > 0);
  const anyChanges =
    variablesChanged || Object.keys(changes?.fields ?? {}).length > 0;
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
  function changePort(index: number, changes: Partial<PortRow>) {
    setValue({
      ...value,
      ports: value.ports.map((port, i) =>
        i === index ? { ...port, ...changes } : port,
      ),
    });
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
  const primary = declared.find((p) => p.primary);
  const mapped = mappings.filter((p) => p.host_port && p.container_port);
  const primaryMapped =
    primary &&
    mapped.some(
      (p) =>
        p.container_port === primary.container &&
        p.protocol === primary.protocol,
    );
  const useFirstMapping =
    mapped.length > 0 && (ember?.schema === 1 || !primaryMapped);
  const effectivePort = useFirstMapping
    ? mapped[0]?.container_port
    : (primary?.container ?? declared[0]?.container);
  const portSource = useFirstMapping
    ? primary && !primaryMapped
      ? t("serverDrawer.unmappedPrimarySource", {
          primary: `${primary.container}/${primary.protocol}`,
        })
      : t("serverDrawer.mappedPortSource")
    : t(
        primary
          ? "serverDrawer.primaryPortSource"
          : "serverDrawer.declaredPortSource",
      );
  function changeBackupPolicy(next: BackupPolicy) {
    setBackupPolicy(next);
    setPolicyDirty(true);
  }

  const backupTimingReady =
    !!server || !createSchedule || scheduleSaved || backupTiming.valid;
  function finish() {
    return stagedBackup ? stagedBackup.submit(save) : save();
  }
  async function save() {
    if (submitting.current) return;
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
      // Send only writable configuration fields, never status or display metadata.
      const input: ServerConfiguration = {
        name: value.name,
        description: value.description,
        game_address: value.game_address ?? "",
        spark_id: value.spark_id,
        ember_id: createdServer?.ember_id ?? value.ember_id,
        image: value.image,
        startup_command: value.startup_command ?? "",
        startup_override: value.startup_override ?? "",
        restart_policy: value.restart_policy ?? RestartPolicy.UnlessStopped,
        game_integration: value.game_integration ?? false,
        variables: value.variables,
        cpu_limit: value.cpu_limit,
        memory_mb: value.memory_mb,
        disk_mb: value.disk_mb,
        ports: mappings,
      };
      const saved = copy
        ? (createdServer ??
          (await createServerCopy(
            copy.server.id,
            input,
            copyFiles,
            policyDirty ? backupPolicy : null,
            admin ? ownerID : undefined,
          )))
        : accessOnly && server
          ? server
          : applyRevision && server
            ? await applyServerEmber(
                server.id,
                server.ember_id,
                input,
                ember?.revision,
              )
            : await saveServer(
                input,
                server?.id ?? createdServer?.id,
                createdServer ? undefined : backup?.token,
                value.ports.flatMap((port, index) =>
                  port.allocateOnCreate ? [index] : [],
                ),
              );
      if (!server) {
        setCreatedServer(saved);
        if (pendingPorts.length) {
          // The provisioning snapshot predates this create. Keep the confirmed
          // bindings selectable if backup or access setup needs a retry.
          const confirmed = saved.ports.filter(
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
          setValue((current) => ({ ...current, ports: saved.ports }));
        }
      }
      if (!server && !scheduleSaved) {
        try {
          await syncInitialBackupSchedule(
            scheduleAttempt.current,
            createSchedule
              ? {
                  server_id: saved.id,
                  name: t("backupAutomation.name"),
                  action: ScheduleAction.Backup,
                  backup_mode: BackupMode.Full,
                  ...backupTiming.input,
                  command: "",
                  enabled: true,
                  only_when_running: false,
                }
              : null,
          );
          setScheduleSaved(createSchedule);
        } catch (cause) {
          onSaved(saved);
          throw new Error(
            t("backupAutomation.saveFailed", {
              cause: cause instanceof Error ? cause.message : "",
            }),
            { cause },
          );
        }
      }
      if (!copy && policyDirty && backupPolicy) {
        try {
          await saveBackupPolicy(saved.id, backupPolicy);
        } catch (cause) {
          onSaved(saved);
          throw new Error(
            i18n.t(
              "serverDrawer.serverSavedButBackupSettingsFailedRetrySavingToApply",
              {
                causeInstanceofError:
                  cause instanceof Error ? cause.message : "",
              },
            ),
            { cause },
          );
        }
      }
      if (integrations.dirty) {
        try {
          await integrations.save();
        } catch (cause) {
          onSaved(saved);
          throw new Error(
            t("serverIntegrations.saveFailed", {
              error:
                cause instanceof Error
                  ? cause.message
                  : t("integrations.failed"),
            }),
            { cause },
          );
        }
      }
      if (accessDirty) {
        try {
          await saveAccessGrants(
            `/api/v1/servers/${encodeURIComponent(saved.id)}/access`,
            grants.filter((grant) => grant.user_id !== ownerID),
            removedGrantIDs,
          );
          if (!copy && admin && ownerID && ownerID !== access?.owner?.id)
            await transferOwner(saved.id, ownerID);
          setAccessDirty(false);
        } catch (cause) {
          onSaved(saved);
          throw new Error(
            i18n.t(
              "serverDrawer.serverSavedButAccessChangesCouldNotBeFullySaved",
              {
                causeInstanceofError:
                  cause instanceof Error ? cause.message : "",
              },
            ),
            { cause },
          );
        }
      }
      if (backup) {
        importedBackupName.current ??= await publishBackupImport(
          saved.id,
          backup.token,
        );
        await serverAction(saved.id, {
          action: ServerAction.Restore,
          backup: importedBackupName.current,
        });
      }
      onSaved(saved);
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
      className="server-wizard"
      allowAllSteps={server !== null}
      busy={busy}
      error={error}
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
          changed: (
            [
              "name",
              "description",
              "game_address",
              "image",
              "startup_command",
              "startup_override",
              "game_integration",
              "restart_policy",
            ] as const
          ).some((key) => !!changes?.fields[key]),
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
            <>
              {applyRevision && (
                <InlineMessage tone="info">
                  {t("emberUpdate.applyOnRestart")}
                </InlineMessage>
              )}
              {runtimeRestricted && (
                <p className="field-help">
                  {t(
                    "serverDrawer.youCanEditTheNameAndDescriptionDuringAnOperation",
                  )}
                </p>
              )}
              <FormField
                label={t("common.ember")}
                description={
                  applyRevision && (
                    <>
                      <Trans
                        i18nKey="serverDrawer.theLatestDefinitionForWillBeAppliedReviewVariablesImages"
                        t={t}
                        components={{
                          resourceLink: (
                            <ResourceLink
                              href={
                                server
                                  ? links.ember(server.ember_id)
                                  : undefined
                              }
                            >
                              {server?.ember_name}
                            </ResourceLink>
                          ),
                        }}
                      />
                    </>
                  )
                }
              >
                <Select
                  id="server-ember"
                  required
                  disabled={
                    server !== null ||
                    backup !== undefined ||
                    copy !== undefined
                  }
                  value={value.ember_id}
                  onValueChange={(selectedValue) => {
                    const selected = embers.find(
                      (item) => item.id === selectedValue,
                    );
                    setValue({
                      ...value,
                      name:
                        !server &&
                        (!value.name.trim() ||
                          value.name ===
                            ember?.name.slice(0, ResourceLimits.NameLength))
                          ? (selected?.name.slice(
                              0,
                              ResourceLimits.NameLength,
                            ) ?? "")
                          : value.name,
                      ember_id: selectedValue,
                      startup_override: undefined,
                      startup_command:
                        Object.keys(selected?.startup_commands ?? {}).length ===
                        1
                          ? (Object.keys(selected?.startup_commands ?? {})[0] ??
                            "")
                          : "",
                      image: Object.values(selected?.images ?? {})[0] ?? "",
                      variables: defaultVariables(selected),
                      ports: defaultPorts(spark, selected, servers),
                    });
                  }}
                >
                  {embers.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name} · {item.id.slice(-6)}
                    </option>
                  ))}
                </Select>
              </FormField>
              <FormField
                label={t("serverDrawer.serverName")}
                change={changes?.fields.name}
              >
                <TextInput
                  id="server-name"
                  required
                  maxLength={ResourceLimits.NameLength}
                  value={value.name}
                  onChange={(event) =>
                    setValue({ ...value, name: event.target.value })
                  }
                  placeholder={t("serverDrawer.fridayMinecraft")}
                />
              </FormField>
              <FormField
                label={t("serverDrawer.descriptionOptional")}
                change={changes?.fields.description}
              >
                <Textarea
                  id="server-description"
                  placeholder={t("common.descriptionPlaceholder")}
                  maxLength={ResourceLimits.DescriptionLength}
                  value={value.description}
                  onChange={(event) =>
                    setValue({ ...value, description: event.target.value })
                  }
                />
              </FormField>
              <FormField
                label={t("serverDrawer.publicGameAddress")}
                change={changes?.fields.game_address}
                description={t("serverDrawer.publicGameAddressHelp")}
              >
                <TextInput
                  value={value.game_address ?? ""}
                  maxLength={ResourceLimits.GameAddressLength}
                  onChange={(event) =>
                    setValue({ ...value, game_address: event.target.value })
                  }
                />
              </FormField>
              <div className="field-help">
                <strong>{t("serverDrawer.resolvedGameAddress")}</strong>
                <GameAddressReading
                  override={value.game_address}
                  host={gameAddressDefault}
                  port={gameAddressPort}
                  spark={gameAddressSpark}
                />
              </div>
              <FormField
                label={t("serverDrawer.gameIntegration")}
                change={changes?.fields.game_integration}
              >
                <ToggleSwitch
                  aria-label={t("serverDrawer.gameIntegration")}
                  checked={value.game_integration ?? false}
                  disabled={runtimeRestricted}
                  onChange={(event) =>
                    setValue({
                      ...value,
                      game_integration: event.target.checked,
                    })
                  }
                />
              </FormField>
              <p className="field-help">
                {t("serverDrawer.gameIntegrationHelp")}
              </p>
              <FormField label={t("common.spark")}>
                <Select
                  id="server-spark"
                  required
                  disabled={server !== null || createdServer !== null}
                  value={value.spark_id}
                  onValueChange={(selectedValue) => {
                    const selected = sparks.find(
                      (item) => item.id === selectedValue,
                    );
                    setValue({
                      ...value,
                      spark_id: selectedValue,
                      ports: copy
                        ? copyPorts(selected, copy.server.ports, servers)
                        : defaultPorts(selected, ember, servers),
                    });
                  }}
                >
                  {copy && (
                    <option value="" disabled>
                      {t("serverCopy.chooseSpark")}
                    </option>
                  )}
                  {sparkChoices.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.name}
                      {item.disabled ? " (disabled)" : ""}
                      {copy && !item.connected
                        ? ` (${t("sparkConnectionState.disconnected")})`
                        : ""}
                    </option>
                  ))}
                </Select>
              </FormField>
              {copy && canPerformServer(copy.server, "copyFiles", session) && (
                <div>
                  <CheckboxField
                    aria-describedby="copy-files-help"
                    checked={copyFiles}
                    disabled={createdServer !== null}
                    onChange={(event) => setCopyFiles(event.target.checked)}
                  >
                    {t("serverCopy.copyFiles")}
                  </CheckboxField>
                  <p className="field-help" id="copy-files-help">
                    {t("serverCopy.liveBackup")}
                  </p>
                </div>
              )}
              <FormField
                label={t("serverDrawer.image")}
                change={changes?.fields.image}
              >
                <Select
                  id="server-image"
                  disabled={runtimeRestricted}
                  required
                  value={value.image}
                  onValueChange={(selectedValue) =>
                    setValue({ ...value, image: selectedValue })
                  }
                >
                  {Object.entries(ember?.images ?? {}).map(([label, image]) => (
                    <option key={label} value={image}>
                      {label}
                    </option>
                  ))}
                </Select>
              </FormField>
              {Object.keys(ember?.startup_commands ?? {}).length > 0 && (
                <FormField
                  label={t("serverDrawer.startupCommand")}
                  change={changes?.fields.startup_command}
                  description={t(
                    "serverDrawer.chooseTheStartupOptionThisServerWillUseChangesApply",
                  )}
                >
                  <Select
                    id="server-startup-command"
                    required
                    disabled={
                      runtimeRestricted ||
                      (serverNeedsEmberReview(server) && !applyRevision)
                    }
                    value={value.startup_command ?? ""}
                    onValueChange={(selectedValue) =>
                      setValue({
                        ...value,
                        startup_command: selectedValue,
                        startup_override: undefined,
                      })
                    }
                  >
                    <option value="">
                      {t("serverDrawer.selectAStartupCommand")}
                    </option>
                    {server &&
                      !applyRevision &&
                      value.startup_command &&
                      !ember?.startup_commands?.[value.startup_command] && (
                        <option value={value.startup_command}>
                          {value.startup_command}{" "}
                          {t("serverDrawer.appliedRevision")}
                        </option>
                      )}
                    {Object.keys(ember?.startup_commands ?? {})
                      .sort()
                      .map((name) => (
                        <option key={name} value={name}>
                          {name}
                        </option>
                      ))}
                  </Select>
                </FormField>
              )}
              <FormField
                label={t("serverDrawer.customStartupCommand")}
                change={changes?.fields.startup_override}
                labelAction={{
                  label: t("serverDrawer.resetStartupCommand"),
                  disabled:
                    runtimeRestricted ||
                    (serverNeedsEmberReview(server) && !applyRevision),
                  onClick: () =>
                    setValue({ ...value, startup_override: undefined }),
                }}
                description={t("serverDrawer.customStartupCommandHelp")}
              >
                <Textarea
                  id="server-startup-override"
                  rows={4}
                  maxLength={16384}
                  disabled={
                    runtimeRestricted ||
                    (serverNeedsEmberReview(server) && !applyRevision)
                  }
                  value={
                    value.startup_override ??
                    ember?.startup_commands?.[value.startup_command ?? ""] ??
                    ember?.startup ??
                    ""
                  }
                  onChange={(event) =>
                    setValue({ ...value, startup_override: event.target.value })
                  }
                />
              </FormField>
              <FormField
                label={t("restartPolicy.label")}
                description={t(
                  defaultRestartOnly
                    ? "restartPolicy.unsupported"
                    : "restartPolicy.help",
                )}
                change={changes?.fields.restart_policy}
              >
                <Select<RestartPolicy>
                  id="server-restart-policy"
                  disabled={runtimeRestricted}
                  value={value.restart_policy ?? RestartPolicy.UnlessStopped}
                  onValueChange={(restart_policy) =>
                    setValue({ ...value, restart_policy })
                  }
                >
                  {Object.values(RestartPolicy).map((policy) => (
                    <option
                      key={policy}
                      value={policy}
                      disabled={
                        defaultRestartOnly &&
                        policy !== RestartPolicy.UnlessStopped
                      }
                    >
                      {t(`restartPolicy.${policy}`)}
                    </option>
                  ))}
                </Select>
              </FormField>
            </>
          ),
        },
        ...(visibleVariables.length > 0 ||
        (applyRevision && emberManagedChanges > 0)
          ? [
              {
                id: "variables",
                title: t("serverDrawer.variables"),
                changed: variablesChanged,
                content: (
                  <div className="server-variable-fields">
                    {applyRevision && emberManagedChanges > 0 && (
                      <InlineMessage tone="info">
                        {t("emberUpdate.managedChanges", {
                          count: emberManagedChanges,
                        })}
                      </InlineMessage>
                    )}
                    {visibleVariables.map((variable) => (
                      <ServerVariableField
                        key={variable.name}
                        variable={variable}
                        change={changes?.variables[variable.name]}
                        disabled={runtimeRestricted}
                        value={
                          value.variables[variable.name] ?? variable.default
                        }
                        onChange={(next) =>
                          setValue({
                            ...value,
                            variables: {
                              ...value.variables,
                              [variable.name]: next,
                            },
                          })
                        }
                      />
                    ))}
                  </div>
                ),
              },
            ]
          : []),
        {
          id: "resources",
          title: t("serverDrawer.resourcesPorts"),
          canAdvance: portIssue === null,
          changed: (
            ["cpu_limit", "memory_mb", "disk_mb", "ports"] as const
          ).some((key) => !!changes?.fields[key]),
          content: (
            <Fieldset disabled={runtimeRestricted}>
              <p className="field-help">
                <Trans
                  i18nKey="serverDrawer.reserveCapacityOnSetTheResourcesAllocatedToThisServer"
                  t={t}
                  components={{
                    sparkNameThe: (
                      <>{spark?.name ?? t("serverDrawer.theSelectedSpark")}</>
                    ),
                  }}
                />
              </p>
              <FormField
                label={t("serverDrawer.cpuCores")}
                change={changes?.fields.cpu_limit}
              >
                <CpuField
                  id="server-cpu"
                  min={ResourceLimits.ServerMinCPU}
                  value={value.cpu_limit}
                  onValueChange={(cpu_limit) =>
                    setValue({ ...value, cpu_limit })
                  }
                />
              </FormField>
              <div className="server-form-grid">
                <div>
                  <FormField
                    label={t("common.memory")}
                    change={changes?.fields.memory_mb}
                  >
                    <DataAmountField
                      id="server-memory"
                      allowedUnits={["MiB", "GiB"]}
                      unitLabel={t("common.memoryUnit")}
                      min={ResourceLimits.MinMemoryMiB}
                      max={ResourceLimits.MaxMemoryMiB}
                      value={value.memory_mb}
                      onValueChange={(memory_mb) =>
                        setValue({ ...value, memory_mb })
                      }
                    />
                  </FormField>
                </div>
                <div>
                  <FormField
                    label={t("common.disk")}
                    change={changes?.fields.disk_mb}
                    description={t(
                      "serverDrawer.use0ForUnlimitedHardLimitsRequireDiskQuotaSupport",
                    )}
                  >
                    <DataAmountField
                      id="server-disk"
                      unitLabel={t("common.diskUnit")}
                      min={0}
                      max={ResourceLimits.MaxDiskMiB}
                      value={value.disk_mb}
                      onValueChange={(disk_mb) =>
                        setValue({ ...value, disk_mb })
                      }
                    />
                  </FormField>
                </div>
              </div>
              <h4 className="server-drawer-heading">
                {t("serverDrawer.portMappings")}
                {changes?.fields.ports && <ChangeIndicator change="changed" />}
              </h4>
              <p className="field-help">
                {t(
                  "serverDrawer.hostPortsMustBelongToTheSparkSAllocationRanges",
                )}
              </p>
              {portIssue?.field === "count" && (
                <p className="field-help">{portError}</p>
              )}
              {!declared.length && (
                <p className="field-help">
                  {t("serverDrawer.noDeclaredPorts")}
                </p>
              )}
              <p className="field-help">
                {effectivePort
                  ? t("serverDrawer.effectivePort", {
                      port: effectivePort,
                      source: portSource,
                    })
                  : t("serverDrawer.emptyPort")}
              </p>
              <EditableList
                items={value.ports}
                maxItems={ResourceLimits.MaxPorts}
                rowLabel={(index) =>
                  `${t("serverDrawer.mapping")} ${index + 1}`
                }
                removeLabel={(index) =>
                  t("serverDrawer.removeMapping", { index1: index + 1 })
                }
                addLabel={t("serverDrawer.addMapping")}
                onRemove={(index) =>
                  setValue({
                    ...value,
                    ports: value.ports.filter((_, i) => i !== index),
                  })
                }
                onAdd={() => {
                  setValue({ ...value, ports: [...value.ports, blankPort()] });
                }}
              >
                {(port, index) => {
                  const text = portTargetText(port);
                  const target = parsePortTarget(text);
                  const declaration = declared.find(
                    (p) =>
                      p.container === port.container_port &&
                      p.protocol === port.protocol,
                  );
                  const label = (p: (typeof declared)[number]) =>
                    [
                      p.description,
                      p.primary && t("serverDrawer.primaryPortSource"),
                    ]
                      .filter(Boolean)
                      .join(" · ");
                  const used = [
                    ...occupied,
                    ...value.ports.filter((_, i) => i !== index),
                  ];
                  const newBinds =
                    !server &&
                    !createdServer &&
                    !copy &&
                    spark &&
                    declaration &&
                    canPerformPlatform(session, "manageSparks")
                      ? newAllocationBinds(spark, declaration, used)
                      : [];
                  const selected = allocations.findIndex(
                    (allocation) =>
                      allocation.bind_ip === port.bind_ip &&
                      allocation.protocol === port.protocol &&
                      port.host_port >= allocation.start &&
                      port.host_port <= allocation.end,
                  );
                  return (
                    <>
                      <FormField
                        label={t("serverDrawer.containerPort")}
                        description={[
                          declaration && label(declaration),
                          text &&
                            portIssue?.index === index &&
                            portIssue.field === "target" &&
                            t(portIssue.key),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                        change={portChange(index, [
                          "container_port",
                          "protocol",
                        ])}
                      >
                        <EditableCombobox
                          id={`mapping-target-${index}`}
                          options={declared.map((p) => ({
                            value: `${p.container}/${p.protocol}`,
                            label: label(p),
                          }))}
                          menuLabel={t("serverDrawer.showPortChoices")}
                          emptyLabel={t("serverDrawer.noPortChoices")}
                          required
                          placeholder={t("serverDrawer.choosePort")}
                          value={text}
                          onValueChange={(value) =>
                            changePort(index, changePortTarget(port, value))
                          }
                        />
                      </FormField>
                      <FormField
                        label={i18n.t("serverDrawer.hostPort")}
                        description={
                          port.host_port > 0 &&
                          portIssue?.index === index &&
                          portIssue.field === "host"
                            ? t(portIssue.key)
                            : undefined
                        }
                        change={portChange(index, [
                          "bind_ip",
                          "host_port",
                          "protocol",
                        ])}
                      >
                        <Select
                          id={`mapping-allocation-${index}`}
                          required
                          disabled={!target && !port.host_port}
                          value={
                            selected >= 0
                              ? `${selected}:${port.host_port}`
                              : port.allocateOnCreate
                                ? `add:${port.bind_ip}`
                                : ""
                          }
                          onValueChange={(selectedValue) => {
                            if (selectedValue.startsWith("add:")) {
                              const bind_ip = selectedValue.slice(4);
                              if (declaration && newBinds.includes(bind_ip))
                                changePort(index, {
                                  bind_ip,
                                  host_port: declaration.container,
                                  protocol: declaration.protocol,
                                  allocateOnCreate: true,
                                });
                              return;
                            }
                            if (!selectedValue) {
                              changePort(index, {
                                host_port: 0,
                                bind_ip: "",
                                allocateOnCreate: false,
                              });
                              return;
                            }
                            const [allocationIndex, hostPort] = selectedValue
                              .split(":")
                              .map(Number);
                            if (
                              allocationIndex === undefined ||
                              hostPort === undefined
                            )
                              return;
                            const next = allocations[allocationIndex];
                            if (next)
                              changePort(index, {
                                bind_ip: next.bind_ip,
                                protocol: next.protocol,
                                host_port: hostPort,
                                allocateOnCreate: false,
                              });
                          }}
                        >
                          <option value="">
                            {t("serverDrawer.selectHostPort")}
                          </option>
                          {newBinds.map((ip) => (
                            <option key={`add:${ip}`} value={`add:${ip}`}>
                              {t("serverDrawer.addPortToSpark", {
                                ip,
                                port: declaration?.container,
                                protocol: declaration?.protocol.toUpperCase(),
                              })}
                            </option>
                          ))}
                          {allocations.flatMap((entry, i) =>
                            target?.protocol &&
                            entry.protocol !== target.protocol
                              ? []
                              : Array.from(
                                  { length: entry.end - entry.start + 1 },
                                  (_, offset) => {
                                    const hostPort = entry.start + offset;
                                    return (
                                      <option
                                        key={`${i}:${hostPort}`}
                                        value={`${i}:${hostPort}`}
                                        disabled={
                                          !hostAvailable(entry, hostPort, used)
                                        }
                                      >
                                        {entry.bind_ip} · {hostPort} /{" "}
                                        {entry.protocol.toUpperCase()}
                                      </option>
                                    );
                                  },
                                ),
                          )}
                        </Select>
                      </FormField>
                    </>
                  );
                }}
              </EditableList>
            </Fieldset>
          ),
        },
        ...(!applyRevision
          ? [
              {
                id: "backups",
                canAdvance: backupTimingReady,
                title: t("common.backups"),
                content: policyError ? (
                  <InlineMessage role="alert">{policyError}</InlineMessage>
                ) : backupPolicy ? (
                  <div className="form-stack">
                    <FormField label={t("serverDrawer.backgroundS3Sync")}>
                      <ToggleSwitch
                        id="backup-storage"
                        aria-label={t("serverDrawer.backgroundS3Sync")}
                        checked={backupPolicy.storage === BackupStorage.S3}
                        disabled={
                          !s3Available &&
                          backupPolicy.storage !== BackupStorage.S3
                        }
                        onChange={(event) =>
                          changeBackupPolicy({
                            ...backupPolicy,
                            storage: event.target.checked
                              ? BackupStorage.S3
                              : BackupStorage.Local,
                          })
                        }
                      />
                    </FormField>
                    {!s3Available && (
                      <p className="field-help">
                        {t(
                          "serverDrawer.configureS3OnCampfireBeforeEnablingSync",
                        )}
                      </p>
                    )}
                    {!server ? (
                      <Fieldset disabled={scheduleSaved}>
                        <legend>{t("backupAutomation.title")}</legend>
                        <CheckboxField
                          checked={createSchedule}
                          onChange={(event) =>
                            setCreateSchedule(event.target.checked)
                          }
                        >
                          {t("backupAutomation.create")}
                        </CheckboxField>
                        {createSchedule && (
                          <>
                            <p className="field-help">
                              {t("backupAutomation.description")}
                            </p>
                            <RecurringTimingFields
                              timing={backupTiming}
                              disabled={busy || scheduleSaved}
                            />
                          </>
                        )}
                      </Fieldset>
                    ) : (
                      canPerformServer(server, "readSchedules") && (
                        <ExistingBackupSchedules serverID={server.id} />
                      )
                    )}
                    <BackupRetentionFields
                      mode={BackupMode.Full}
                      s3Enabled={backupPolicy.storage === BackupStorage.S3}
                      value={backupPolicy}
                      onChange={(limits) =>
                        changeBackupPolicy({ ...backupPolicy, ...limits })
                      }
                    />
                    {savedataAvailable && (
                      <BackupRetentionFields
                        mode={BackupMode.Savedata}
                        s3Enabled={backupPolicy.storage === BackupStorage.S3}
                        value={
                          backupPolicy.savedata ?? {
                            local_keep_last: 0,
                            local_max_age_days: 0,
                            remote_keep_last: 0,
                            remote_max_age_days: 0,
                          }
                        }
                        onChange={(limits) =>
                          changeBackupPolicy({
                            ...backupPolicy,
                            savedata: limits,
                          })
                        }
                      />
                    )}
                    <p className="field-help">
                      {t(
                        "serverDrawer.zeroDisablesALimitLocalAndS3CopiesExpireIndependently",
                      )}
                    </p>
                  </div>
                ) : (
                  <p role="status">{t("serverDrawer.loadingBackupPolicy")}</p>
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
                content: accessError ? (
                  <>
                    <InlineMessage>{accessError}</InlineMessage>
                    <Button
                      type="button"
                      onClick={() => {
                        setAccessError(null);
                        setAccessAttempt((attempt) => attempt + 1);
                      }}
                    >
                      {t("serverDrawer.retry")}
                    </Button>
                  </>
                ) : !access ? (
                  <p role="status">{t("serverDrawer.loadingAccess")}</p>
                ) : (
                  <>
                    {(admin || server) && (
                      <h4 className="server-drawer-heading">
                        {t("serverDrawer.owner")}
                      </h4>
                    )}
                    {admin ? (
                      <FormField
                        label={t("serverDrawer.owner")}
                        description={
                          server
                            ? t(
                                "serverDrawer.changingTheOwnerRemovesThePreviousOwnerSImplicitAccess",
                              )
                            : t("serverDrawer.chooseWhoWillOwnThisServer")
                        }
                      >
                        <UserSelect
                          users={users.filter(
                            (user) =>
                              !user.disabled || user.id === access.owner?.id,
                          )}
                          value={ownerID}
                          onValueChange={(selectedID) => {
                            setOwnerID(selectedID);
                            setAccessDirty(true);
                          }}
                        />
                      </FormField>
                    ) : server ? (
                      <p>
                        <ResourceLink
                          href={owner ? links.user(owner.id) : undefined}
                        >
                          {owner
                            ? formatUserLabel(owner)
                            : (session?.username ??
                              t("serverDrawer.administratorManaged"))}
                        </ResourceLink>
                      </p>
                    ) : null}
                    <h4 className="server-drawer-heading">
                      {t("serverDrawer.accessGrants")}
                    </h4>
                    <AccessGrantFields
                      users={access.subject_users.filter(
                        (user) => user.id !== ownerID,
                      )}
                      grants={grants}
                      subjectRoles={access.subject_roles}
                      accessRoles={access.roles}
                      accessRoleLabel={t("common.serverAccessRole")}
                      onChange={(next, removedID) => {
                        setGrants(next);
                        if (removedID)
                          setRemovedGrantIDs([...removedGrantIDs, removedID]);
                        setAccessDirty(true);
                      }}
                    />
                  </>
                ),
              },
            ]
          : []),
        {
          id: "review",
          title: t("common.review"),
          changed: anyChanges,
          validate: () => portError ?? integrations.validate(),
          content: (
            <>
              {applyRevision && (
                <InlineMessage tone="info">
                  {t("emberUpdate.applyOnRestart")}
                </InlineMessage>
              )}
              {applyRevision && (
                <>
                  {emberManagedChanges > 0 && (
                    <InlineMessage tone="info">
                      {t("emberUpdate.managedChanges", {
                        count: emberManagedChanges,
                      })}
                    </InlineMessage>
                  )}
                  <p>
                    <Trans
                      i18nKey="serverDrawer.startupWorkingDirectoryRuntimeUser"
                      t={t}
                      components={{
                        code: (
                          <code>
                            {ember?.startup_commands?.[
                              value.startup_command ?? ""
                            ] ?? ember?.startup}
                          </code>
                        ),
                        br: <br />,
                        emberWorkDir: <>{ember?.work_dir}</>,
                        br2: <br />,
                        emberUser: <>{ember?.user}</>,
                      }}
                    />
                  </p>
                </>
              )}
              {!accessOnly && (
                <ServerReview
                  gameAddressDefault={gameAddressDefault}
                  gameAddressPort={gameAddressPort}
                  gameAddressSpark={gameAddressSpark}
                  value={{ ...value, ports: mappings }}
                  pendingSparkPorts={pendingPorts}
                  changes={changes}
                  variableTypes={Object.fromEntries(
                    (ember?.variables ?? []).map((variable) => [
                      variable.name,
                      variable.validation?.type ?? VariableType.String,
                    ]),
                  )}
                  portDescriptions={Object.fromEntries(
                    (ember?.required_ports ?? []).map((port) => [
                      `${port.container}/${port.protocol}`,
                      port.description ?? "",
                    ]),
                  )}
                  sparkName={
                    <ResourceLink href={links.spark(value.spark_id)}>
                      {spark?.name ?? ""}
                    </ResourceLink>
                  }
                  emberName={
                    <ResourceLink href={links.ember(value.ember_id)}>
                      {ember?.name ?? ""}
                    </ResourceLink>
                  }
                  notice={
                    copy && copyFiles
                      ? t("serverCopy.reviewFiles")
                      : backup
                        ? t("backupImports.restoreNotice")
                        : applyRevision
                          ? t(
                              "serverDrawer.applyingUpdatesTheServerSEmberRevisionAndSavedConfiguration",
                            )
                          : server
                            ? t(
                                "serverDrawer.savingKeepsTheServerInItsCurrentStateIncludingWhen",
                              )
                            : undefined
                  }
                />
              )}
              {canShare && access && (
                <>
                  <h4 className="server-drawer-heading">
                    {t("serverDrawer.access")}
                  </h4>
                  <p>
                    <Trans
                      i18nKey="serverDrawer.owner2"
                      t={t}
                      components={{
                        resourceLink: (
                          <ResourceLink
                            href={owner ? links.user(owner.id) : undefined}
                          >
                            {owner
                              ? formatUserLabel(owner)
                              : (session?.username ??
                                t("serverDrawer.administratorManaged"))}
                          </ResourceLink>
                        ),
                      }}
                    />
                  </p>
                  {grants.length ? (
                    <ul>
                      {grants.map((grant) => (
                        <li
                          key={
                            grant.role_id === null
                              ? grant.username
                              : `role:${grant.role_id}`
                          }
                        >
                          <AccessGrantLabel grant={grant} />
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="field-help">
                      {t("serverDrawer.noAccessGrantsAssigned")}
                    </p>
                  )}
                </>
              )}
            </>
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
              <Button disabled={busy} onClick={() => void finish()}>
                {t("common.tryAgain")}
              </Button>
            ) : (
              actions
            )
          }
        >
          {backup && busy && (
            <div className="panel-content">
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
            <div className="panel-content">
              {error && <InlineMessage role="alert">{error}</InlineMessage>}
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
