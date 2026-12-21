import { ActivityFilterKind } from "../contracts/domains";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { API_READ_TIMEOUT_MS } from "../api/client";
import { listServerPluginActions } from "../api/plugins";
import { ServerPluginActionDialog } from "../components/servers/ServerPluginActionDialog";
import { OperationBanner } from "../components/status/OperationBanner";
import { useResourceDetails } from "./useResourceDetails";
import { serverOptions, type ServerOptions } from "../api/access";
import { getCopyTemplate, type CopyTemplate } from "../api/copies";
import { canPerformServer } from "../permissions";
import type { RuntimeStatus } from "../api/runtime";
import {
  deleteServer,
  getServer,
  listServers,
  serverNeedsEmberReview,
  syncServerConfiguration,
  type Server,
} from "../api/servers";
import type { ActionMenuItem } from "../components/forms/ActionMenu";
import { stoppedOrReady } from "../components/servers/lifecycleControlState";
import { serverActivityURL } from "../api/serverActivity";
import { useAuthentication } from "./useAuthentication";
import { useConfirmation } from "./useConfirmation";
import { ServerDrawer } from "../drawers/ServerDrawer";
const ServerCopyFlow = lazy(() =>
  import("../drawers/ServerCopyFlow").then((module) => ({
    default: module.ServerCopyFlow,
  })),
);
const ServerTransferDrawer = lazy(() =>
  import("../drawers/ServerTransferDrawer").then((module) => ({
    default: module.ServerTransferDrawer,
  })),
);

export function useServerManagement(
  server: Server | null,
  status: RuntimeStatus | undefined,
  onSaved: (server: Server) => void,
) {
  const { t } = useTranslation();
  const confirmation = useConfirmation();
  const { session } = useAuthentication();
  const canApplyRevision = canPerformServer(server, "updateEmber", session);
  const canSyncConfiguration = canPerformServer(server, "syncConfiguration");
  const canTransfer = canPerformServer(server, "transfer", session);
  const canCopyFiles = !status?.busy && stoppedOrReady(status);
  const canConfigure = canPerformServer(server, "configure");
  const canEdit = canPerformServer(server, "edit");
  const [editor, setEditor] = useState<{
    server: Server;
    options: ServerOptions;
    servers: Server[];
    revision: boolean;
  } | null>(null);
  const [copy, setCopy] = useState<{
    template: CopyTemplate;
    options: ServerOptions;
    servers: Server[];
    mode: "copy" | "quick";
  } | null>(null);
  const [transfer, setTransfer] = useState(false);
  const [loading, setLoading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);
  const serverID = server?.id;
  const canRunPlugins = canPerformServer(server, "runPlugins", session);
  const loadPlugins = useMemo(
    () =>
      canRunPlugins && serverID
        ? (signal: AbortSignal) => listServerPluginActions(serverID, signal)
        : null,
    [canRunPlugins, serverID],
  );
  const plugins = useResourceDetails(loadPlugins);
  const [pluginRun, setPluginRun] = useState<"choose" | "queued" | null>(null);
  // With no actions there is no dialog refresh button, and for viewers
  // there may not even be a menu. Rediscover on return without polling.
  const discoverPlugins =
    plugins.data?.length === 0 && pluginRun !== "choose"
      ? plugins.refresh
      : undefined;
  useEffect(() => {
    if (!discoverPlugins) return;
    window.addEventListener("focus", discoverPlugins);
    return () => window.removeEventListener("focus", discoverPlugins);
  }, [discoverPlugins]);
  const refresh = useCallback(async () => {
    if (!serverID) return;
    onSaved(
      await getServer(serverID, AbortSignal.timeout(API_READ_TIMEOUT_MS)),
    );
  }, [serverID, onSaved]);

  async function prepare(mode: "edit" | "revision" | "copy" | "quick") {
    if (!server || pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setLoading(true);
    setError(null);
    const signal = AbortSignal.any([
      controller.signal,
      AbortSignal.timeout(API_READ_TIMEOUT_MS),
    ]);
    try {
      if (mode === "copy" || mode === "quick") {
        const [template, options, servers] = await Promise.all([
          getCopyTemplate(server.id, signal),
          serverOptions(signal),
          listServers(signal),
        ]);
        if (!controller.signal.aborted) {
          setCopy({ template, options, servers, mode });
        }
      } else {
        const [options, servers] = await Promise.all([
          canConfigure || mode === "revision"
            ? serverOptions(signal, server.id)
            : Promise.resolve({ s3_available: false, sparks: [], embers: [] }),
          listServers(signal),
        ]);
        if (!controller.signal.aborted) {
          setEditor({
            server: servers.find((item) => item.id === server.id) ?? server,
            options,
            servers,
            revision: mode === "revision",
          });
        }
      }
    } catch (cause) {
      if (!controller.signal.aborted)
        setError(
          cause instanceof Error
            ? cause.message
            : t(
                mode === "copy" || mode === "quick"
                  ? "serverCopy.unableToLoad"
                  : "serversPage.unableToLoadServerEditor",
              ),
        );
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setLoading(false);
      }
    }
  }

  async function remove() {
    if (
      !server ||
      deleting ||
      !(await confirmation.confirm({
        title: t("confirmDialog.deleteServer"),
        description: t(
          "serversPage.permanentlyDeleteItsContainerGameFilesAndBackupsAndRelease",
          { serverName: server.name },
        ),
        confirmLabel: t("common.delete"),
        danger: true,
      }))
    )
      return;
    setDeleting(true);
    setError(null);
    try {
      await deleteServer(server.id);
      window.location.hash = "servers";
    } catch (cause) {
      setError(
        cause instanceof Error
          ? cause.message
          : t("serversPage.unableToDeleteServer"),
      );
    } finally {
      setDeleting(false);
    }
  }

  async function syncConfiguration() {
    if (!server || pending.current || !canSyncConfiguration) return;
    const controller = new AbortController();
    pending.current = controller;
    setLoading(true);
    setError(null);
    try {
      await syncServerConfiguration(
        server.id,
        AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(API_READ_TIMEOUT_MS),
        ]),
      );
      if (!controller.signal.aborted) await refresh();
    } catch (cause) {
      if (!controller.signal.aborted)
        setError(
          cause instanceof Error
            ? cause.message
            : t("serversPage.unableToLoadServerEditor"),
        );
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setLoading(false);
      }
    }
  }

  const busy = loading || deleting;
  const actions: ActionMenuItem[] = [
    ...(server && canEdit
      ? [
          {
            label: t("serverDetailsDrawer.editServer"),
            icon: "rename",
            disabled: busy,
            onSelect: () => void prepare("edit"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(canPerformServer(server, "copy", session)
      ? [
          {
            label: t("serverCopy.copy"),
            icon: "servers",
            disabled: busy,
            onSelect: () => void prepare("copy"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(canPerformServer(server, "copyFiles", session)
      ? [
          {
            label: t("serverCopy.quickCopy"),
            icon: "servers",
            disabled: busy || !canCopyFiles,
            onSelect: () => void prepare("quick"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(server && canApplyRevision && serverNeedsEmberReview(server)
      ? [
          {
            label: t("serversPage.updateEmber"),
            icon: "embers",
            disabled: busy || status?.busy === true,
            onSelect: () => void prepare("revision"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(server?.deployment_sync_required && canSyncConfiguration
      ? [
          {
            label: t("emberUpdate.sync"),
            icon: "restart",
            disabled: busy || status?.busy === true,
            onSelect: () => void syncConfiguration(),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(server && canTransfer
      ? [
          {
            label: t("serversPage.transfer"),
            icon: "arrow-right",
            disabled: busy,
            onSelect: () => {
              setTransfer(true);
            },
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(plugins.data?.length || plugins.error
      ? [
          {
            label: t("plugins.runOnServer"),
            icon: "plugins",
            disabled: busy,
            onSelect: () => {
              plugins.refresh();
              setPluginRun("choose");
            },
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(canPerformServer(server, "delete")
      ? [
          {
            label: t("common.delete"),
            icon: "delete",
            tone: "danger",
            disabled: busy || status?.busy === true,
            onSelect: () => void remove(),
          } satisfies ActionMenuItem,
        ]
      : []),
  ];

  return {
    actions,
    onMenuOpen: discoverPlugins,
    busy,
    error,
    dismissError: () => setError(null),
    canApplyRevision,
    canSyncConfiguration,
    syncConfiguration: () => void syncConfiguration(),
    reviewEmber: () => void prepare("revision"),
    dialogs: server && (
      <Suspense fallback={null}>
        {confirmation.dialog}
        {canRunPlugins && pluginRun === "choose" && (
          <ServerPluginActionDialog
            server={server}
            options={plugins.data}
            loadError={plugins.error}
            refresh={plugins.refresh}
            onClose={() => setPluginRun(null)}
            onQueued={() => setPluginRun("queued")}
          />
        )}
        {canRunPlugins && pluginRun === "queued" && (
          <OperationBanner tone="success" onDismiss={() => setPluginRun(null)}>
            {t("plugins.serverQueued")}
          </OperationBanner>
        )}
        {editor && (
          <ServerDrawer
            server={editor.server}
            accessOnly={!canConfigure && !editor.revision}
            applyRevision={editor.revision}
            emberConfiguration={editor.options.ember_configuration}
            emberManagedChanges={editor.options.ember_managed_changes}
            s3Configured={editor.options.s3_available}
            runtimeRestricted={status?.busy === true}
            sparks={editor.options.sparks}
            embers={editor.options.embers}
            servers={editor.servers}
            onClose={() => setEditor(null)}
            onSaved={onSaved}
          />
        )}
        {copy && (
          <ServerCopyFlow
            source={server}
            mode={copy.mode}
            canCopyFiles={canCopyFiles}
            template={copy.template}
            options={copy.options}
            servers={copy.servers}
            onClose={() => setCopy(null)}
            onSaved={(saved) => {
              if (saved.id === server.id) onSaved(saved);
            }}
            onSubmitted={() => {
              setCopy(null);
              window.location.hash = serverActivityURL(server.id, {
                kind: ActivityFilterKind.Operations,
              });
            }}
          />
        )}
        {transfer && (
          <ServerTransferDrawer
            server={server}
            onClose={() => setTransfer(false)}
            onSubmitted={() => {
              setTransfer(false);
              window.location.hash = serverActivityURL(server.id, {
                kind: ActivityFilterKind.Operations,
              });
            }}
          />
        )}
      </Suspense>
    ),
  };
}
