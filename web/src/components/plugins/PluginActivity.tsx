import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import {
  pluginActivity,
  type PluginRun,
  retryPluginRun,
} from "../../api/plugins";
import { serverActivityURL } from "../../api/serverActivity";
import { ActivityFilterKind } from "../../contracts/domains";
import { usePagedCollection } from "../../hooks/usePagedCollection";
import { usePagination } from "../../hooks/usePagination";
import { formattingLocale } from "../../i18n";
import { Button } from "../forms/Button";
import { operationLabel } from "../servers/operationMessage";
import { InlineMessage } from "../status/InlineMessage";
import { Pagination } from "../table/Pagination";
import { Table } from "../table/Table";
import { PluginStatus } from "./PluginStatus";

export function PluginActivity({
  id,
  busy,
  perform,
}: {
  id: string;
  busy: boolean;
  perform: (action: () => Promise<void>) => Promise<void>;
}) {
  const { t } = useTranslation();
  const navigation = usePagination(`activity_${id}_page`);
  const load = useCallback(
    (signal: AbortSignal, page: number) =>
      pluginActivity(id, signal, page, navigation.pageSize),
    [id, navigation.pageSize],
  );
  const history = usePagedCollection(load, navigation.page);
  const locale = formattingLocale();

  function serverAction(run: PluginRun) {
    if (!run.server_action) return null;
    const outcome = run.server_action_outcome;
    const operationID = outcome === "accepted" && run.operation_id;
    return (
      <span className="row-description">
        {operationLabel(run.server_action)}
        {outcome && " · "}
        {operationID && run.operation_available ? (
          <a
            href={serverActivityURL(
              run.server_id,
              { kind: ActivityFilterKind.Operations },
              `operation:${operationID}`,
            )}
          >
            {t("plugins.serverAction.accepted")}
          </a>
        ) : operationID ? (
          t("plugins.serverAction.unavailable", { id: operationID })
        ) : (
          outcome && t(`plugins.serverAction.${outcome}`)
        )}
      </span>
    );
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
            <th>{t("plugins.trigger")}</th>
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
                {run.notice_outcome && (
                  <span className="row-description">
                    {t(`plugins.notice.${run.notice_outcome}`)}
                  </span>
                )}
                {serverAction(run)}
                {run.error && <InlineMessage>{run.error}</InlineMessage>}
                {run.state === "failed" && run.can_retry && (
                  <Button
                    size="small"
                    disabled={busy}
                    onClick={() =>
                      void perform(async () => {
                        try {
                          await retryPluginRun(id, run);
                        } finally {
                          await history.refresh();
                        }
                      })
                    }
                  >
                    {t("common.retry")}
                  </Button>
                )}
                {run.retry_blocked && run.retry_blocked !== run.error && (
                  <span className="row-description">{run.retry_blocked}</span>
                )}
              </td>
              <td>{new Date(run.updated_at * 1000).toLocaleString(locale)}</td>
            </tr>
          ))}
        </tbody>
      </Table>
      <Pagination
        pagination={history.pagination}
        onPageChange={navigation.setPage}
        onPageSizeChange={navigation.setPageSize}
        loading={busy || history.loading}
      />
    </>
  );
}
