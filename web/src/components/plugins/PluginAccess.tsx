import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type {
  Plugin,
  PluginManifest,
  PluginPermission,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { NotificationCategory } from "../../contracts/domains";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { ChangeIndicator } from "../status/ChangeIndicator";
import { InlineMessage } from "../status/InlineMessage";
import { PluginActions } from "./PluginActions";
import "./plugin-access.css";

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

const categories: Partial<Record<PluginPermission, NotificationCategory>> = {
  "events.power": NotificationCategory.Power,
  "events.backups": NotificationCategory.Backup,
  "events.game": NotificationCategory.Game,
  "events.alerts": NotificationCategory.ConsoleAlert,
};

// Without explicit subscriptions, every permitted event category is active.
function listenedEvents(manifest: PluginManifest) {
  if (manifest.subscriptions?.length) return manifest.subscriptions;
  const events: NonNullable<PluginManifest["subscriptions"]> = [];
  for (const permission of manifest.permissions ?? []) {
    const category = categories[permission];
    if (category) events.push({ category });
  }
  return events;
}

function AccessList<T extends string>({
  label,
  items,
  previous,
  empty,
  children,
}: {
  label: string;
  items: T[];
  previous: T[] | undefined;
  empty: string;
  children: (item: T) => ReactNode;
}) {
  function entry(item: T, change?: "added" | "removed") {
    return (
      <li key={item} data-change={change}>
        {children(item)}
        {change && <ChangeIndicator change={change} />}
      </li>
    );
  }
  return (
    <DetailItem label={label}>
      {!items.length && empty}
      {(items.length > 0 || !!previous?.length) && (
        <ul className="plugin-access-list" aria-label={label}>
          {items.map((item) =>
            entry(
              item,
              previous && !previous.includes(item) ? "added" : undefined,
            ),
          )}
          {previous?.map(
            (item) => !items.includes(item) && entry(item, "removed"),
          )}
        </ul>
      )}
    </DetailItem>
  );
}

export function PluginAccess({
  manifest,
  current,
}: {
  manifest: PluginManifest;
  current?: PluginManifest | undefined;
}) {
  const { t } = useTranslation();
  const events = listenedEvents(manifest);
  return (
    <DetailsList>
      <AccessList
        label={t("plugins.permissions")}
        items={manifest.permissions ?? []}
        previous={current && (current.permissions ?? [])}
        empty={t("plugins.noPermissions")}
      >
        {(permission) => (
          <>
            <code>{permission}</code> · {t(`plugins.access.${permission}`)}
          </>
        )}
      </AccessList>
      <AccessList
        label={t("plugins.allowedHosts")}
        items={manifest.network?.hosts ?? []}
        previous={current && (current.network?.hosts ?? [])}
        empty={t("plugins.noNetwork")}
      >
        {(host) => <code>{host}</code>}
      </AccessList>
      {events.length > 0 && (
        <DetailItem label={t("plugins.listensFor")}>
          <ul
            className="plugin-access-list"
            aria-label={t("plugins.listensFor")}
          >
            {events.map(({ category, rules }) => (
              <li key={category}>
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
              </li>
            ))}
          </ul>
        </DetailItem>
      )}
    </DetailsList>
  );
}

export function PluginDelegationWarning({
  manifest,
}: {
  manifest: PluginManifest;
}) {
  const { t } = useTranslation();
  if (!manifest.actions?.some(({ triggers }) => triggers.includes("manual")))
    return null;
  return (
    <InlineMessage tone="warning">
      {t("plugins.delegationWarning")}
    </InlineMessage>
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
      <PluginAccess manifest={manifest} />
      {!!manifest.actions?.length && (
        <DetailsList>
          <PluginActions manifest={manifest} />
        </DetailsList>
      )}
      <PluginDelegationWarning manifest={manifest} />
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
