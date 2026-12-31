import { canPerformPlatform } from "../permissions";
import i18n from "../i18n";
import { useTranslation, Trans } from "react-i18next";
import { ResourceLink } from "../components/navigation/ResourceLink";
import { PrerequisiteNote } from "../components/status/PrerequisiteNote";
import { ContentPanel } from "../components/layout/ContentPanel";
import { SearchField } from "../components/forms/SearchField";
import { FormField } from "../components/forms/FormField";
import { Button } from "../components/forms/Button";
import { ActionMenu } from "../components/forms/ActionMenu";
import { InlineMessage } from "../components/status/InlineMessage";
import { WorkProgress } from "../components/status/WorkProgress";
import { ListToolbar } from "../components/layout/ListToolbar";
import { PageHeader } from "../components/layout/PageHeader";
import { Select } from "../components/forms/Select";
import { useEffect, useEffectEvent, useState } from "react";
import { listServers } from "../api/servers";
import { serverOptions, type ServerOptions } from "../api/access";
import { useAuthentication } from "../hooks/useAuthentication";
import { useCollection } from "../hooks/useCollection";
import { ServerDrawer } from "../drawers/ServerDrawer";
import { useServerTable } from "../components/servers/useServerTable";
import "./servers.css";
import { Table } from "../components/table/Table";
import { useMonitoring } from "../hooks/useMonitoring";
import { ResourceReadings } from "../components/metrics/ResourceReadings";
import { ServerState } from "../components/servers/ServerState";
import { serverStateProps } from "../components/servers/serverStateProps";
import { ServerTableRow } from "../components/servers/ServerTableRow";
import { PortGroups } from "../components/network/PortGroups";
import { BackupImportDrawer } from "../drawers/BackupImportDrawer";
import { StagedServerBackup } from "../drawers/stagedServerBackup";

const SERVER_LIST_REFRESH_INTERVAL_MS = 10000;

export function ServersPage() {
  const { t } = useTranslation();
  const auth = useAuthentication();
  const canProvision = canPerformPlatform(auth.session, "createServers");
  const servers = useCollection(listServers, SERVER_LIST_REFRESH_INTERVAL_MS);
  const monitoring = useMonitoring();
  const [options, setOptions] = useState<ServerOptions>({
    s3_available: false,
    sparks: [],
    embers: [],
  });
  const [draftOptions, setDraftOptions] = useState<ServerOptions>({
    s3_available: false,
    sparks: [],
    embers: [],
  });
  const [optionsLoading, setOptionsLoading] = useState(canProvision);
  const [optionsError, setOptionsError] = useState<string | null>(null);
  const [optionsRevision, setOptionsRevision] = useState(0);
  useEffect(() => {
    if (!canProvision) return;
    const controller = new AbortController();
    void serverOptions(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) setOptions(value);
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setOptionsError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serversPage.unableToLoadCreationOptions"),
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) setOptionsLoading(false);
      });
    return () => controller.abort();
  }, [canProvision, optionsRevision]);
  const table = useServerTable(servers.items, monitoring);
  const { links, monitoredByID, runtime } = table;
  const hasGameArt = servers.items.some((server) => server.ember_art_url);
  const [open, setOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [backup, setBackup] = useState<StagedServerBackup>();
  // A route change can unmount the wizard without its Cancel button being pressed.
  const releaseStagedBackup = useEffectEvent(() => {
    if (backup) void backup.release().catch(() => undefined);
  });
  useEffect(() => () => releaseStagedBackup(), []);
  const [search, setSearch] = useState("");
  const [sparkFilter, setSparkFilter] = useState("");
  const [actionError, setActionError] = useState<string | null>(null);
  const loading = servers.loading || (canProvision && optionsLoading);
  const error = actionError ?? servers.error ?? optionsError;
  const canCreate =
    canProvision &&
    !loading &&
    options.embers.length > 0 &&
    options.sparks.some((spark) => !spark.disabled);
  const visible = servers.items.filter(
    (server) =>
      (!sparkFilter || server.spark_id === sparkFilter) &&
      server.name.toLowerCase().includes(search.toLowerCase()),
  );
  async function refresh() {
    monitoring.refresh();
    setActionError(null);
    setOptionsError(null);
    setOptionsLoading(canProvision);
    await servers.refresh();
    setOptionsRevision((value) => value + 1);
  }
  function create() {
    setBackup(undefined);
    setDraftOptions(options);
    setOpen(true);
  }
  return (
    <section aria-labelledby="page-title">
      <PageHeader
        title={t("common.servers")}
        description={t(
          "serversPage.serverConfigurationAccessAndAllocatedResources",
        )}
        primaryAction={
          canProvision
            ? {
                label: t("serversPage.createServer"),
                compactLabel: t("common.createAction"),
                disabled: !canCreate,
                onClick: create,
              }
            : undefined
        }
        actions={
          canProvision && (
            <ActionMenu
              label={t("common.actions")}
              items={[
                {
                  label: t("backupImports.create"),
                  icon: "backups",
                  disabled:
                    loading || !options.sparks.some((spark) => !spark.disabled),
                  onSelect: () => setImportOpen(true),
                },
              ]}
            />
          )
        }
      />
      {error && servers.items.length > 0 && (
        <InlineMessage role="alert">{error}</InlineMessage>
      )}
      {!loading && canProvision && !canCreate && (
        <PrerequisiteNote>
          {canPerformPlatform(auth.session, "administration") ? (
            <>
              <Trans
                i18nKey="serversPage.toCreateServersAnd"
                t={t}
                components={{
                  a: <a href="#embers">{t("serversPage.importAnEmber")}</a>,
                  a2: (
                    <a href="#sparks">
                      {t(
                        "serversPage.configureAnEnabledSparkWithPortAllocations",
                      )}
                    </a>
                  ),
                }}
              />
            </>
          ) : (
            t("serversPage.askAnAdministratorToApproveASparkForYourRole")
          )}
        </PrerequisiteNote>
      )}
      {servers.items.length > 0 && (
        <ListToolbar>
          <SearchField
            label={t("common.search")}
            aria-label={t("serversPage.searchServers")}
            placeholder={t("serversPage.searchServers")}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <FormField label={t("common.spark")}>
            <Select
              aria-label={t("serversPage.filterBySpark")}
              value={sparkFilter}
              onValueChange={(selectedValue) => setSparkFilter(selectedValue)}
            >
              <option value="">{t("serversPage.allSparks")}</option>
              {[
                ...new Map(
                  servers.items.map((server) => [
                    server.spark_id,
                    server.spark_name,
                  ]),
                ).entries(),
              ].map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </Select>
          </FormField>
        </ListToolbar>
      )}
      <ContentPanel aria-busy={loading}>
        <Table
          className="server-table servers-table"
          empty={visible.length === 0}
          loading={servers.loading}
          error={servers.error}
          resource={t("serversPage.servers")}
          emptyMessage={
            servers.items.length
              ? t("serversPage.noMatchingServers")
              : t("serversPage.noServersYet")
          }
          emptyDescription={
            servers.items.length
              ? t("serversPage.tryADifferentSearchOrSparkFilter")
              : t("serversPage.createYourFirstServerFromAnEmber")
          }
          emptyAction={
            canCreate && servers.items.length === 0 ? (
              <Button variant="primary" onClick={create}>
                {t("serversPage.createServer2")}
              </Button>
            ) : null
          }
          onRetry={() => {
            void refresh();
          }}
        >
          <caption className="visually-hidden">
            {t("serversPage.gameServers")}
          </caption>
          <thead>
            <tr>
              {hasGameArt && <th className="game-art-cell" />}
              <th
                scope="col"
                className={
                  hasGameArt ? "table-primary game-art-name" : "table-primary"
                }
              >
                {t("common.server")}
              </th>
              <th scope="col" className="table-state">
                {t("serversPage.state")}
              </th>
              <th scope="col">{t("serversPage.sparkEmber")}</th>
              <th scope="col">{t("serversPage.resources")}</th>
              <th scope="col" className="table-mobile-hidden">
                {t("common.ports")}
              </th>
              <th scope="col" className="table-actions table-mobile-hidden">
                <span className="visually-hidden">{t("common.actions")}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {visible.map((server) => {
              const sample = monitoredByID.get(server.id);
              const monitored =
                sample?.spark_id === server.spark_id ? sample : undefined;
              const limits = monitored ?? server;
              const usage = monitored?.usage;
              const status = runtime.statuses[server.id];
              const work = status?.work_progress;
              return (
                <ServerTableRow
                  key={server.id}
                  table={table}
                  server={server}
                  hasGameArt={hasGameArt}
                  openLabel={t("serversPage.open", { serverName: server.name })}
                  onError={setActionError}
                  secondary={<span className="row-id">{server.id}</span>}
                >
                  <td className="table-state">
                    <ServerState
                      {...serverStateProps(
                        "runtime-only",
                        status,
                        usage,
                        monitoring,
                      )}
                    />
                    {status?.busy &&
                      status.progress &&
                      (work ? (
                        <WorkProgress
                          progress={work}
                          operationID={status.operation_id}
                        />
                      ) : (
                        <span className="row-description">
                          {status.progress}
                        </span>
                      ))}
                  </td>
                  <td className="server-placement">
                    <ResourceLink href={links.spark(server.spark_id)}>
                      {server.spark_name}
                    </ResourceLink>
                    <span className="row-description">
                      <ResourceLink href={links.ember(server.ember_id)}>
                        {server.ember_name}
                      </ResourceLink>
                    </span>
                  </td>
                  <td>
                    <ResourceReadings
                      layout="compact"
                      usage={usage}
                      cpuLimit={limits.cpu_limit}
                      memoryMB={limits.memory_mb}
                      diskMB={limits.disk_mb}
                      elapsed={monitoring.elapsed}
                    />
                  </td>
                  <td className="table-mobile-hidden">
                    <PortGroups
                      ports={server.ports.map((port) => ({
                        address: port.bind_ip,
                        port: port.host_port,
                        protocol: port.protocol,
                        description:
                          server.port_descriptions?.[
                            `${port.container_port}/${port.protocol}`
                          ],
                      }))}
                    />
                  </td>
                </ServerTableRow>
              );
            })}
          </tbody>
        </Table>
      </ContentPanel>
      <p className="list-summary" role="status">
        {loading
          ? t("common.loading")
          : t("serversPage.count", {
              count: servers.items.length,
              visible: visible.length,
            })}
      </p>
      {importOpen && (
        <BackupImportDrawer
          onClose={() => setImportOpen(false)}
          onReady={(next) => {
            setBackup(new StagedServerBackup(next));
            setDraftOptions({ ...options, embers: [next.ember] });
            setImportOpen(false);
            setOpen(true);
          }}
        />
      )}
      {open && (
        <ServerDrawer
          backup={backup}
          server={null}
          s3Configured={draftOptions.s3_available}
          sparks={draftOptions.sparks}
          embers={draftOptions.embers}
          servers={servers.items}
          onClose={() => {
            setBackup(undefined);
            setOpen(false);
          }}
          onSaved={(server) => {
            servers.upsert(server);
            void refresh();
          }}
        />
      )}
    </section>
  );
}
