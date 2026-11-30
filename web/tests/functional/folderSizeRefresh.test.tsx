import { act, renderHook } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { manageFiles, type FileEntry } from "../../src/api/files";
import { APIError } from "../../src/api/client";
import { FileKind } from "../../src/contracts/domains";
import { useFolderSizes } from "../../src/components/files/useFolderSizes";
vi.mock("../../src/api/files", () => ({ manageFiles: vi.fn() }));
test("refreshes at expiry while visible, keeps prior totals on failure, and stops on unmount", async () => {
  vi.useFakeTimers();
  let hidden = false;
  const visibility = vi
    .spyOn(document, "hidden", "get")
    .mockImplementation(() => hidden);
  const listed: FileEntry[] = [
    { name: "world", size: 0, kind: FileKind.Directory, modified_at: "" },
  ];
  const request = vi.mocked(manageFiles);
  request.mockResolvedValue({
    server_id: "s",
    path: "/",
    entries: [{ ...listed[0]!, folder_bytes: 7 }],
    refresh_after_ms: 5000,
  });
  const view = renderHook(() => useFolderSizes("s", "/", listed, true));
  try {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(view.result.current.sizes?.folders.get("world")?.folder_bytes).toBe(
      7,
    );
    expect(view.result.current.stale).toBe(false);
    request.mockRejectedValueOnce(new Error("busy"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(request).toHaveBeenCalledTimes(2);
    expect(view.result.current.sizes?.folders.get("world")?.folder_bytes).toBe(
      7,
    );
    expect(view.result.current.stale).toBe(true);
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(120000);
    });
    expect(request).toHaveBeenCalledTimes(2);
    hidden = false;
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(request).toHaveBeenCalledTimes(3);
    expect(view.result.current.stale).toBe(false);
    request.mockRejectedValueOnce(
      new APIError("unsupported", 409, "unsupported_capability"),
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(view.result.current.stale).toBe(true);
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(120000);
    });
    expect(request).toHaveBeenCalledTimes(4);
  } finally {
    view.unmount();
    visibility.mockRestore();
    vi.useRealTimers();
  }
  expect(request.mock.calls.at(-1)?.[2]?.aborted).toBe(true);
});
