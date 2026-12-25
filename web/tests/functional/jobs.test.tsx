import { act, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import jobs from "../../../backend/internal/campfire/api/testdata/jobs.json";
import { JobsPage } from "../../src/pages/JobsPage";
import { replaceCurrentRoute } from "../../src/routing/useCurrentPage";
import { pageFixture } from "../pageFixture";

vi.mock("../../src/hooks/useAuthentication", () => ({
  useAuthentication: () => ({ session: null }),
}));

afterEach(() => vi.useRealTimers());

test.each([
  ["running", "completed", "Complete"],
  ["pending", "failed", "Failed"],
  ["cancelling", "cancelled", "Cancelled"],
])(
  "Jobs slows polling after %s → %s without losing the filtered page",
  async (active, status, label) => {
    vi.useFakeTimers();
    replaceCurrentRoute("jobs?type=transfer&page=2&page_size=50");
    const transfer = jobs.find((job) => job.type === "transfer")!;
    let job = { ...transfer, status: active, waiting_for_sparks: [] };
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async () =>
        Response.json(pageFixture([job], 2, 51, 50)),
      );
    render(<JobsPage />);
    await act(() => vi.advanceTimersByTimeAsync(0));
    const table = within(screen.getByRole("table", { name: "Jobs" }));
    expect(
      table.getAllByRole("columnheader").map((cell) => cell.textContent),
    ).toEqual(["Job", "Status", "Created", "Actions"]);
    expect(table.getByText(transfer.source_name)).toBeDefined();

    job = { ...job, status, can_cancel: false };
    fetch.mockClear();
    await act(() => vi.advanceTimersByTimeAsync(1999));
    expect(fetch).not.toHaveBeenCalled();
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(table.getByText(label)).toBeDefined();
    expect(table.queryByRole("button", { name: "Cancel" })).toBeNull();

    job = { ...job, id: "newly-finished" };
    fetch.mockClear();
    await act(() => vi.advanceTimersByTimeAsync(29999));
    expect(fetch).not.toHaveBeenCalled();
    await act(() => vi.advanceTimersByTimeAsync(1));
    const url = new URL(String(fetch.mock.calls[0]?.[0]), location.href);
    expect(url.pathname).toBe("/api/v1/jobs");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      page: "2",
      page_size: "50",
      type: "transfer",
    });
    expect(
      table.getByRole("row", { name: "Transfer newly-finished" }),
    ).toBeDefined();
  },
);
