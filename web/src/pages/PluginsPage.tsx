import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  checkPluginUpdate,
  getPlugin,
  listPlugins,
  listPluginUpdates,
  type Plugin,
  type PluginSummary,
} from "../api/plugins";
import { Button } from "../components/forms/Button";
import { ContentPanel } from "../components/layout/ContentPanel";
import { ContentState } from "../components/layout/ContentState";
import { Drawer } from "../components/layout/Drawer";
import { ListToolbar } from "../components/layout/ListToolbar";
import { PageHeader } from "../components/layout/PageHeader";
import type { PluginUpdateControls } from "../components/plugins/PluginOverview";
import {
  PluginStatus,
  PluginUpdateStatus,
} from "../components/plugins/PluginStatus";
import { InlineMessage } from "../components/status/InlineMessage";
import { Table, TableRow } from "../components/table/Table";
import { PluginDrawer } from "../drawers/PluginDrawer";
import { PluginPackageDrawer } from "../drawers/PluginPackageDrawer";
import { useAuthentication } from "../hooks/useAuthentication";
import { useCollection } from "../hooks/useCollection";
import { useResourceDetails } from "../hooks/useResourceDetails";
import "./plugins.css";

type Selection = PluginSummary & { view?: Plugin };

function summary(plugin: Plugin): PluginSummary {
  const { manifest, revision, state, failures, updated_at, error } = plugin;
  return {
    id: manifest.id,
    name: manifest.name,
    version: manifest.version,
    server_count: plugin.server_ids?.length ?? 0,
    has_update_url: !!manifest.update_url,
    revision,
    state,
    failures,
    updated_at,
    error,
  };
}

function PluginDetails({
  selected,
  current,
  updates,
  onConflict,
  onSaved,
  onClose,
  onRemoved,
}: {
  selected: Selection;
  current: PluginSummary | undefined;
  updates: PluginUpdateControls;
  onConflict: () => Promise<void>;
  onSaved: (plugin: Plugin, previous: Plugin) => void;
  onClose: () => void;
  onRemoved: (plugin: Plugin) => void;
}) {
  const { t } = useTranslation();
  // A successful write already returns the reviewed view. Polls only update
  // current, never the selection that owns the detail read and form draft.
  const load = useCallback(
    async (signal: AbortSignal) =>
      selected.view ?? getPlugin(selected.id, signal),
    [selected],
  );
  const { data, error, refresh } = useResourceDetails(load);
  const reviewed = selected.view ?? data;
  if (!reviewed) {
    return (
      <Drawer
        title={selected.name}
        busy={false}
        onClose={onClose}
        footerLeft={null}
        footerRight={null}
      >
        <ContentState
          resource={t("plugins.plugin")}
          loading={!error}
          error={error}
          onRetry={refresh}
        />
      </Drawer>
    );
  }

  const stale = current?.revision !== reviewed.revision;
  const plugin =
    current && !stale && current !== selected
      ? {
          ...reviewed,
          failures: current.failures,
          updated_at: current.updated_at,
          error: current.error,
        }
      : reviewed;
  return (
    <PluginDrawer
      plugin={plugin}
      updates={
        updates.status && updates.status.revision !== reviewed.revision
          ? { ...updates, status: undefined }
          : updates
      }
      conflict={
        stale ? t(current ? "plugins.changed" : "plugins.removed") : undefined
      }
      canReload={!!current}
      onConflict={onConflict}
      onSaved={(result) => onSaved(result, plugin)}
      onClose={onClose}
      onRemoved={() => onRemoved(plugin)}
    />
  );
}

export function PluginsPage() {
  const { t } = useTranslation();
  const auth = useAuthentication();
  const plugins = useCollection(listPlugins, 10000);
  const updates = useCollection(listPluginUpdates, 10000);
  const statuses = useMemo(
    () => new Map(updates.items.map((item) => [item.id, item])),
    [updates.items],
  );
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState<string>();
  const batch = useRef<AbortController | null>(null);
  useEffect(() => () => batch.current?.abort(), []);
  const [selected, setSelected] = useState<Selection | null>(null);
  const [installing, setInstalling] = useState(false);

  async function refresh() {
    await Promise.all([plugins.refresh(), updates.refresh()]);
  }

  function statusFor({ id, revision }: PluginSummary) {
    const status = statuses.get(id);
    return status?.revision === revision ? status : undefined;
  }

  async function checkAll() {
    if (batch.current) return;
    const controller = new AbortController();
    batch.current = controller;
    setChecking(true);
    setCheckError(undefined);
    const failed: string[] = [];
    try {
      for (const plugin of plugins.items) {
        if (controller.signal.aborted) return;
        // Use the inventory's own revision, not a separately polled status.
        if (!plugin.has_update_url) continue;
        try {
          updates.upsert(await checkPluginUpdate(plugin));
        } catch {
          failed.push(plugin.name);
        }
      }
      if (failed.length && !controller.signal.aborted) {
        setCheckError(t("plugins.checkErrors", { plugins: failed.join(", ") }));
        await refresh();
      }
    } finally {
      batch.current = null;
      setChecking(false);
    }
  }

  function saved(plugin: Plugin, previous?: Plugin) {
    const item = summary(plugin);
    plugins.upsert(item);
    setSelected({ ...item, view: plugin });
    setInstalling(false);
    // A provider change can revoke this very session. Check before making
    // another privileged request, including when a replacement drops sign-in.
    if (plugin.manifest.auth_provider || previous?.manifest.auth_provider) {
      void auth.reload().then((authenticated) => {
        if (authenticated) void updates.refresh();
      });
    } else void updates.refresh();
  }

  return (
    <section aria-labelledby="page-title">
      <PageHeader
        title={t("common.plugins")}
        description={t("plugins.description")}
        primaryAction={{
          label: t("plugins.install"),
          compactLabel: t("common.install"),
          disabled: !plugins.hasLoaded,
          onClick: () => setInstalling(true),
        }}
      />
      <ListToolbar>
        <Button
          loading={checking}
          loadingLabel={t("plugins.checkingUpdates")}
          disabled={
            !plugins.items.some((plugin) => plugin.has_update_url) ||
            !!plugins.error
          }
          onClick={() => void checkAll()}
        >
          {t("plugins.checkUpdates")}
        </Button>
        <span className="field-help">{t("plugins.checkHelp")}</span>
      </ListToolbar>
      {(checkError ?? updates.error) && (
        <InlineMessage>{checkError ?? updates.error}</InlineMessage>
      )}
      {plugins.error && plugins.items.length > 0 && (
        <InlineMessage>{plugins.error}</InlineMessage>
      )}
      <ContentPanel>
        <Table
          aria-label={t("common.plugins")}
          className="plugins-table table-stacked"
          resource={t("common.plugins")}
          empty={plugins.items.length === 0}
          emptyIcon="plugins"
          emptyMessage={t("plugins.empty")}
          emptyDescription={t("plugins.emptyHelp")}
          loading={plugins.loading}
          error={plugins.error}
          onRetry={() => void plugins.refresh()}
        >
          <thead>
            <tr>
              <th>{t("plugins.plugin")}</th>
              <th>{t("plugins.version")}</th>
              <th>{t("common.status")}</th>
              <th className="plugin-servers">{t("common.servers")}</th>
              <th>{t("plugins.updates")}</th>
            </tr>
          </thead>
          <tbody>
            {plugins.items.map((plugin) => {
              const status = statusFor(plugin);
              return (
                <TableRow key={plugin.id} onOpen={() => setSelected(plugin)}>
                  <td>
                    <button
                      type="button"
                      className="table-row-trigger"
                      onClick={() => setSelected(plugin)}
                    >
                      {plugin.name}
                    </button>
                    <span className="row-id">{plugin.id}</span>
                  </td>
                  <td>{plugin.version}</td>
                  <td className="plugin-state">
                    <PluginStatus state={plugin.state} />
                  </td>
                  <td className="plugin-servers">{plugin.server_count}</td>
                  <td className="plugin-updates">
                    <div className="form-inline">
                      {status ? (
                        <PluginUpdateStatus status={status} />
                      ) : !plugin.has_update_url ? (
                        t("plugins.noSource")
                      ) : (
                        t(
                          updates.loading
                            ? "common.loading"
                            : "common.unavailable",
                        )
                      )}
                      {status?.available && !status.error && (
                        <Button
                          size="small"
                          onClick={() => setSelected(plugin)}
                        >
                          {t("plugins.viewUpdate")}
                        </Button>
                      )}
                    </div>
                  </td>
                </TableRow>
              );
            })}
          </tbody>
        </Table>
      </ContentPanel>
      {installing && (
        <PluginPackageDrawer
          onClose={() => setInstalling(false)}
          onSaved={saved}
        />
      )}
      {selected && (
        <PluginDetails
          key={selected.id}
          selected={selected}
          current={plugins.items.find(({ id }) => id === selected.id)}
          updates={{
            status: statuses.get(selected.id),
            checking,
            onChange: updates.upsert,
          }}
          onConflict={refresh}
          onSaved={saved}
          onClose={() => setSelected(null)}
          onRemoved={(plugin) => {
            if (plugin.manifest.auth_provider) void auth.reload();
            plugins.remove(selected.id);
            updates.remove(selected.id);
            setSelected(null);
          }}
        />
      )}
    </section>
  );
}
