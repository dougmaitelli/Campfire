import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  getPlugin,
  listPlugins,
  type Plugin,
  type PluginSummary,
} from "../api/plugins";
import { ContentPanel } from "../components/layout/ContentPanel";
import { ContentState } from "../components/layout/ContentState";
import { Drawer } from "../components/layout/Drawer";
import { PageHeader } from "../components/layout/PageHeader";
import { PluginStatus } from "../components/plugins/PluginStatus";
import { InlineMessage } from "../components/status/InlineMessage";
import { Table, TableRow } from "../components/table/Table";
import { PluginDrawer } from "../drawers/PluginDrawer";
import { PluginPackageDrawer } from "../drawers/PluginPackageDrawer";
import { useCollection } from "../hooks/useCollection";
import { useResourceDetails } from "../hooks/useResourceDetails";

type Selection = PluginSummary & { view?: Plugin };

function summary(plugin: Plugin): PluginSummary {
  const { manifest, revision, state, failures, updated_at, error } = plugin;
  return {
    id: manifest.id,
    name: manifest.name,
    version: manifest.version,
    server_count: plugin.server_ids?.length ?? 0,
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
  onConflict,
  onSaved,
  onClose,
  onRemoved,
}: {
  selected: Selection;
  current: PluginSummary | undefined;
  onConflict: () => Promise<void>;
  onSaved: (plugin: Plugin) => void;
  onClose: () => void;
  onRemoved: () => void;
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
      conflict={
        stale ? t(current ? "plugins.changed" : "plugins.removed") : undefined
      }
      canReload={!!current}
      onConflict={onConflict}
      onSaved={onSaved}
      onClose={onClose}
      onRemoved={onRemoved}
    />
  );
}

export function PluginsPage() {
  const { t } = useTranslation();
  const plugins = useCollection(listPlugins, 10000);
  const [selected, setSelected] = useState<Selection | null>(null);
  const [installing, setInstalling] = useState(false);

  function saved(plugin: Plugin) {
    const item = summary(plugin);
    plugins.upsert(item);
    setSelected({ ...item, view: plugin });
    setInstalling(false);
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
      {plugins.error && plugins.items.length > 0 && (
        <InlineMessage>{plugins.error}</InlineMessage>
      )}
      <ContentPanel>
        <Table
          aria-label={t("common.plugins")}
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
              <th className="table-mobile-hidden">{t("common.servers")}</th>
            </tr>
          </thead>
          <tbody>
            {plugins.items.map((plugin) => (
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
                <td>
                  <PluginStatus state={plugin.state} />
                </td>
                <td className="table-mobile-hidden">{plugin.server_count}</td>
              </TableRow>
            ))}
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
          onConflict={plugins.refresh}
          onSaved={saved}
          onClose={() => setSelected(null)}
          onRemoved={() => {
            plugins.remove(selected.id);
            setSelected(null);
          }}
        />
      )}
    </section>
  );
}
