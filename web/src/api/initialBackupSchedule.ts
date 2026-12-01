import { deleteSchedule, saveSchedule, type ScheduleInput } from "./activity";
import { APIError } from "./client";

// Wizard-local recovery state. Retrying the original create is safe even if the
// first response was lost: the backend has one initial schedule per server.
export interface InitialBackupAttempt {
  draft?: ScheduleInput;
  id?: string;
}

export async function syncInitialBackupSchedule(
  attempt: InitialBackupAttempt,
  desired: ScheduleInput | null,
) {
  if (!desired && !attempt.draft && !attempt.id) return;
  if (!attempt.id) {
    const recovering = !!attempt.draft;
    if (!attempt.draft && desired) {
      // Never let an unconfirmed create start executing. Once we know its ID,
      // edits, activation and cancellation all target that same schedule.
      attempt.draft = { ...desired, initial_backup: true, enabled: false };
    }
    if (!attempt.draft) return;
    try {
      attempt.id = (await saveSchedule(attempt.draft)).id;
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
  try {
    if (desired) await saveSchedule(desired, attempt.id);
    else await deleteSchedule(attempt.id);
  } catch (cause) {
    if (!(cause instanceof APIError && cause.status === 404)) throw cause;
    delete attempt.id;
    delete attempt.draft;
    if (desired) throw cause;
    return;
  }
  delete attempt.draft;
  if (!desired) delete attempt.id;
}
