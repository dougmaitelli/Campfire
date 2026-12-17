import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { PAGE_SIZE } from "../../api/pagination";
import {
  pluginActivity,
  resolvePluginRun,
  retryPluginRun,
  type Plugin,
  type PluginRun,
} from "../../api/plugins";
import { useConfirmation } from "../../hooks/useConfirmation";
import { usePagedCollection } from "../../hooks/usePagedCollection";
import { formattingLocale } from "../../i18n";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { Pagination } from "../table/Pagination";
import { Table } from "../table/Table";
import { PluginStatus } from "./PluginStatus";

export function PluginActivity({
  plugin,
  busy,
  perform,
}: {
  plugin: Plugin;
  busy: boolean;
  perform: (action: () => Promise<void>) => Promise<void>;
}) {
  const { t } = useTranslation();
  const { id } = plugin.manifest;
  const confirmation = useConfirmation();
  const [page, setPage] = useState(1);
  const [size, setSize] = useState(PAGE_SIZE);
  const load = useCallback(
    (signal: AbortSignal, page: number) =>
      pluginActivity(id, signal, page, size),
    [id, size],
  );
  const history = usePagedCollection(load, page);
  const locale = formattingLocale();

  async function resolve(run: PluginRun, delivered: boolean) {
    const title = t(delivered ? "plugins.markDelivered" : "plugins.markFailed");
    if (
      !(await confirmation.confirm({
        title,
        description: t(
          delivered ? "plugins.confirmDelivered" : "plugins.confirmFailed",
          { event: run.event_id, server: run.server_id },
        ),
        confirmLabel: title,
        warning: true,
      }))
    )
      return;
    await perform(async () => {
      await resolvePluginRun(id, run, delivered);
      await history.refresh();
    });
  }

  return (
    <>
      <div className="form-inline page-inset">
        <Button
          disabled={busy || history.loading}
          onClick={() => void history.refresh()}
        >
          {t("common.refresh")}
        </Button>
      </div>
      {history.items.length > 0 && history.error && (
        <InlineMessage>{history.error}</InlineMessage>
      )}
      <Table
        className="table-stacked"
        aria-label={t("plugins.activity")}
        empty={history.items.length === 0}
        loading={history.loading}
        error={history.error}
        resource={t("plugins.activity")}
        emptyMessage={t("plugins.noRuns")}
        onRetry={() => void history.refresh()}
      >
        <thead>
          <tr>
            <th>{t("plugins.event")}</th>
            <th>{t("common.status")}</th>
            <th>{t("plugins.updated")}</th>
          </tr>
        </thead>
        <tbody>
          {history.items.map((run) => (
            <tr key={run.id}>
              <td>
                <strong>{run.type}</strong>
                <span className="row-id">{run.event_id}</span>
                <span className="row-description">
                  {t("common.server")}: {run.server_id}
                </span>
                <span className="row-description">
                  {new Date(run.created_at * 1000).toLocaleString(locale)}
                </span>
              </td>
              <td>
                <PluginStatus state={run.state} />
                <span className="row-description">
                  {t("plugins.attempts", { attempts: run.attempts })}
                </span>
                {run.error && <InlineMessage>{run.error}</InlineMessage>}
                {run.state === "failed" &&
                  (run.can_retry && plugin.state === "enabled" ? (
                    <Button
                      size="small"
                      disabled={busy}
                      onClick={() =>
                        void perform(async () => {
                          await retryPluginRun(id, run);
                          await history.refresh();
                        })
                      }
                    >
                      {t("common.retry")}
                    </Button>
                  ) : (
                    <span className="row-description">
                      {t(
                        plugin.state === "enabled"
                          ? "plugins.staleRun"
                          : "plugins.enableToRetry",
                      )}
                    </span>
                  ))}
                {run.state === "uncertain" && (
                  <div className="form-stack form-stack-compact">
                    <InlineMessage tone="warning">
                      {t("plugins.verifyDelivery")}
                    </InlineMessage>
                    <Button
                      size="small"
                      disabled={busy}
                      onClick={() => void resolve(run, true)}
                    >
                      {t("plugins.markDelivered")}
                    </Button>
                    <Button
                      size="small"
                      disabled={busy}
                      onClick={() => void resolve(run, false)}
                    >
                      {t("plugins.markFailed")}
                    </Button>
                  </div>
                )}
              </td>
              <td>{new Date(run.updated_at * 1000).toLocaleString(locale)}</td>
            </tr>
          ))}
        </tbody>
      </Table>
      <Pagination
        pagination={history.pagination}
        onPageChange={setPage}
        onPageSizeChange={(size) => {
          setPage(1);
          setSize(size);
        }}
        loading={busy || history.loading}
      />
      {confirmation.dialog}
    </>
  );
}
