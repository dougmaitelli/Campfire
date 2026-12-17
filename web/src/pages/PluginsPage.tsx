import { useState } from "react";
import { useTranslation } from "react-i18next";
import { listPlugins, type Plugin } from "../api/plugins";
import { ContentPanel } from "../components/layout/ContentPanel";
import { PageHeader } from "../components/layout/PageHeader";
import { PluginStatus } from "../components/plugins/PluginStatus";
import { InlineMessage } from "../components/status/InlineMessage";
import { Table, TableRow } from "../components/table/Table";
import { PluginDrawer } from "../drawers/PluginDrawer";
import { PluginPackageDrawer } from "../drawers/PluginPackageDrawer";
import { useCollection } from "../hooks/useCollection";

function installation(plugin: Plugin) {
  return { id: plugin.manifest.id, plugin };
}

async function listInstallations(signal: AbortSignal) {
  return (await listPlugins(signal)).map(installation);
}

export function PluginsPage() {
  const { t } = useTranslation();
  const plugins = useCollection(listInstallations, 10000);
  const [selected, setSelected] = useState<Plugin | null>(null);
  const [installing, setInstalling] = useState(false);
  // A poll can refresh delivery status, but cannot replace a reviewed installation.
  const current =
    selected &&
    plugins.items.find(({ id }) => id === selected.manifest.id)?.plugin;
  const stale = current?.revision !== selected?.revision;

  function saved(plugin: Plugin) {
    plugins.upsert(installation(plugin));
    setSelected(plugin);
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
            {plugins.items.map(({ id, plugin }) => (
              <TableRow key={id} onOpen={() => setSelected(plugin)}>
                <td>
                  <button
                    type="button"
                    className="table-row-trigger"
                    onClick={() => setSelected(plugin)}
                  >
                    {plugin.manifest.name}
                  </button>
                  <span className="row-id">{id}</span>
                </td>
                <td>{plugin.manifest.version}</td>
                <td>
                  <PluginStatus state={plugin.state} />
                </td>
                <td className="table-mobile-hidden">
                  {plugin.server_ids?.length ?? 0}
                </td>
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
        <PluginDrawer
          plugin={current && !stale ? current : selected}
          conflict={
            stale
              ? t(current ? "plugins.changed" : "plugins.removed")
              : undefined
          }
          onReload={current ? () => setSelected(current) : undefined}
          onConflict={plugins.refresh}
          onSaved={saved}
          onClose={() => setSelected(null)}
          onRemoved={() => {
            plugins.remove(selected.manifest.id);
            setSelected(null);
          }}
        />
      )}
    </section>
  );
}
