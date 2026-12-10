import type { CrashReason } from "../contracts/domains";
export interface CrashRecord {
  id: string;
  container_id: string;
  exited_at: number;
  exit_code: number;
  reason: CrashReason;
  console?: string;
  console_unavailable: boolean;
  console_truncated: boolean;
}
