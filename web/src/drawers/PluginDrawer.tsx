import { useCallback, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  configurePlugin,
  disablePlugin,
  enablePlugin,
  getPlugin,
  listPluginServers,
  removePlugin,
  type Plugin,
} from "../api/plugins";
import { APIError, API_READ_TIMEOUT_MS } from "../api/client";
import type { Server } from "../api/servers";
import { Button } from "../components/forms/Button";
import { ContentState } from "../components/layout/ContentState";
import { Drawer } from "../components/layout/Drawer";
import { DrawerDeleteButton } from "../components/layout/DrawerDeleteButton";
import { Tabs } from "../components/navigation/Tabs";
import { PluginApproval } from "../components/plugins/PluginAccess";
import {
  PluginActionDialog,
  type PluginLifecycleAction,
} from "../components/plugins/PluginActionDialog";
import { PluginActivity } from "../components/plugins/PluginActivity";
import {
  pluginFields,
  usesServerScope,
} from "../components/plugins/pluginFields";
import { PluginManualRun } from "../components/plugins/PluginManualRun";
import {
  PluginOverview,
  type PluginReview,
  type PluginUpdateControls,
} from "../components/plugins/PluginOverview";
import { PluginSettings } from "../components/plugins/PluginSettings";
import { PluginWebhooks } from "../components/plugins/PluginWebhooks";
import { InlineMessage } from "../components/status/InlineMessage";
import { useCollection } from "../hooks/useCollection";
import { useConfirmation } from "../hooks/useConfirmation";
import { useNavigationGuard } from "../hooks/useNavigationGuard";
import { usePluginAction } from "../hooks/usePluginAction";
import { PluginPackageDrawer } from "./PluginPackageDrawer";

const tabs = ["overview", "settings", "permissions", "activity"] as const;
const noSettings = ["overview", "permissions", "activity"] as const;
type Tab = (typeof tabs)[number];

// A package change can make server assignments relevant again. Distinguish
// an unused scope from a fresh server list, even when that list is empty.
const unusedScope: Server[] = [];
const skipServers = () => Promise.resolve(unusedScope);

export function PluginDrawer({
  plugin,
  updates,
  conflict,
  canReload,
  onConflict,
  onSaved,
  onRemoved,
  onClose,
}: {
  plugin: Plugin;
  updates: PluginUpdateControls;
  conflict: string | undefined;
  canReload: boolean;
  onConflict: () => Promise<void>;
  onSaved: (plugin: Plugin) => void;
  onRemoved: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const { manifest, state } = plugin;
  const scoped = usesServerScope(plugin);
  const configurable = scoped || !!manifest.auth_provider;
  const visibleTabs = configurable ? tabs : noSettings;
  const servers = useCollection(scoped ? listPluginServers : skipServers);
  const { confirm, dialog } = useConfirmation();
  const { busy, error, perform, clearError } = usePluginAction(onConflict);
  const currentServers =
    servers.canConfirmMissing &&
    (!scoped || servers.items !== unusedScope) &&
    !(busy && conflict)
      ? servers.items
      : undefined;
  const blocked = busy || !!conflict;
  const [tab, setTab] = useState<Tab>("overview");
  const [dirty, setDirty] = useState(false);
  const [draftID, setDraftID] = useState(0);
  const [review, setReview] = useState<PluginReview>();
  const [action, setAction] = useState<PluginLifecycleAction>();
  const enabled = state === "enabled";
  const manualActions =
    enabled && tab === "overview"
      ? manifest.actions?.filter(({ triggers }) => triggers.includes("manual"))
      : undefined;
  const webhooks =
    tab === "overview"
      ? manifest.actions?.filter(({ triggers }) => triggers.includes("webhook"))
      : undefined;
  const configured = !pluginFields(manifest).some(
    ({ key, type, required }) =>
      required &&
      (type === "secret"
        ? !plugin.configured_secrets?.includes(key)
        : !plugin.settings ||
          !Object.hasOwn(plugin.settings, key) ||
          !plugin.settings[key]),
  );

  const confirmDiscard = useCallback(async () => {
    const discard = await confirm({
      title: t("confirmDialog.discard"),
      confirmLabel: t("confirmDialog.discard"),
      description: t("plugins.discard"),
      danger: true,
    });
    if (discard) {
      clearError();
      setDirty(false);
      // Activity history can change the query without unmounting Settings.
      setDraftID((id) => id + 1);
    }
    return discard;
  }, [clearError, confirm, t]);
  useNavigationGuard(true, busy, dirty, confirmDiscard);
  async function leave(next?: Tab) {
    if (busy || next === tab || (dirty && !(await confirmDiscard()))) return;
    if (!next) return onClose();
    clearError();
    setTab(next);
  }

  async function reload() {
    if (dirty && !(await confirmDiscard())) return;
    await perform(async () => {
      const fresh = await getPlugin(
        manifest.id,
        AbortSignal.timeout(API_READ_TIMEOUT_MS),
      );
      // The new revision can grant access to servers created since we opened.
      const freshScope = usesServerScope(fresh);
      if (scoped && freshScope) void servers.refresh();
      if (tab === "settings" && !freshScope && !fresh.manifest.auth_provider)
        setTab("permissions");
      onSaved(fresh);
    });
  }

  async function saveSettings(settings: Record<string, string>, ids: string[]) {
    try {
      const result = await configurePlugin(plugin, settings, ids);
      setDirty(false);
      onSaved(result);
      setTab(enabled ? "overview" : "permissions");
    } catch (cause) {
      if (
        cause instanceof APIError &&
        cause.code === "plugin.scope_unavailable"
      )
        await servers.refresh();
      throw cause;
    }
  }

  async function applyAction() {
    if (action === "delete") {
      await removePlugin(plugin);
      onRemoved();
      return;
    }
    onSaved(
      await (action === "enable"
        ? enablePlugin(plugin)
        : disablePlugin(plugin)),
    );
    setAction(undefined);
    setTab("overview");
  }

  const download = typeof review === "object" ? review : undefined;
  const reviewConflict =
    conflict ??
    (download && updates.status && updates.status.digest !== download.digest
      ? t("plugins.candidateChanged")
      : undefined);
  const actionDialog = action && (
    <PluginActionDialog
      action={action}
      plugin={plugin}
      servers={currentServers ?? []}
      busy={busy}
      disabled={!!reviewConflict}
      error={reviewConflict ?? error}
      onClose={() => {
        clearError();
        setAction(undefined);
      }}
      onConfirm={() => void perform(applyAction)}
    />
  );
  if (review)
    return (
      <>
        <PluginPackageDrawer
          plugin={plugin}
          rollback={review === "rollback"}
          download={download}
          onDisable={() => setAction("disable")}
          conflict={reviewConflict}
          onConflict={onConflict}
          onClose={() => setReview(undefined)}
          onSaved={(result) => {
            setReview(undefined);
            onSaved(result);
          }}
        />
        {actionDialog}
      </>
    );

  return (
    <>
      <Drawer
        title={manifest.name}
        busy={busy}
        onClose={() => void leave()}
        footerLeft={
          <Button disabled={busy} onClick={() => void leave()}>
            {t("common.close")}
          </Button>
        }
        footerRight={
          <>
            {tab === "overview" && (
              <>
                {!enabled && (
                  <DrawerDeleteButton
                    disabled={blocked}
                    onDelete={() => setAction("delete")}
                  />
                )}
                {(enabled || state === "faulted") && (
                  <Button
                    disabled={blocked}
                    onClick={() => setAction("disable")}
                  >
                    {t("plugins.disable")}
                  </Button>
                )}
                {!enabled && (
                  <Button
                    variant="primary"
                    disabled={blocked}
                    onClick={() =>
                      setTab(configured ? "permissions" : "settings")
                    }
                  >
                    {t(configured ? "plugins.review" : "plugins.configure")}
                  </Button>
                )}
              </>
            )}
            {tab === "settings" && (
              <Button
                variant="primary"
                type="submit"
                form={id}
                disabled={!currentServers || !!conflict}
                loading={busy}
              >
                {t("common.saveChanges")}
              </Button>
            )}
            {tab === "permissions" && !enabled && (
              <>
                {configurable && (
                  <Button disabled={blocked} onClick={() => setTab("settings")}>
                    {t("plugins.configure")}
                  </Button>
                )}
                <Button
                  variant="primary"
                  disabled={blocked || !configured}
                  onClick={() => setAction("enable")}
                >
                  {t("plugins.enable")}
                </Button>
              </>
            )}
          </>
        }
      >
        <Tabs<Tab>
          label={manifest.name}
          items={visibleTabs.map((value) => ({
            value,
            label: t(`plugins.${value}`),
            id: `${id}-${value}`,
            panelID: `${id}-${value}-panel`,
            disabled: busy,
          }))}
          value={tab}
          onChange={(value) => void leave(value)}
        />
        {visibleTabs.map((value) => (
          <div
            key={value}
            id={`${id}-${value}-panel`}
            role="tabpanel"
            aria-labelledby={`${id}-${value}`}
            hidden={value !== tab}
          >
            {value === tab && (
              <div className="panel-content form-stack">
                {conflict && !action && (
                  <>
                    <InlineMessage>
                      {conflict} {error}
                    </InlineMessage>
                    {canReload && (
                      <div className="form-inline page-inset">
                        <Button disabled={busy} onClick={() => void reload()}>
                          {t("plugins.reload")}
                        </Button>
                      </div>
                    )}
                  </>
                )}
                {error && !action && !conflict && (
                  <InlineMessage>{error}</InlineMessage>
                )}
                {state === "faulted" && (
                  <InlineMessage tone="warning">
                    {t("plugins.faulted")}
                  </InlineMessage>
                )}
                {tab === "overview" && (
                  <PluginOverview
                    plugin={plugin}
                    updates={updates}
                    perform={perform}
                    disabled={blocked}
                    onReview={setReview}
                  />
                )}
                {tab === "overview" &&
                  manifest.actions?.some(({ triggers }) =>
                    triggers.includes("schedule"),
                  ) && (
                    <p className="field-help">{t("plugins.scheduleHelp")}</p>
                  )}
                {!!webhooks?.length && currentServers && !conflict && (
                  <PluginWebhooks
                    key={plugin.revision}
                    plugin={plugin}
                    actions={webhooks}
                    servers={currentServers}
                  />
                )}
                {!!manualActions?.length && currentServers && (
                  <PluginManualRun
                    key={plugin.revision}
                    plugin={plugin}
                    actions={manualActions}
                    servers={currentServers}
                    disabled={blocked}
                    perform={perform}
                  />
                )}
                {(tab === "settings" ||
                  !!manualActions?.length ||
                  !!webhooks?.length) &&
                  !currentServers && (
                    <ContentState
                      loading={servers.loading}
                      resource={t("common.servers")}
                      error={servers.error}
                      onRetry={() => void servers.refresh()}
                    />
                  )}
                {/* Keep uncontrolled inputs mounted during scope recovery. */}
                {tab === "settings" && (dirty || !!currentServers) && (
                  <PluginSettings
                    key={`${plugin.revision}:${draftID}`}
                    plugin={plugin}
                    servers={servers.items}
                    formID={id}
                    busy={busy || !currentServers}
                    conflict={!!conflict}
                    onChange={() => setDirty(true)}
                    onSave={(settings, ids) =>
                      void perform(() => saveSettings(settings, ids))
                    }
                  />
                )}
                {tab === "permissions" && (
                  <>
                    <InlineMessage tone={enabled ? "success" : "info"}>
                      {t(
                        enabled
                          ? manifest.auth_provider || manifest.pages?.length
                            ? "plugins.pagesApproved"
                            : "plugins.approved"
                          : manifest.auth_provider
                            ? "plugins.authNotApproved"
                            : manifest.pages?.length
                              ? "plugins.pagesNotApproved"
                              : "plugins.notApproved",
                      )}
                    </InlineMessage>
                    <PluginApproval
                      plugin={plugin}
                      servers={currentServers ?? []}
                    />
                    {!configured && (
                      <InlineMessage tone="warning">
                        {t("plugins.missingRequired")}
                      </InlineMessage>
                    )}
                  </>
                )}
                {tab === "activity" && !conflict && (
                  <PluginActivity
                    id={manifest.id}
                    busy={busy}
                    perform={perform}
                  />
                )}
              </div>
            )}
          </div>
        ))}
      </Drawer>
      {actionDialog}
      {dialog}
    </>
  );
}
