import { JobType } from "../contracts/domains";
import i18n from "../i18n";
import {
  apiJSON,
  readJSON,
  expectStatus,
  API_REQUEST_TIMEOUT_MS,
} from "./client";
import type { ServerPort } from "./servers";
import { type ServerJob } from "./jobs";

export async function beginTransfer(
  serverID: string,
  targetSparkID: string,
  ports: ServerPort[],
): Promise<ServerJob> {
  const response = await apiJSON(
    `/api/v1/servers/${encodeURIComponent(serverID)}/transfers`,
    { target_spark_id: targetSparkID, ports },
    { method: "POST", signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS) },
  );
  const job = await readJSON<ServerJob | null>(
    await expectStatus(response, 202),
  );
  if (
    !job?.id ||
    job.type !== JobType.Transfer ||
    job.source_server_id !== serverID ||
    job.target_spark_id !== targetSparkID
  )
    throw new Error(i18n.t("serverJobs.unexpectedResponse"));
  return job;
}
