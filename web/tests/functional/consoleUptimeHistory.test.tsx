import { act, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { ServerUptimeHistory } from "../../src/components/servers/ServerUptimeHistory";
import { readAvailabilityHistory } from "../../src/api/availabilityHistory";
import { APIError } from "../../src/api/client";
vi.mock("../../src/api/availabilityHistory", () => ({
  readAvailabilityHistory: vi.fn(),
}));

test("console uptime keeps observed coverage on a transient failure and clears it on revocation", async () => {
  vi.useFakeTimers();
  try {
    const points = Array.from({ length: 288 }, (_, i) => ({
      online_seconds: i < 144 ? 300 : 0,
      offline_seconds: i >= 216 ? 300 : 0,
    }));
    vi.mocked(readAvailabilityHistory)
      .mockResolvedValueOnce({ from: 0, to: 86400, interval: 300, points })
      .mockRejectedValueOnce(new Error("Refresh failed"))
      .mockRejectedValueOnce(new APIError("Not found", 404));
    const view = render(<ServerUptimeHistory serverID="private" />);
    await act(async () => {});
    expect(screen.getByText("Online: 50%")).toBeTruthy();
    expect(screen.getByText("Offline: 25%")).toBeTruthy();
    expect(screen.getByText("Unknown: 25%")).toBeTruthy();
    const end = screen.getByRole("img").getAttribute("aria-label");
    await act(async () => vi.advanceTimersByTimeAsync(300000).then(() => {}));
    expect(screen.getByText("Refresh failed")).toBeTruthy();
    expect(screen.getByRole("img").getAttribute("aria-label")).toBe(end);
    await act(async () => vi.advanceTimersByTimeAsync(30000).then(() => {}));
    expect(screen.queryByRole("img")).toBeNull();
    expect(screen.getByText("Not found")).toBeTruthy();
    view.unmount();
  } finally {
    vi.useRealTimers();
  }
});
