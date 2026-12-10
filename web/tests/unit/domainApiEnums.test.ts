import { afterEach, expect, test, vi } from "vitest";
import {
  activityFilterFromQuery,
  readActivity,
} from "../../src/api/serverActivity";
import { pageFixture } from "../pageFixture";

afterEach(() => vi.restoreAllMocks());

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
