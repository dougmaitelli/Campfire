import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type {
  Plugin,
  PluginManifest,
  PluginManifestPage,
  PluginPermission,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { NotificationCategory } from "../../contracts/domains";
import type { ConfigurationChange } from "../../utils/serverConfigurationChanges";
import { CopyableText } from "../forms/CopyableText";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { ChangeIndicator } from "../status/ChangeIndicator";
import { InlineMessage } from "../status/InlineMessage";
import { PluginActions } from "./PluginActions";
import { usesServerScope } from "./pluginFields";
import "./plugin-access.css";

interface PluginDetails {
  manifest: PluginManifest;
  current?: PluginManifest | undefined;
  installation?: Plugin | undefined;
}

export function PluginProvider({
  manifest,
  current,
  installation,
}: PluginDetails) {
  const { t } = useTranslation();
  const issuer = manifest.auth_provider?.issuer;
  const previous = current?.auth_provider?.issuer;
  if (!issuer && !previous) return null;
  return (
    <>
      {issuer && (
        <InlineMessage tone="warning">{t("plugins.authWarning")}</InlineMessage>
      )}
      {issuer && installation && !installation.auth_callback_url && (
        <InlineMessage tone="warning">
          {t("plugins.authUnavailable")}
        </InlineMessage>
      )}
      <DetailsList>
        {previous && previous !== issuer && (
          <DetailItem label={t("plugins.authIssuer")} change="removed">
            <code>{previous}</code>
          </DetailItem>
        )}
        {issuer && (
          <DetailItem
            label={t("plugins.authIssuer")}
            change={current && previous !== issuer ? "added" : undefined}
          >
            <code>{issuer}</code>
          </DetailItem>
        )}
        {issuer && installation?.auth_callback_url && (
          <DetailItem label={t("plugins.authCallback")}>
            <CopyableText
              value={installation.auth_callback_url}
              copyLabel={t("statusPages.copyURL", { title: manifest.name })}
              copiedLabel={t("statusPages.copied", { title: manifest.name })}
              failedLabel={t("statusPages.copyFailed")}
            />
          </DetailItem>
        )}
      </DetailsList>
    </>
  );
}

export function PluginPageWarning({ manifest }: { manifest: PluginManifest }) {
  const { t } = useTranslation();
  const { pages } = manifest;
  if (!pages?.length) return null;
  return (
    <InlineMessage tone="warning">
      {t("plugins.pageWarning")}
      {pages.some((page) => page.location === "sidebar") &&
        ` ${t("plugins.sidebarAudience")}`}
      {pages.some((page) => page.location === "server") &&
        ` ${t("plugins.serverAudience")}`}
    </InlineMessage>
  );
}

function PluginPages({
  manifest,
  current,
}: {
  manifest: PluginManifest;
  current?: PluginManifest | undefined;
}) {
  const { t } = useTranslation();
  if (!manifest.pages?.length && !current?.pages?.length) return null;
  function item(page: PluginManifestPage, change?: ConfigurationChange) {
    return (
      <DetailItem
        key={page.id}
        label={t(`plugins.pageLocations.${page.location}`)}
        change={change}
      >
        <strong>{page.name}</strong> · <code>{page.id}</code>
        <div className="row-id">{page.entry}</div>
      </DetailItem>
    );
  }
  return (
    <>
      <PluginPageWarning manifest={manifest} />
      <DetailsList>
        {manifest.pages?.map((page) => {
          const previous = current?.pages?.find(({ id }) => id === page.id);
          if (!previous) return item(page, current ? "added" : undefined);
          const changed =
            page.name !== previous.name ||
            page.location !== previous.location ||
            page.entry !== previous.entry;
          return item(page, changed ? "changed" : undefined);
        })}
        {current?.pages?.map(
          (page) =>
            !manifest.pages?.some(({ id }) => id === page.id) &&
            item(page, "removed"),
        )}
      </DetailsList>
    </>
  );
}

export function PluginMetadata({
  manifest,
  current,
  installation,
  showUpdateURL = true,
}: PluginDetails & { showUpdateURL?: boolean }) {
  const { t } = useTranslation();
  return (
    <>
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
        {current?.update_url && current.update_url !== manifest.update_url && (
          <DetailItem label={t("plugins.previousUpdateURL")} change="removed">
            {current.update_url}
          </DetailItem>
        )}
        {showUpdateURL && manifest.update_url && (
          <DetailItem
            label={t("plugins.updateURL")}
            change={
              current && current.update_url !== manifest.update_url
                ? "added"
                : undefined
            }
          >
            {manifest.update_url}
          </DetailItem>
        )}
        <PluginActions manifest={manifest} current={current} />
      </DetailsList>
      <PluginProvider
        manifest={manifest}
        current={current}
        installation={installation}
      />
      <PluginPages manifest={manifest} current={current} />
    </>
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
      <PluginProvider manifest={manifest} installation={plugin} />
      <PluginPages manifest={manifest} />
      <PluginAccess manifest={manifest} />
      {!!manifest.actions?.length && (
        <DetailsList>
          <PluginActions manifest={manifest} />
        </DetailsList>
      )}
      <PluginDelegationWarning manifest={manifest} />
      {usesServerScope(plugin) && (
        <PluginScope plugin={plugin} servers={servers} />
      )}
    </>
  );
}

function PluginScope({
  plugin,
  servers,
}: {
  plugin: Plugin;
  servers: Server[];
}) {
  const { t } = useTranslation();
  const ids = plugin.server_ids ?? [];
  return (
    <DetailsList>
      <DetailItem label={t("common.servers")}>
        {ids.length === 0
          ? t(
              plugin.manifest.pages?.length || plugin.manifest.auth_provider
                ? "plugins.noPageScope"
                : "plugins.noScope",
            )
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
