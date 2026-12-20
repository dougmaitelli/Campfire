import { useCallback, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  configurePlugin,
  disablePlugin,
  enablePlugin,
  listPluginServers,
  removePlugin,
  type Plugin,
} from "../api/plugins";
import { APIError } from "../api/client";
import { Button } from "../components/forms/Button";
import { ConfirmDialog } from "../components/layout/ConfirmDialog";
import { ContentState } from "../components/layout/ContentState";
import { DetailsList, DetailItem } from "../components/layout/DetailsList";
import { Drawer } from "../components/layout/Drawer";
import { DrawerDeleteButton } from "../components/layout/DrawerDeleteButton";
import { Tabs } from "../components/navigation/Tabs";
import {
  PluginMetadata,
  PluginAccess,
  PluginScope,
} from "../components/plugins/PluginAccess";
import { PluginActivity } from "../components/plugins/PluginActivity";
import { PluginSettings } from "../components/plugins/PluginSettings";
import { PluginStatus } from "../components/plugins/PluginStatus";
import { InlineMessage } from "../components/status/InlineMessage";
import { useCollection } from "../hooks/useCollection";
import { useConfirmation } from "../hooks/useConfirmation";
import { useNavigationGuard } from "../hooks/useNavigationGuard";
import { usePluginAction } from "../hooks/usePluginAction";
import { formattingLocale } from "../i18n";
import { PluginPackageDrawer } from "./PluginPackageDrawer";

const tabs = ["overview", "settings", "permissions", "activity"] as const;
type Tab = (typeof tabs)[number];

export function PluginDrawer({
  plugin,
  conflict,
  onReload,
  onConflict,
  onSaved,
  onRemoved,
  onClose,
}: {
  plugin: Plugin;
  conflict: string | undefined;
  onReload: (() => void) | undefined;
  onConflict: () => Promise<void>;
  onSaved: (plugin: Plugin) => void;
  onRemoved: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const { manifest, state } = plugin;
  const servers = useCollection(listPluginServers);
  const currentServers = servers.canConfirmMissing ? servers.items : undefined;
  const { confirm, dialog } = useConfirmation();
  const { busy, error, perform, clearError } = usePluginAction(onConflict);
  const blocked = busy || !!conflict;
  const [tab, setTab] = useState<Tab>("overview");
  const [dirty, setDirty] = useState(false);
  const [draftID, setDraftID] = useState(0);
  const [review, setReview] = useState<"update" | "rollback">();
  const [action, setAction] = useState<"enable" | "disable" | "delete">();
  const enabled = state === "enabled";
  const configured = !manifest.settings?.some(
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
    clearError();
    // The new revision can grant access to servers created since we opened.
    void servers.refresh();
    onReload?.();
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

  if (review)
    return (
      <PluginPackageDrawer
        plugin={plugin}
        rollback={review === "rollback"}
        conflict={conflict}
        onConflict={onConflict}
        onClose={() => setReview(undefined)}
        onSaved={(result) => {
          setReview(undefined);
          onSaved(result);
        }}
      />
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
                <Button disabled={blocked} onClick={() => setTab("settings")}>
                  {t("plugins.configure")}
                </Button>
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
          items={tabs.map((value) => ({
            value,
            label: t(`plugins.${value}`),
            id: `${id}-${value}`,
            panelID: `${id}-${value}-panel`,
            disabled: busy,
          }))}
          value={tab}
          onChange={(value) => void leave(value)}
        />
        {tabs.map((value) => (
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
                    <InlineMessage>{conflict}</InlineMessage>
                    {onReload && (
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
                  <>
                    {plugin.error && (
                      <InlineMessage>{plugin.error}</InlineMessage>
                    )}
                    <DetailsList>
                      <DetailItem label={t("common.status")}>
                        <PluginStatus state={state} />
                      </DetailItem>
                      <DetailItem label={t("plugins.failures")}>
                        {plugin.failures}
                      </DetailItem>
                      <DetailItem label={t("plugins.updated")}>
                        {new Date(plugin.updated_at * 1000).toLocaleString(
                          formattingLocale(),
                        )}
                      </DetailItem>
                    </DetailsList>
                    <PluginMetadata manifest={manifest} />
                    <DetailsList>
                      <DetailItem label={t("plugins.digest")}>
                        <code>{plugin.digest}</code>
                      </DetailItem>
                      {plugin.previous_version && (
                        <DetailItem label={t("plugins.previous")}>
                          {plugin.previous_version}
                        </DetailItem>
                      )}
                    </DetailsList>
                    {enabled ? (
                      <p className="field-help">{t("plugins.disableFirst")}</p>
                    ) : (
                      <div className="form-inline page-inset">
                        <Button
                          disabled={blocked}
                          onClick={() => setReview("update")}
                        >
                          {t("plugins.update")}
                        </Button>
                        {plugin.previous_version && (
                          <Button
                            disabled={blocked}
                            onClick={() => setReview("rollback")}
                          >
                            {t("plugins.rollback")}
                          </Button>
                        )}
                      </div>
                    )}
                  </>
                )}
                {tab === "settings" && !currentServers && (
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
                      {t(enabled ? "plugins.approved" : "plugins.notApproved")}
                    </InlineMessage>
                    <PluginAccess
                      permissions={manifest.permissions}
                      hosts={manifest.network?.hosts ?? []}
                      subscriptions={manifest.subscriptions}
                    />
                    <PluginScope
                      ids={plugin.server_ids ?? []}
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
                    plugin={plugin}
                    busy={busy}
                    perform={perform}
                  />
                )}
              </div>
            )}
          </div>
        ))}
      </Drawer>
      {action && (
        <ConfirmDialog
          title={t(`plugins.${action}Title`)}
          description={
            action === "enable"
              ? t("plugins.approvalHelp", {
                  id: manifest.id,
                  version: manifest.version,
                })
              : t(`plugins.${action}Help`, { id: manifest.id })
          }
          confirmLabel={t(
            action === "enable"
              ? "plugins.approve"
              : action === "disable"
                ? "plugins.disable"
                : "common.delete",
          )}
          danger={action === "delete"}
          warning={action !== "delete"}
          busy={busy}
          disabled={!!conflict}
          error={conflict ?? error}
          onClose={() => {
            clearError();
            setAction(undefined);
          }}
          onConfirm={() => void perform(applyAction)}
        >
          {action === "enable" && (
            <>
              <PluginAccess
                permissions={manifest.permissions}
                hosts={manifest.network?.hosts ?? []}
                subscriptions={manifest.subscriptions}
              />
              <PluginScope
                ids={plugin.server_ids ?? []}
                servers={currentServers ?? []}
              />
            </>
          )}
        </ConfirmDialog>
      )}
      {dialog}
    </>
  );
}
