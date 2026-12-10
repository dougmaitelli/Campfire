import i18n from "../i18n";
import { apiJSON, readJSON, expectStatus, API_READ_TIMEOUT_MS } from "./client";
import type { JobType, JobStatus } from "../contracts/domains";
import { type JobAction } from "../contracts/domains";
import { readPage, pageQuery, type Page } from "./pagination";

import type { ServerJob } from "../contracts/jobs";
export type { ServerJob } from "../contracts/jobs";

export interface JobFilter {
  type?: JobType | undefined;
  status?: JobStatus | undefined;
}

export async function listJobs(
  serverID: string | undefined,
  signal: AbortSignal,
  page = 1,
  filter: JobFilter = {},
  pageSize?: number,
): Promise<Page<ServerJob>> {
  const query = pageQuery(page, pageSize);
  if (filter.type) query.set("type", filter.type);
  if (filter.status) query.set("status", filter.status);
  const path = serverID
    ? `/api/v1/servers/${encodeURIComponent(serverID)}/jobs`
    : "/api/v1/jobs";
  return readPage<ServerJob>(`${path}?${query}`, signal);
}

export async function changeJob(
  id: string,
  action: JobAction,
): Promise<ServerJob> {
  const response = await apiJSON(
    `/api/v1/jobs/${encodeURIComponent(id)}/${action}`,
    {},
    { method: "POST", signal: AbortSignal.timeout(API_READ_TIMEOUT_MS) },
  );
  const job = await readJSON<ServerJob | null>(
    await expectStatus(response, 202),
  );
  if (job?.id !== id) throw new Error(i18n.t("serverJobs.unexpectedResponse"));
  return job;
}
