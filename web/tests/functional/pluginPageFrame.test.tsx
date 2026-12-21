import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import * as pages from "../../src/api/pluginPages";
import { PluginPageFrame } from "../../src/components/plugins/PluginPageFrame";
import * as bridge from "../../src/components/plugins/pluginPageBridge";
import { RequestTimeout } from "../../src/config/policies";

afterEach(() => {
  vi.useRealTimers();
});

test("a missing guest handshake closes the old port and retry opens a fresh document", async () => {
  vi.useFakeTimers();
  const page: pages.PluginPage = {
    id: "news",
    name: "News",
    plugin_id: "club.news",
    plugin_name: "Club",
    location: "sidebar",
    revision: "approved",
  };
  vi.spyOn(pages, "getPluginDocument").mockResolvedValue("<h1>News</h1>");
  const close = vi.fn();
  const connect = vi
    .spyOn(bridge, "connectPluginPage")
    .mockReturnValueOnce(close)
    .mockImplementation((_target, _page, _server, _html, _confirm, ready) => {
      ready();
      return vi.fn();
    });
  await act(async () => {
    render(<PluginPageFrame page={page} />);
  });
  const original = screen.getByTitle("News");
  if (!connect.mock.calls.length) fireEvent.load(original);
  await act(() => vi.advanceTimersByTimeAsync(RequestTimeout.Read));
  expect(screen.getByRole("alert").textContent).toContain("timed out");
  expect(original.isConnected).toBe(false);
  expect(close).toHaveBeenCalledTimes(1);
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: /try again/i }));
  });
  const retry = screen.getByTitle("News");
  if (connect.mock.calls.length === 1) fireEvent.load(retry);
  await act(() => vi.advanceTimersByTimeAsync(RequestTimeout.Read));
  expect(screen.getByTitle("News")).toBe(retry);
  expect(screen.queryByRole("alert")).toBeNull();
});
