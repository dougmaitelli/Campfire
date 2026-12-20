import { beforeEach, expect, test, vi } from "vitest";
import {
  saveSchedule,
  deleteSchedule,
  type ScheduleInput,
  type Schedule,
} from "../../src/api/activity";
import {
  syncInitialBackupSchedule,
  type InitialBackupAttempt,
} from "../../src/api/initialBackupSchedule";
import { APIError } from "../../src/api/client";
import { ScheduleAction } from "../../src/contracts/domains";

vi.mock("../../src/api/activity", () => ({
  saveSchedule: vi.fn(),
  deleteSchedule: vi.fn(),
}));
beforeEach(() => vi.resetAllMocks());
const initial: ScheduleInput = {
  server_id: "server",
  name: "Backup",
  action: ScheduleAction.Backup,
  command: "",
  cron_expression: "0 2 * * *",
  time_zone: "UTC",
  enabled: true,
  only_when_running: false,
};

test.each(["activate", "remove"])(
  "lost acknowledgement then intervening edit blocks %s without adopting a revision",
  async (change) => {
    const attempt: InitialBackupAttempt = {};
    const conflict = new APIError("Schedule changed", 412);
    vi.mocked(saveSchedule)
      .mockRejectedValueOnce(new Error("lost acknowledgement"))
      .mockRejectedValueOnce(conflict);
    await expect(syncInitialBackupSchedule(attempt, initial)).rejects.toThrow(
      "lost acknowledgement",
    );
    const desired = change === "remove" ? null : { ...initial, name: "New" };
    await expect(syncInitialBackupSchedule(attempt, desired)).rejects.toBe(
      conflict,
    );
    expect(saveSchedule).toHaveBeenCalledTimes(2);
    expect(saveSchedule).toHaveBeenLastCalledWith({
      ...initial,
      enabled: false,
      initial_backup: true,
    });
    expect(attempt.schedule).toBeUndefined();
    expect(deleteSchedule).not.toHaveBeenCalled();
  },
);

test.each(["remove", "edit"])(
  "lost create acknowledgement followed by %s resolves the original schedule",
  async (change) => {
    const attempt: InitialBackupAttempt = {};
    const records = new Map<string, Schedule>();
    let dropAck = true;
    vi.mocked(saveSchedule).mockImplementation(async (input, current) => {
      const key = current?.id ?? "initial-id";
      const original = records.get(key);
      if (!current && original) {
        expect(input).toMatchObject({
          cron_expression: original.cron_expression,
          enabled: false,
          initial_backup: true,
        });
        return original;
      }
      if (original) expect(current?.revision).toBe(original.revision);
      const row = {
        ...input,
        id: key,
        revision: (original?.revision ?? 0) + 1,
        created_at: 1,
        run_as_user_id: 1,
        username: "operator",
        next_run_at: 42,
      };
      records.set(key, row);
      if (dropAck) {
        dropAck = false;
        throw new Error("lost acknowledgement");
      }
      return row;
    });
    vi.mocked(deleteSchedule).mockImplementation(async ({ id, revision }) => {
      expect(records.get(id)?.revision).toBe(revision);
      expect(records.delete(id)).toBe(true);
    });
    await expect(syncInitialBackupSchedule(attempt, initial)).rejects.toThrow(
      "lost acknowledgement",
    );
    expect(records.get("initial-id")?.enabled).toBe(false);
    await syncInitialBackupSchedule(
      attempt,
      change === "remove" ? null : { ...initial, cron_expression: "0 5 * * *" },
    );
    if (change === "remove") {
      expect(records.size).toBe(0);
      expect(deleteSchedule).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ id: "initial-id", revision: 1 }),
      );
    } else {
      expect(records.size).toBe(1);
      expect(records.get("initial-id")).toMatchObject({
        enabled: true,
        cron_expression: "0 5 * * *",
      });
    }
  },
);
