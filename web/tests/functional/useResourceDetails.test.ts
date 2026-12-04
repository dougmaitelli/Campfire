import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { APIError } from "../../src/api/client";
import { useResourceDetails } from "../../src/hooks/useResourceDetails";

test("switching resource aborts the previous read and ignores its late result", async () => {
  function deferred() {
    let resolve!: (value: string) => void;
    const promise = new Promise<string>((done) => {
      resolve = done;
    });
    return { resolve, promise };
  }
  const old = deferred();
  const next = deferred();
  const first = vi.fn<(signal: AbortSignal) => Promise<string>>(
    () => old.promise,
  );
  const second = () => next.promise;
  const view = renderHook(({ load }) => useResourceDetails(load), {
    initialProps: { load: first as (signal: AbortSignal) => Promise<string> },
  });
  view.rerender({ load: second });
  expect(first.mock.calls[0]?.[0].aborted).toBe(true);
  await act(async () => {
    next.resolve("second");
    await next.promise;
  });
  await act(async () => {
    old.resolve("first");
    await old.promise;
  });
  expect(view.result.current.data).toBe("second");
});

test("a missing resource closes its view instead of polling again", async () => {
  const load = vi.fn(() => Promise.reject(new APIError("Missing", 404)));
  const onMissing = vi.fn();
  renderHook(() => useResourceDetails(load, { onMissing, pollIntervalMs: 1 }));
  await waitFor(() => expect(onMissing).toHaveBeenCalledTimes(1));
  expect(load).toHaveBeenCalledTimes(1);
});

test("transient failures retain data, but permission denial clears it and stops polling until refreshed", async () => {
  vi.useFakeTimers();
  const load = vi
    .fn<() => Promise<string>>()
    .mockResolvedValueOnce("first")
    .mockRejectedValueOnce(new Error("Network unavailable"))
    .mockRejectedValueOnce(new APIError("Access denied", 403))
    .mockResolvedValueOnce("restored");
  const view = renderHook(() =>
    useResourceDetails(load, { pollIntervalMs: 100 }),
  );
  try {
    await act(() => vi.advanceTimersByTimeAsync(0));
    expect(view.result.current.data).toBe("first");
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(view.result.current.data).toBe("first");
    expect(view.result.current.error).toBe("Network unavailable");
    await act(() => vi.advanceTimersByTimeAsync(100));
    expect(view.result.current.data).toBeUndefined();
    expect(view.result.current.error).toBe("Access denied");
    await act(() => vi.advanceTimersByTimeAsync(1000));
    expect(load).toHaveBeenCalledTimes(3);
    await act(async () => {
      view.result.current.refresh();
    });
    expect(view.result.current.data).toBe("restored");
    expect(view.result.current.error).toBeUndefined();
  } finally {
    view.unmount();
    vi.useRealTimers();
  }
});
