import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { API_READ_TIMEOUT_MS, apiFetch, readJSON } from "../../src/api/client";
import { useCollection } from "../../src/hooks/useCollection";
import { usePagedCollection } from "../../src/hooks/usePagedCollection";

async function read(signal: AbortSignal) {
  return readJSON<{ id: string }[]>(await apiFetch("/items", { signal }));
}

function stallUntilAborted() {
  const deadline = new AbortController();
  const timeout = vi
    .spyOn(AbortSignal, "timeout")
    .mockReturnValue(deadline.signal);
  const requests: AbortSignal[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>((_, options) => {
    const signal = options!.signal!;
    requests.push(signal);
    return new Promise<Response>((_, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), {
        once: true,
      });
    });
  });
  vi.stubGlobal("fetch", fetch);
  return { deadline, timeout, requests, fetch };
}

afterEach(() => {
  vi.useRealTimers();
});

test("a timed out collection read reports the connection error and resumes polling", async () => {
  vi.useFakeTimers();
  const { deadline, timeout, requests, fetch } = stallUntilAborted();
  const { result } = renderHook(() => useCollection(read, 2000));
  expect(timeout).toHaveBeenCalledWith(API_READ_TIMEOUT_MS);
  await act(async () =>
    deadline.abort(new DOMException("deadline", "TimeoutError")),
  );
  expect(requests[0]?.aborted).toBe(true);
  expect(result.current.loading).toBe(false);
  expect(result.current.error).toBe("Connection to Campfire interrupted.");
  expect(result.current.canConfirmMissing).toBe(false);
  timeout.mockReturnValue(new AbortController().signal);
  fetch.mockResolvedValueOnce(Response.json([{ id: "back" }]));
  await act(() => vi.advanceTimersByTimeAsync(2000));
  expect(result.current.items).toEqual([{ id: "back" }]);
  expect(result.current.error).toBeNull();
});

test("superseding and unmounting collection reads cancel silently", async () => {
  const { requests, deadline } = stallUntilAborted();
  const { result, unmount } = renderHook(() => useCollection(read));
  await act(async () => {
    void result.current.refresh();
  });
  expect(requests[0]?.aborted).toBe(true);
  expect(requests[1]?.aborted).toBe(false);
  expect(result.current.error).toBeNull();
  expect(result.current.loading).toBe(true);
  unmount();
  expect(requests[1]?.aborted).toBe(true);
  expect(deadline.signal.aborted).toBe(false);
});

test("paged reads compose just one deadline", () => {
  const { timeout, requests } = stallUntilAborted();
  const load = async (signal: AbortSignal) => {
    await read(signal);
    throw new Error("expected cancellation");
  };
  const { unmount } = renderHook(() => usePagedCollection(load, 1));
  expect(timeout).toHaveBeenCalledTimes(1);
  unmount();
  expect(requests[0]?.aborted).toBe(true);
});

test("explicitly unbounded reads still cancel on navigation", () => {
  const { timeout, requests } = stallUntilAborted();
  const { unmount } = renderHook(() => useCollection(read, 0, null));
  expect(timeout).not.toHaveBeenCalled();
  unmount();
  expect(requests[0]?.aborted).toBe(true);
});
