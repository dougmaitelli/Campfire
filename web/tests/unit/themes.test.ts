import { afterEach, expect, test, vi } from "vitest";
import { StorageKey } from "../../src/config/browser";
import { builtIns, defaultTheme } from "../../src/themes/builtins";
import {
  activeTheme,
  initializeTheme,
  selectTheme,
  subscribeTheme,
} from "../../src/themes/theme";

const alternatives = builtIns.filter(({ id }) => id !== defaultTheme);
const first = alternatives[0]!.id;
const second = alternatives[1]!.id;

function sheet(id: string) {
  const href = builtIns.find((theme) => theme.id === id)!.href;
  const link = document.head.querySelector(`link[href="${href}"]`);
  expect(link).not.toBeNull();
  return link!;
}

function loaded(id: string) {
  sheet(id).dispatchEvent(new Event("load"));
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});
test("unknown saved themes fall back; changes sync without writing back", () => {
  localStorage.setItem(StorageKey.Theme, "retired");
  const stop = initializeTheme(vi.fn(), async () => []);
  loaded(defaultTheme);
  const updated = vi.fn();
  const unsubscribe = subscribeTheme(updated);
  try {
    expect(activeTheme()).toBe(defaultTheme);
    selectTheme(first);
    expect(localStorage.getItem(StorageKey.Theme)).toBe("retired");
    loaded(first);
    expect(localStorage.getItem(StorageKey.Theme)).toBe(first);
    window.dispatchEvent(
      new StorageEvent("storage", {
        key: StorageKey.Theme,
        newValue: second,
      }),
    );
    // An older queued event must not undo our later selection.
    expect(activeTheme()).toBe(first);
    expect(updated).toHaveBeenCalledTimes(1);
    localStorage.setItem(StorageKey.Theme, second);
    window.dispatchEvent(
      new StorageEvent("storage", { key: StorageKey.Theme, newValue: first }),
    );
    loaded(second);
    expect(activeTheme()).toBe(second);
    expect(localStorage.getItem(StorageKey.Theme)).toBe(second);
    localStorage.removeItem(StorageKey.Theme);
    window.dispatchEvent(
      new StorageEvent("storage", { key: StorageKey.Theme, newValue: null }),
    );
    loaded(defaultTheme);
    expect(activeTheme()).toBe(defaultTheme);
    expect(updated).toHaveBeenCalledTimes(3);
  } finally {
    unsubscribe();
    stop();
  }
});
test("catalog loading does not override a newer selection and removed files fall back", async () => {
  localStorage.setItem(StorageKey.Theme, "aurora.json");
  const manifest = {
    file: "aurora.json",
    name: "Aurora",
    base: first,
    tokens: { accent: "#abcdef" },
  } as const;
  let finish!: (items: (typeof manifest)[]) => void;
  const load = new Promise<(typeof manifest)[]>((resolve) => {
    finish = resolve;
  });
  const ready = vi.fn();
  let stop = initializeTheme(ready, () => load);
  try {
    expect(document.head.querySelector('link[rel="stylesheet"]')).toBeNull();
    selectTheme(second);
    loaded(second);
    finish([manifest]);
    await load;
    expect(ready).toHaveBeenCalledExactlyOnceWith(true);
    expect(activeTheme()).toBe(second);
    selectTheme("aurora.json");
    loaded(first);
    expect(activeTheme()).toBe("aurora.json");
    expect(localStorage.getItem(StorageKey.Theme)).toBe("aurora.json");
    expect(document.documentElement.dataset.theme).toBe(first);
    expect(document.documentElement.style.getPropertyValue("--accent")).toBe(
      "#abcdef",
    );
    stop();
    stop = initializeTheme(vi.fn(), async () => []);
    await Promise.resolve();
    loaded(defaultTheme);
    expect(activeTheme()).toBe(defaultTheme);
    expect(document.documentElement.style.getPropertyValue("--accent")).toBe(
      "",
    );
  } finally {
    stop();
  }
});

test("only the winning selection is saved, including changes on the same base", async () => {
  const stop = initializeTheme(vi.fn(), async () => [
    { file: "ink.json", name: "Ink", base: second, tokens: { bg: "#112233" } },
  ]);
  try {
    loaded(defaultTheme);
    await Promise.resolve();
    const save = vi.spyOn(Storage.prototype, "setItem");
    selectTheme(first);
    const stale = sheet(first);
    selectTheme(second);
    expect(save).not.toHaveBeenCalled();
    loaded(second);
    stale.dispatchEvent(new Event("load"));
    expect(save).toHaveBeenCalledExactlyOnceWith(StorageKey.Theme, second);

    const base = sheet(second);
    selectTheme("ink.json");
    expect(sheet(second)).toBe(base);
    expect(localStorage.getItem(StorageKey.Theme)).toBe("ink.json");
    selectTheme(second);
    expect(localStorage.getItem(StorageKey.Theme)).toBe(second);
  } finally {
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
  const stop = initializeTheme(vi.fn(), async () => []);
  try {
    loaded(defaultTheme);
    expect(activeTheme()).toBe(defaultTheme);
    selectTheme(second);
    loaded(second);
    expect(activeTheme()).toBe(second);
  } finally {
    stop();
  }
});

test("unavailable saved styles fall back and a failed switch keeps the active sheet", () => {
  localStorage.setItem(StorageKey.Theme, first);
  const ready = vi.fn();
  const stop = initializeTheme(ready, async () => []);
  try {
    sheet(first).dispatchEvent(new Event("error"));
    expect(ready).not.toHaveBeenCalled();
    loaded(defaultTheme);
    selectTheme(first);
    loaded(first);
    const initial = sheet(first);
    selectTheme(second);
    sheet(second).dispatchEvent(new Event("error"));
    expect(localStorage.getItem(StorageKey.Theme)).toBe(first);
    expect(activeTheme()).toBe(first);
    expect(sheet(first)).toBe(initial);
    expect(ready).toHaveBeenCalledExactlyOnceWith(true);
  } finally {
    stop();
  }
});
