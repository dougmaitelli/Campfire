import { useCallback, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { JobStatus, type JobAction } from "../../contracts/domains";
import {
  listJobs,
  changeJob,
  type ServerJob,
  type JobFilter,
} from "../../api/jobs";
import { usePagination } from "../../hooks/usePagination";
import { usePagedCollection } from "../../hooks/usePagedCollection";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { Table } from "../table/Table";
import { Pagination } from "../table/Pagination";
import { JobRow, JobTableHead } from "./JobRow";
import "./job-list.css";

function needsFastPolling({ status }: ServerJob) {
  return (
    status !== JobStatus.Completed &&
    status !== JobStatus.Cancelled &&
    status !== JobStatus.Failed
  );
}

export function JobList({ filter }: { filter?: JobFilter | undefined }) {
  const { t } = useTranslation();
  const type = filter?.type;
  const status = filter?.status;
  const navigation = usePagination();
  const [poll, setPoll] = useState(30000);
  const load = useCallback(
    async (signal: AbortSignal, page: number) => {
      const result = await listJobs(
        undefined,
        signal,
        page,
        { type, status },
        navigation.pageSize,
      );
      if (!signal.aborted) {
        setPoll(result.items.some(needsFastPolling) ? 2000 : 30000);
      }
      return result;
    },
    [type, status, navigation.pageSize],
  );
  const history = usePagedCollection(load, navigation.page, poll);
  const { items: jobs, loading } = history;
  const [actionError, setError] = useState<string | null>(null);
  const error = actionError ?? history.error;
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  async function change(job: ServerJob, action: JobAction) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setError(null);
    try {
      await changeJob(job.id, action);
      await history.refresh();
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : t("serverJobs.unableToChange"),
      );
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <section
      className="server-jobs"
      aria-label={t("common.jobs")}
      aria-busy={loading}
    >
      {error && jobs.length > 0 && (
        <InlineMessage role="alert">
          {error}
          <Button
            disabled={busy}
            onClick={() => {
              setError(null);
              void history.refresh();
            }}
          >
            {t("common.tryAgain")}
          </Button>
        </InlineMessage>
      )}
      <Table
        className="jobs-table table-stacked"
        aria-label={t("common.jobs")}
        empty={jobs.length === 0}
        loading={loading}
        error={error}
        resource={t("common.jobs")}
        emptyMessage={t("serverJobs.empty")}
        emptyIcon="jobs"
        onRetry={() => void history.refresh()}
      >
        <JobTableHead />
        <tbody>
          {jobs.map((job) => (
            <JobRow
              key={job.id}
              job={job}
              serverID={undefined}
              busy={busy}
              onChange={change}
            />
          ))}
        </tbody>
      </Table>
      <Pagination
        pagination={history.pagination}
        onPageChange={navigation.setPage}
        onPageSizeChange={navigation.setPageSize}
        loading={loading || busy}
      />
    </section>
  );
}
