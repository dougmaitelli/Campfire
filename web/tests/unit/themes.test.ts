import { afterEach, expect, test, vi } from "vitest";
import { StorageKey } from "../../src/config/browser";
import {
  activeTheme,
  initializeTheme,
  selectTheme,
  subscribeTheme,
} from "../../src/themes/theme";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});
test("unknown saved themes fall back; changes sync without writing back", () => {
  localStorage.setItem(StorageKey.Theme, "retired");
  const stop = initializeTheme();
  const updated = vi.fn();
  const unsubscribe = subscribeTheme(updated);
  try {
    expect(activeTheme()).toBe("campfire");
    selectTheme("fjord");
    expect(localStorage.getItem(StorageKey.Theme)).toBe("fjord");
    window.dispatchEvent(
      new StorageEvent("storage", {
        key: StorageKey.Theme,
        newValue: "parchment",
      }),
    );
    // An older queued event must not undo our later selection.
    expect(activeTheme()).toBe("fjord");
    expect(updated).toHaveBeenCalledTimes(1);
    localStorage.setItem(StorageKey.Theme, "parchment");
    window.dispatchEvent(
      new StorageEvent("storage", { key: StorageKey.Theme, newValue: "fjord" }),
    );
    expect(activeTheme()).toBe("parchment");
    expect(localStorage.getItem(StorageKey.Theme)).toBe("parchment");
    localStorage.removeItem(StorageKey.Theme);
    window.dispatchEvent(
      new StorageEvent("storage", { key: StorageKey.Theme, newValue: null }),
    );
    expect(activeTheme()).toBe("campfire");
    expect(updated).toHaveBeenCalledTimes(3);
  } finally {
    unsubscribe();
    stop();
  }
});
test("themes remain usable when browser storage is blocked", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  const stop = initializeTheme();
  try {
    expect(activeTheme()).toBe("campfire");
    selectTheme("parchment");
    expect(activeTheme()).toBe("parchment");
  } finally {
    stop();
  }
});
