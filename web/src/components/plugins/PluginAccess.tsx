import { useTranslation } from "react-i18next";
import type {
  Plugin,
  PluginManifest,
  PluginPermission,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { PluginActions } from "./PluginActions";

export function PluginMetadata({
  manifest,
  current,
}: {
  manifest: PluginManifest;
  current?: PluginManifest | undefined;
}) {
  const { t } = useTranslation();
  return (
    <DetailsList>
      <DetailItem label={t("plugins.plugin")}>{manifest.name}</DetailItem>
      <DetailItem label={t("plugins.id")}>{manifest.id}</DetailItem>
      <DetailItem label={t("plugins.version")}>{manifest.version}</DetailItem>
      <DetailItem label={t("plugins.author")}>{manifest.author}</DetailItem>
      <DetailItem label={t("common.description")}>
        {manifest.description}
      </DetailItem>
      <DetailItem label={t("plugins.apiVersion")}>
        {manifest.api_version}
      </DetailItem>
      <PluginActions manifest={manifest} current={current} />
    </DetailsList>
  );
}

export function PluginAccess({
  permissions,
  hosts,
  subscriptions,
  current,
}: {
  permissions: PluginPermission[];
  subscriptions?: PluginManifest["subscriptions"];
  hosts: string[];
  current?: PluginManifest | undefined;
}) {
  const { t } = useTranslation();
  const previousHosts = current?.network?.hosts ?? [];
  function permissionLabel(permission: PluginPermission) {
    return (
      <>
        <code>{permission}</code> · {t(`plugins.access.${permission}`)}
      </>
    );
  }
  return (
    <DetailsList>
      {permissions.map((permission) => (
        <DetailItem
          key={permission}
          label={t("plugins.permission")}
          change={
            current && !current.permissions?.includes(permission)
              ? "added"
              : undefined
          }
        >
          {permissionLabel(permission)}
        </DetailItem>
      ))}
      {current?.permissions?.map(
        (permission) =>
          !permissions.includes(permission) && (
            <DetailItem
              key={permission}
              label={t("plugins.permission")}
              change="removed"
            >
              {permissionLabel(permission)}
            </DetailItem>
          ),
      )}
      {hosts.length === 0 && (
        <DetailItem label={t("plugins.hosts")}>
          {t("plugins.noNetwork")}
        </DetailItem>
      )}
      {hosts.map((host) => (
        <DetailItem
          key={`host:${host}`}
          label={t("plugins.hosts")}
          change={
            current && !previousHosts.includes(host) ? "added" : undefined
          }
        >
          <code>{host}</code>
        </DetailItem>
      ))}
      {previousHosts.map(
        (host) =>
          !hosts.includes(host) && (
            <DetailItem
              key={`host:${host}`}
              label={t("plugins.hosts")}
              change="removed"
            >
              <code>{host}</code>
            </DetailItem>
          ),
      )}
      {subscriptions?.map(({ category, rules }) => (
        <DetailItem key={category} label={t("plugins.filters")}>
          {t(`serverIntegrations.categories.${category}`)}
          {rules?.map(({ type, fields }, index) => (
            <span className="row-id" key={index}>
              {type || t("plugins.anyType")}
              {Object.entries(fields ?? {}).map(([key, value]) =>
                value === ""
                  ? ` · ${t("plugins.fieldExists", { field: key })}`
                  : ` · ${key} = ${value}`,
              )}
            </span>
          ))}
        </DetailItem>
      ))}
    </DetailsList>
  );
}

export function PluginApproval({
  plugin,
  servers,
}: {
  plugin: Plugin;
  servers: Server[];
}) {
  const { manifest } = plugin;
  return (
    <>
      <PluginAccess
        permissions={manifest.permissions ?? []}
        hosts={manifest.network?.hosts ?? []}
        subscriptions={manifest.subscriptions}
      />
      {!!manifest.actions?.length && (
        <DetailsList>
          <PluginActions manifest={manifest} />
        </DetailsList>
      )}
      <PluginScope ids={plugin.server_ids ?? []} servers={servers} />
    </>
  );
}

function PluginScope({ ids, servers }: { ids: string[]; servers: Server[] }) {
  const { t } = useTranslation();
  return (
    <DetailsList>
      <DetailItem label={t("common.servers")}>
        {ids.length === 0
          ? t("plugins.noScope")
          : ids.map((id) => {
              const server = servers.find((item) => item.id === id);
              return (
                <div key={id}>{server ? `${server.name} (${id})` : id}</div>
              );
            })}
      </DetailItem>
    </DetailsList>
  );
}
