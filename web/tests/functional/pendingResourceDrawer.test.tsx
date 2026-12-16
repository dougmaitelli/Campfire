import { act, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { ServerDetailsDrawer } from "../../src/drawers/ServerDetailsDrawer";
vi.mock("../../src/drawers/ResourceDetailsDrawer", () => ({
  ResourceDetailsDrawer: ({ children }: { children: React.ReactNode }) => (
    <>{children}</>
  ),
}));
vi.mock("../../src/routing/useResourceLinks", () => ({
  useResourceLinks: () => ({ spark: () => undefined, ember: () => undefined }),
}));

test("details keep polling unknown and different readings until all limits are confirmed", async () => {
  vi.useFakeTimers();
  const server = {
    id: "game",
    name: "Game",
    description: "",
    spark_id: "node",
    spark_name: "Node",
    ember_id: "ember",
    ember_name: "Ember",
    image: "game:latest",
    ports: [],
    variables: {},
    cpu_limit: 1,
    memory_mb: 4096,
    disk_mb: 0,
    ember_hash: "hash",
    deployment_revision: "deployment",
    ember_update_available: false,
    owner_user_id: 1,
    permissions: [],
    game_address: "",
    status: "running",
    created_at: "2026-01-01",
  };
  let reads = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      if (!String(input).endsWith("/status")) return Response.json(server);
      ++reads;
      if (reads === 2) throw new Error("offline");
      return Response.json({
        server_id: "game",
        state: "running",
        ready: true,
        busy: false,
        file_system_busy: false,
        disk_quota_enforced: false,
        running_resources:
          reads === 3
            ? undefined
            : {
                ports: [],
                cpu_limit: 1,
                memory_mb: 4096,
                ...(reads === 1 ? {} : { disk_mb: reads === 4 ? 16 : 0 }),
              },
      });
    }),
  );
  try {
    render(<ServerDetailsDrawer id="game" title="Game" onClose={() => {}} />);
    await act(() => vi.advanceTimersByTimeAsync(0));
    const disk = screen.getByText("Disk").nextElementSibling;
    expect(disk?.textContent).toBe("Current: Unknown→Saved: Unlimited");
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(
      screen.getByText(/current resource values are unavailable/i),
    ).toBeDefined();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(
      screen.getByText(/current resource values are unavailable/i),
    ).toBeDefined();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(disk?.textContent).toBe("Current: 16 MiB→Saved: Unlimited");
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(disk?.textContent).toBe("Unlimited");
    expect(screen.queryByText(/unavailable/i)).toBeNull();
    expect(screen.getByText("4 GiB")).toBeDefined();
    await act(() => vi.advanceTimersByTimeAsync(15000));
    expect(reads).toBe(5);
  } finally {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  }
});
