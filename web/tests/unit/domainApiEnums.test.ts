import { afterEach, expect, test, vi } from "vitest";
import { listAudit } from "../../src/api/activity";
import {
  activityFilterFromQuery,
  readActivity,
} from "../../src/api/serverActivity";
import { pageFixture } from "../pageFixture";

afterEach(() => vi.restoreAllMocks());

test.each(["succeeded", "failed", "interrupted"])(
  "SFTP audit records use canonical outcomes: %s",
  async (outcome) => {
    const body = pageFixture([
      {
        id: "sftp-audit",
        user_id: null,
        username: "operator",
        api_token_id: 1,
        action: "server.files.sftp.download",
        target: "server:game",
        outcome,
        status: 200,
        created_at: 1,
      },
    ]);
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    const response = listAudit(new AbortController().signal);
    await expect(response).resolves.toEqual(body);
  },
);

// Boundary fixtures deliberately use raw JSON strings, not enum members.
test.each(["game", "operation", "job", "alert", "notification"])(
  "activity accepts the existing %s wire kind and preserves open-ended states",
  async (kind) => {
    const body = pageFixture([
      {
        key: "entry",
        kind,
        title: "Event",
        state: "provider-specific-state",
        source_available: true,
        created_at: 1,
        notification_count: 0,
      },
    ]);
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(
      readActivity("server", {}, new AbortController().signal),
    ).resolves.toEqual(body);
  },
);

test.each(["game", "operations", "alert", "unknown", "operation"])(
  "activity filter validates URL kind %s",
  (kind) => {
    const filter = activityFilterFromQuery(new URLSearchParams({ kind }));
    expect(filter.kind).toBe(
      ["game", "operations", "alert"].includes(kind) ? kind : "",
    );
  },
);
