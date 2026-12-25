import { ActivityFilterKind } from "../contracts/domains";
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { API_READ_TIMEOUT_MS, type APIError } from "../api/client";
import { listServerPluginActions } from "../api/plugins";
import { ServerPluginActionDialog } from "../components/servers/ServerPluginActionDialog";
import { OperationBanner } from "../components/status/OperationBanner";
import { useResourceDetails } from "./useResourceDetails";
import { serverOptions, type ServerOptions } from "../api/access";
import { getCopyTemplate, type CopyTemplate } from "../api/copies";
import type { ServerCopyMode } from "../drawers/ServerCopyFlow";
import { canPerformServer } from "../permissions";
import type { RuntimeStatus } from "../api/runtime";
import {
  deleteServer,
  getServer,
  listServers,
  restrictServerAccess,
  serverNeedsEmberReview,
  syncServerConfiguration,
  type Server,
} from "../api/servers";
import type { ActionMenuItem } from "../components/forms/ActionMenu";
import { stoppedOrReady } from "../components/servers/lifecycleControlState";
import { serverActivityURL } from "../api/serverActivity";
import { useAuthentication } from "./useAuthentication";
import { useConfirmation } from "./useConfirmation";
import {
  ServerSettingsDrawer,
  type EditorInventory,
  type EditorMode,
} from "../components/servers/ServerSettingsDrawer";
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
  onAccessDenied?: (cause: APIError) => void,
) {
  const { t } = useTranslation();
  const confirmation = useConfirmation();
  const { session } = useAuthentication();
  const canApplyRevision = canPerformServer(server, "updateEmber", session);
  const canSyncConfiguration = canPerformServer(server, "syncConfiguration");
  const canTransfer = canPerformServer(server, "transfer", session);
  const canConfigure = canPerformServer(server, "configure");
  const canEdit = canPerformServer(server, "edit");
  const [editor, setEditor] = useState<{
    server: Server;
    inventory: EditorInventory;
    mode: EditorMode;
  } | null>(null);
  const [copy, setCopy] = useState<{
    sourceID: string;
    mode: ServerCopyMode;
    controller: AbortController;
    prepared?: {
      template: CopyTemplate;
      options: ServerOptions;
      servers: Server[];
    };
  } | null>(null);
  const [transfer, setTransfer] = useState(false);
  const [loading, setLoading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);
  const serverID = server?.id;
  // Live page grants can only narrow the access established during preparation.
  const source =
    server && copy?.prepared
      ? restrictServerAccess(server, copy.prepared.template.server)
      : server;
  const canCopy = canPerformServer(source, "copy", session);
  const canCopyFiles = canPerformServer(source, "copyFiles", session);
  const sourceReady =
    status?.server_id === serverID &&
    !status?.busy &&
    !status?.runtime_recovery_pending &&
    stoppedOrReady(status);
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

  // A poll can revoke the launched editor, never switch it to another mode.
  if (
    editor &&
    (editor.server.id !== serverID ||
      !canPerformServer(server, editor.mode, session))
  ) {
    setEditor(null);
  }
  // A save may finish after revocation or after another editor opens.
  const activeEditor = useRef<typeof editor>(null);
  useLayoutEffect(() => {
    activeEditor.current = editor;
    return () => {
      activeEditor.current = null;
    };
  }, [editor]);
  const busy = loading || deleting || editor !== null || copy !== null;
  function openEditor(
    inventory: EditorInventory,
    mode: EditorMode = "configure",
  ) {
    if (!server || busy || pending.current) return;
    setError(null);
    setEditor({ server, inventory, mode });
  }
  const reviewEmber = () => openEditor("fleet", "updateEmber");

  // Keep the same lifetime from preparation through destination setup. A
  // revoked launch cannot complete later, even if access returns. After launch
  // the wizard handles lost rights without discarding a created destination.
  const launchAllowed = copy?.mode === "quick" ? canCopyFiles : canCopy;
  if (
    copy &&
    (copy.sourceID !== serverID || (!copy.prepared && !launchAllowed))
  )
    setCopy(null);
  const copyController = copy?.controller;
  useLayoutEffect(() => () => copyController?.abort(), [copyController]);

  async function prepareCopy(mode: ServerCopyMode) {
    if (
      !server ||
      busy ||
      pending.current ||
      !canCopy ||
      (mode === "quick" && (!canCopyFiles || !sourceReady))
    )
      return;
    const controller = new AbortController();
    const request = { sourceID: server.id, mode, controller };
    setCopy(request);
    setError(null);
    const signal = AbortSignal.any([
      controller.signal,
      AbortSignal.timeout(API_READ_TIMEOUT_MS),
    ]);
    try {
      const [response, options, servers] = await Promise.all([
        getCopyTemplate(server.id, signal),
        serverOptions(signal),
        listServers(signal),
      ]);
      signal.throwIfAborted();
      const fleetSource = servers.find((item) => item.id === request.sourceID);
      if (!fleetSource) throw new Error(t("serverCopy.copyDenied"));
      // Either concurrent read may have observed a revocation first.
      const template = {
        ...response,
        server: restrictServerAccess(response.server, fleetSource),
      };
      setCopy((current) =>
        current === request
          ? { ...request, prepared: { template, options, servers } }
          : current,
      );
    } catch (cause) {
      if (controller.signal.aborted) return;
      setCopy(null);
      setError(
        cause instanceof Error ? cause.message : t("serverCopy.unableToLoad"),
      );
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
    if (!server || pending.current || copy || !canSyncConfiguration) return;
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

  const actions: ActionMenuItem[] = [
    ...(server && canEdit
      ? [
          {
            label: t("serverDetailsDrawer.editServer"),
            icon: "rename",
            disabled: busy,
            onSelect: () =>
              openEditor("fleet", canConfigure ? "configure" : "manageAccess"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(canCopy
      ? [
          {
            label: t("serverCopy.copy"),
            icon: "servers",
            disabled: busy,
            onSelect: () => void prepareCopy("copy"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(canCopyFiles
      ? [
          {
            label: t("serverCopy.quickCopy"),
            icon: "servers",
            disabled: busy || !sourceReady,
            onSelect: () => void prepareCopy("quick"),
          } satisfies ActionMenuItem,
        ]
      : []),
    ...(server && canApplyRevision && serverNeedsEmberReview(server)
      ? [
          {
            label: t("serversPage.updateEmber"),
            icon: "embers",
            disabled: busy || status?.busy === true,
            onSelect: reviewEmber,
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
    reviewEmber,
    openSettings: () => openEditor("current"),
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
          <ServerSettingsDrawer
            server={editor.server}
            inventory={editor.inventory}
            liveServer={server}
            mode={editor.mode}
            restricted={status?.busy === true}
            onClose={() => {
              if (activeEditor.current === editor) setEditor(null);
            }}
            onAccessDenied={(cause) => {
              if (activeEditor.current === editor) onAccessDenied?.(cause);
            }}
            onSaved={(saved) => {
              // Access-only saves return the launch snapshot, not fresh metadata.
              if (
                activeEditor.current === editor &&
                editor.mode !== "manageAccess"
              )
                onSaved(saved);
            }}
          />
        )}
        {copy?.prepared && (
          <ServerCopyFlow
            source={server}
            mode={copy.mode}
            signal={copy.controller.signal}
            canCopy={canCopy}
            canCopyFiles={canCopyFiles}
            sourceReady={sourceReady}
            template={copy.prepared.template}
            options={copy.prepared.options}
            servers={copy.prepared.servers}
            onClose={() => {
              if (!copy.controller.signal.aborted) setCopy(null);
            }}
            onSaved={(saved) => {
              if (!copy.controller.signal.aborted && saved.id === server.id)
                onSaved(saved);
            }}
            onSubmitted={() => {
              if (copy.controller.signal.aborted) return;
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
