import {
  deleteSchedule,
  saveSchedule,
  type Schedule,
  type ScheduleInput,
} from "./activity";
import { APIError } from "./client";

// Wizard-local recovery state. Retrying the original create is safe even if the
// first response was lost: the backend has one initial schedule per server.
export interface InitialBackupAttempt {
  draft?: ScheduleInput;
  schedule?: Schedule;
}

export async function syncInitialBackupSchedule(
  attempt: InitialBackupAttempt,
  desired: ScheduleInput | null,
  signal?: AbortSignal,
) {
  signal?.throwIfAborted();
  if (!attempt.schedule) {
    const recovering = !!attempt.draft;
    if (!attempt.draft && desired) {
      // Never let an unconfirmed create start executing. Once we know its ID,
      // edits, activation and cancellation all target that same schedule.
      attempt.draft = { ...desired, initial_backup: true, enabled: false };
    }
    if (!attempt.draft) return;
    try {
      attempt.schedule = await saveSchedule(attempt.draft);
    } catch (cause) {
      if (
        !recovering &&
        cause instanceof APIError &&
        cause.status >= 400 &&
        cause.status < 500
      )
        delete attempt.draft;
      throw cause;
    }
  }
  signal?.throwIfAborted();
  try {
    if (desired)
      attempt.schedule = await saveSchedule(desired, attempt.schedule);
    else await deleteSchedule(attempt.schedule);
  } catch (cause) {
    if (!(cause instanceof APIError && cause.status === 404)) throw cause;
    delete attempt.schedule;
    delete attempt.draft;
    if (desired) throw cause;
    return;
  }
  delete attempt.draft;
  if (!desired) delete attempt.schedule;
}
