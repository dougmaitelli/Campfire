import type { WorkPhase } from "../contracts/domains";

/** Per-phase measurements. No counter or denominator implies operation success. */
export interface WorkProgress {
  phase: WorkPhase;
  input_bytes: number;
  output_bytes: number;
  input_total?: number;
  entries: number;
  updated_at: string;
}
