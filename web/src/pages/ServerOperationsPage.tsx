import { ReinstallMode, ServerAction, ServerTab } from "../contracts/domains";
import i18n from "../i18n";
import { useTranslation } from "react-i18next";
import { ResourceLink } from "../components/navigation/ResourceLink";
import { NavigationIcon } from "../components/navigation/NavigationIcon";
import { PluginPageLinks } from "../components/navigation/PluginPageLinks";
import { PluginPageRoute } from "../routing/PluginPageRoute";
import { useServerPluginPages } from "../hooks/usePluginPages";
import { useResourceLinks } from "../routing/useResourceLinks";
import { Fieldset } from "../components/forms/Fieldset";
import { RadioField } from "../components/forms/RadioField";
import { ContentState } from "../components/layout/ContentState";
import { InlineMessage } from "../components/status/InlineMessage";
import { PageHeader } from "../components/layout/PageHeader";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactElement,
} from "react";
import { APIError, API_READ_TIMEOUT_MS } from "../api/client";
import { replaceCurrentRoute } from "../routing/useCurrentPage";
import {
  getServer,
  restrictServerAccess,
  isServerNotFound,
  serverNeedsEmberReview,
  type Server,
} from "../api/servers";
import { serverAction, type ServerActionRequest } from "../api/runtime";
import { useServerRuntime } from "../hooks/useServerRuntime";
import { useServerManagement } from "../hooks/useServerManagement";
import { useMonitoring } from "../hooks/useMonitoring";
import { EditorMonitoring } from "../hooks/useEditorMonitoring";
import { useRequestError } from "../hooks/useRequestError";
import { ServerState } from "../components/servers/ServerState";
import { serverStateProps } from "../components/servers/serverStateProps";
import { ServerLifecycleControls } from "../components/servers/ServerLifecycleControls";
import {
  confirmations,
  needsConfirmation,
  type ConfirmedAction,
  type ServerControlAction,
} from "../components/servers/lifecycleConfirmations";
import { ServerInstallationCard } from "../components/servers/ServerInstallationCard";
import { ServerUpdatesPanel } from "../components/servers/ServerUpdatesPanel";
import {
  canEditServerFiles,
  lifecycleControlState,
} from "../components/servers/lifecycleControlState";
import { Button } from "../components/forms/Button";
import { ResourceTiles } from "../components/metrics/ResourceTiles";
import { GameStateReadings } from "../components/servers/GameStateReadings";
import { ServerActivity } from "../components/servers/ServerActivity";
import { ResourceGraphs } from "../components/metrics/ResourceGraphs";
import { ServerUptimeHistory } from "../components/servers/ServerUptimeHistory";
import { ServerConsole } from "../components/servers/ServerConsole";
import { ServerFileBrowser } from "../components/servers/ServerFileBrowser";
import { ServerBackups } from "../components/servers/ServerBackups";
import { ServerLogAlerts } from "../components/servers/ServerLogAlerts";
import { ConfirmDialog } from "../components/layout/ConfirmDialog";
import { ServerOperationFeedback } from "../components/servers/ServerOperationFeedback";
import { operationMessage } from "../components/servers/operationMessage";
import "./server-operations.css";
import "../components/navigation/tabs.css";
import { canPerformServer } from "../permissions";

const serverTabs = {
  [ServerTab.Console]: {
    permission: "readConsole",
    label: "serverOperationsPage.consoleTab",
  },
  [ServerTab.Files]: {
    permission: "readFiles",
    label: "serverOperationsPage.filesTab",
  },
  [ServerTab.Backups]: { permission: "readBackups", label: "common.backups" },
  [ServerTab.Activity]: { permission: "view", label: "serverActivity.title" },
} as const satisfies Record<
  ServerTab,
  { permission: Parameters<typeof canPerformServer>[1]; label: string }
>;

export function ServerOperationsPage({
  serverID,
  tab,
  filePath,
}: {
  serverID: string;
  tab: string;
  filePath?: string | undefined;
}) {
  const { t } = useTranslation();
  const [server, setServer] = useState<Server | null>(null);
  const metadataGeneration = useRef(0);
  const onServerSaved = useCallback((saved: Server) => {
    metadataGeneration.current++;
    setServer((current) =>
      current?.id === saved.id ? restrictServerAccess(saved, current) : current,
    );
  }, []);
  const links = useResourceLinks();
  const [error, setError] = useState<{
    message: string;
    supersededID?: string | undefined;
  } | null>(null);
  const [loadCause, setLoadError] = useState<Error | string | null>(null);
  const { error: loadError } = useRequestError(loadCause);
  const [loading, setLoading] = useState(true);
  const [acting, setActing] = useState(false);
  const [dismissed, dismiss] = useState<string>();
  const dismissal = { dismissed, dismiss };
  const [currentOperationID, setCurrentOperationID] = useState<string | null>(
    null,
  );
  const [requestedAction, setRequestedAction] = useState<
    ServerControlAction | ServerAction.Restore | null
  >(null);
  const [reinstallMode, setReinstallMode] = useState<ReinstallMode>(
    ReinstallMode.Keep,
  );
  const [confirmation, setConfirmation] = useState<ConfirmedAction | null>(
    null,
  );
  const confirmationDetails = confirmation && confirmations[confirmation];
  const cleanReinstall =
    confirmation === ServerAction.Reinstall &&
    reinstallMode === ReinstallMode.Clean;
  const pendingDeployment =
    server !== null &&
    (serverNeedsEmberReview(server) || server.deployment_sync_required);
  const pending = useRef(false);
  const runtime = useServerRuntime(server ? [server.id] : []);
  const monitoring = useMonitoring();
  const status = runtime.statuses[serverID];
  function onAccessDenied(cause: APIError) {
    metadataGeneration.current++;
    // Loss of view is reported as 404. Only a fresh metadata poll can
    // restore the server, never the previous editor.
    if (isServerNotFound(cause)) {
      setServer(null);
      setLoadError(cause);
      return;
    }
    setServer((current) =>
      current?.id === serverID
        ? { ...current, can_manage_access: false }
        : current,
    );
  }
  const management = useServerManagement(
    server,
    status,
    onServerSaved,
    onAccessDenied,
  );
  const monitored = monitoring.snapshot?.servers.find(
    (item) => item.id === serverID && item.spark_id === server?.spark_id,
  );
  const usage = monitored?.usage;
  const spark = monitoring.snapshot?.sparks?.find(
    (item) => item.id === server?.spark_id,
  );
  const controlsDisabled =
    acting || management.busy || spark?.disabled === true;
  const canOperate = canPerformServer(server, "operate");
  const canReinstall = canPerformServer(server, "reinstall");
  const controls = lifecycleControlState(status, controlsDisabled, {
    canOperate,
    canReinstall,
  });
  const installAttempted =
    requestedAction === ServerAction.Install ||
    status?.operation === ServerAction.Install;
  // Enum order sets both the link order and the fallback for denied or unknown tabs.
  const allowedTabs = Object.values(ServerTab).filter((id) =>
    canPerformServer(server, serverTabs[id].permission),
  );
  const pluginPages = useServerPluginPages(
    canPerformServer(server, "view") ? serverID : null,
  );
  const pluginPath = tab.startsWith("plugin:") ? tab : undefined;
  const activeTab = pluginPath
    ? undefined
    : (allowedTabs.find((id: string) => id === tab) ?? allowedTabs[0]);
  const { maintenanceRetry } = controls;
  const showInstallEmpty =
    controls.install &&
    !status?.busy &&
    !installAttempted &&
    !maintenanceRetry &&
    !pluginPath &&
    activeTab !== ServerTab.Activity &&
    activeTab !== ServerTab.Backups;
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let loaded = false;
    const requestedRoute = window.location.hash.slice(1);
    async function load() {
      const generation = metadataGeneration.current;
      try {
        const value = await getServer(
          serverID,
          AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(API_READ_TIMEOUT_MS),
          ]),
        );
        if (controller.signal.aborted) return;
        if (generation === metadataGeneration.current) {
          setServer(value);
          setLoadError(null);
          loaded = true;
        } else {
          setServer((current) =>
            current?.id === value.id
              ? restrictServerAccess(current, value)
              : current,
          );
        }
      } catch (cause) {
        if (
          !controller.signal.aborted &&
          cause instanceof APIError &&
          cause.status === 404
        ) {
          const currentRoute = window.location.hash.slice(1);
          if (
            currentRoute.split("/").slice(0, 2).join("/") ===
            requestedRoute.split("/").slice(0, 2).join("/")
          ) {
            replaceCurrentRoute("servers", currentRoute);
          }
          return;
        }
        if (!controller.signal.aborted && !loaded)
          setLoadError(
            cause instanceof Error
              ? cause
              : i18n.t("serverOperationsPage.unableToLoadServer"),
          );
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
      if (!controller.signal.aborted)
        timer = setTimeout(() => void load(), 10000);
    }
    void load();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [serverID]);
  function beginAction(action: ServerControlAction | ServerAction.Restore) {
    setActing(true);
    setRequestedAction(action);
    setCurrentOperationID(null);
    setError(null);
  }
  async function act(action: ServerControlAction) {
    if (!server || pending.current) return;
    const request: ServerActionRequest =
      action === ServerAction.Reinstall
        ? { action, mode: reinstallMode }
        : { action };
    pending.current = true;
    beginAction(action);
    if (action === ServerAction.Install) {
      const consoleHref = links.server(server.id, ServerTab.Console);
      if (consoleHref) window.location.assign(consoleHref);
    }
    try {
      const result = await serverAction(server.id, request);
      setCurrentOperationID(result.operation_id ?? null);
      runtime.upsert(result);
      setConfirmation(null);
    } catch (cause) {
      setError({
        message:
          cause instanceof Error
            ? cause.message
            : i18n.t("serverOperationsPage.unableToRunServerAction"),
        // Only a failed attempt already visible when this retry began is superseded.
        supersededID:
          status?.operation === action &&
          operationMessage(status)?.tone === "error"
            ? status.operation_id
            : undefined,
      });
    } finally {
      pending.current = false;
      setActing(false);
    }
  }
  function requestAction(action: ServerControlAction) {
    if (!server) return;
    if (needsConfirmation(action)) {
      if (!confirmations[action].enabled(controls)) return;
      setError(null);
      setReinstallMode(ReinstallMode.Keep);
      setConfirmation(action);
    } else void act(action);
  }
  let installAction: ReactElement | undefined;
  if (controls.install && (maintenanceRetry ? canReinstall : canOperate)) {
    const disabled = maintenanceRetry
      ? !confirmations[maintenanceRetry].enabled(controls)
      : controls.blocked;
    let label = t(
      installAttempted
        ? "serverOperationsPage.retryInstallation"
        : "common.install",
    );
    if (maintenanceRetry === ServerAction.Update) {
      label = t("serverOperationsPage.retrySteamUpdate");
    } else if (maintenanceRetry === ServerAction.Reinstall) {
      label = t("serverOperationsPage.retryReinstall");
    }
    installAction = (
      <Button
        variant="primary"
        disabled={disabled}
        onClick={() => requestAction(maintenanceRetry ?? ServerAction.Install)}
      >
        <NavigationIcon name="download" />
        {label}
      </Button>
    );
  }
  function renderBuiltInTab(selected: ServerTab, server: Server): ReactElement {
    switch (selected) {
      case ServerTab.Console: {
        // Runtime status may already refer to the next container.
        const limits = monitored ?? server;
        return (
          <>
            {controls.install && !acting && !status?.busy && installAction && (
              <div className="server-install-retry page-inset">
                {installAction}
              </div>
            )}
            <ServerConsole server={server} status={status} />
            <div className="operations-resources console-panel page-inset">
              <ResourceTiles
                usage={usage}
                cpuLimit={limits.cpu_limit}
                memoryMB={limits.memory_mb}
                diskMB={limits.disk_mb}
                elapsed={monitoring.elapsed}
              />
            </div>
            <ResourceGraphs
              serverID={server.id}
              cpuLimit={limits.cpu_limit}
              memoryMB={limits.memory_mb}
            />
            <ServerUptimeHistory serverID={server.id} />
          </>
        );
      }
      case ServerTab.Files:
        return (
          <ServerFileBrowser
            key={`${server.id}:${filePath ?? ""}`}
            initialFile={filePath}
            server={server}
            canWrite={canEditServerFiles(status)}
          />
        );
      case ServerTab.Backups:
        return (
          <ServerBackups
            server={server}
            dismissal={dismissal}
            onRestoreStart={() => beginAction(ServerAction.Restore)}
            onRestoreEnd={(result, failure) => {
              setActing(false);
              if (result) runtime.upsert(result);
              if (failure) {
                // The contextual restore error owns this step, including after dismissal.
                if (result?.operation_id) dismiss(result.operation_id);
                setError({ message: failure });
              } else setCurrentOperationID(result?.operation_id ?? null);
            }}
          />
        );
      case ServerTab.Activity:
        return <ServerActivity key={server.id} server={server} />;
    }
  }

  return (
    <section className="server-operations" aria-labelledby="page-title">
      <PageHeader
        title={server?.name ?? t("common.server")}
        leading={
          <nav className="operations-breadcrumbs">
            <a href="#servers">{t("common.servers")}</a>
            <span aria-hidden="true">›</span>
            <span aria-current="page">
              {server?.name ?? t("common.server")}
            </span>
          </nav>
        }
        badge={
          server && (
            <ServerState
              {...serverStateProps("runtime-only", status, usage, monitoring)}
            />
          )
        }
        description={
          server && (
            <span className="operations-references">
              <NavigationIcon name="servers" />
              <ResourceLink href={links.spark(server.spark_id)}>
                {server.spark_name}
              </ResourceLink>
              <span aria-hidden="true">·</span>
              <ResourceLink href={links.ember(server.ember_id)}>
                {server.ember_name}
              </ResourceLink>
            </span>
          )
        }
        actions={
          server && (
            <ServerLifecycleControls
              status={status}
              disabled={controlsDisabled}
              canReinstall={canReinstall}
              canOperate={!showInstallEmpty && canOperate}
              actions={management.actions}
              onMenuOpen={management.onMenuOpen}
              onAction={requestAction}
            />
          )
        }
      />
      {server && !showInstallEmpty && (
        <GameStateReadings
          key={`${serverID}:${pluginPath ?? activeTab}`}
          allowDetails={activeTab === ServerTab.Console}
          game={monitored?.game}
          now={(monitoring.snapshot?.collected_at ?? 0) + monitoring.elapsed}
          usage={usage}
          elapsed={monitoring.elapsed}
          runtimeState={status?.state}
          busy={status?.busy}
        />
      )}
      {server && (
        <ServerUpdatesPanel
          server={server}
          status={status}
          spark={spark}
          sparkHref={links.spark(server.spark_id)}
          management={management}
          controls={controls}
          onAction={requestAction}
        />
      )}
      {server && (
        <ServerOperationFeedback
          status={status}
          currentOperationID={currentOperationID}
          onExpire={() => setCurrentOperationID(null)}
          dismissal={dismissal}
          requestedAction={requestedAction}
          requestError={confirmation ? null : (error?.message ?? null)}
          supersededID={error?.supersededID}
          dismissRequestError={() => setError(null)}
          management={management}
          restoringInDialog={acting && requestedAction === ServerAction.Restore}
        />
      )}
      <EditorMonitoring.Provider value={monitoring.snapshot}>
        {management.dialogs}
        {server && status?.crash_monitor_error && (
          <InlineMessage tone="warning">
            {status.crash_monitor_error}
          </InlineMessage>
        )}
        {server && (
          <ServerLogAlerts
            key={server.id}
            server={server}
            busy={management.busy || status?.busy === true}
            monitorError={status?.log_monitor_error}
            onOpenSettings={management.openSettings}
          />
        )}
      </EditorMonitoring.Provider>
      {loadError && !server && (
        <InlineMessage role="alert">{loadError}</InlineMessage>
      )}
      {loading && (
        <ContentState loading resource={t("serverOperationsPage.server")} />
      )}
      {server && !showInstallEmpty && monitoring.error && (
        <InlineMessage tone="info" role="status">
          {monitoring.error}
        </InlineMessage>
      )}
      {server && (!showInstallEmpty || !!pluginPages?.length) && (
        <nav
          className="tab-strip operations-tabs"
          aria-label={t("serverOperationsPage.serverOperations")}
        >
          {allowedTabs.map((id) => (
            <a
              key={id}
              href={links.server(server.id, id)}
              aria-current={activeTab === id ? "page" : undefined}
            >
              {t(serverTabs[id].label)}
            </a>
          ))}
          <PluginPageLinks
            pages={pluginPages}
            current={pluginPath}
            serverID={server.id}
          />
        </nav>
      )}
      {server &&
        (showInstallEmpty ? (
          <div className="server-install-empty page-inset">
            <ServerInstallationCard
              server={server}
              action={installAction}
              backupsHref={
                allowedTabs.includes(ServerTab.Backups)
                  ? links.server(server.id, ServerTab.Backups)
                  : undefined
              }
            />
          </div>
        ) : (
          <div className="operations-workspace">
            {pluginPath ? (
              <PluginPageRoute
                pages={pluginPages}
                path={pluginPath}
                server={server}
              />
            ) : activeTab ? (
              renderBuiltInTab(activeTab, server)
            ) : (
              <p className="field-help">
                {t(
                  "serverOperationsPage.youHaveReadOnlyAccessToThisServerConsoleFiles",
                )}
              </p>
            )}
          </div>
        ))}
      {server && confirmationDetails && (
        <ConfirmDialog
          title={t("common.resourceActionTitle", {
            action: t(confirmationDetails.label),
            name: server.name,
          })}
          description={t(confirmationDetails.description)}
          confirmLabel={
            cleanReinstall
              ? t("serverOperationsPage.deleteGameFilesAndReinstall")
              : t(confirmationDetails.label)
          }
          danger={confirmationDetails.tone === "danger" || cleanReinstall}
          warning={confirmationDetails.tone === "warning"}
          busy={acting}
          disabled={!confirmationDetails.enabled(controls)}
          error={error?.message ?? null}
          onClose={() => {
            setConfirmation(null);
            setError(null);
          }}
          onConfirm={() => {
            void act(confirmation);
          }}
        >
          {confirmation !== ServerAction.Kill && pendingDeployment && (
            <InlineMessage tone="info">
              {t("serverOperationsPage.usesDeployedConfiguration")}
            </InlineMessage>
          )}
          {confirmation === ServerAction.UpdateRuntime && (
            <>
              {!pendingDeployment && (
                <code className="runtime-update-image">{server.image}</code>
              )}
              <p>
                {t(
                  controls.running
                    ? "serverOperationsPage.updateRuntimeRunning"
                    : "serverOperationsPage.updateRuntimeStopped",
                )}
              </p>
              {controls.running && status?.restart_required && (
                <InlineMessage tone="warning">
                  {t("serverOperationsPage.updateRuntimePendingChanges")}
                </InlineMessage>
              )}
            </>
          )}
          {confirmation === ServerAction.Reinstall && (
            <Fieldset className="reinstall-options" disabled={acting}>
              <legend className="visually-hidden">
                {t("serverOperationsPage.installationMode")}
              </legend>
              <RadioField
                name="reinstall-mode"
                value="keep"
                checked={reinstallMode === ReinstallMode.Keep}
                onChange={() => setReinstallMode(ReinstallMode.Keep)}
                description={t(
                  "serverOperationsPage.keepsExistingGameFilesWorldsAndConfigurationTheInstallerMay",
                )}
              >
                {t("serverOperationsPage.reinstallKeepingFiles")}
              </RadioField>
              <RadioField
                name="reinstall-mode"
                value="clean"
                checked={reinstallMode === ReinstallMode.Clean}
                onChange={() => setReinstallMode(ReinstallMode.Clean)}
                tone="danger"
                description={t(
                  "serverOperationsPage.permanentlyDeletesAllGameFilesIncludingWorldsModsAndIn",
                )}
              >
                {t("serverOperationsPage.cleanInstall")}
              </RadioField>
            </Fieldset>
          )}
        </ConfirmDialog>
      )}
    </section>
  );
}
