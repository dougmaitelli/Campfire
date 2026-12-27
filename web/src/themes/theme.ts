import { StorageKey } from "../config/browser";
import { builtIns, defaultBuiltIn, defaultTheme } from "./builtins";
import {
  readThemeCatalog,
  type InstalledTheme,
  type ThemeKey,
} from "./catalog";

const listeners = new Set<() => void>();
const catalogListeners = new Set<() => void>();
let installed: readonly InstalledTheme[] = [];
let preference: string = defaultTheme;
let active: ThemeKey = defaultTheme;
let overrides: Record<string, string> = {};
let current: HTMLLinkElement | undefined;
let pending: HTMLLinkElement | undefined;
let onReady: ((loaded: boolean) => void) | undefined;
let status: "loading" | "ready" | "failed" = "loading";
let requestCatalog: (() => void) | undefined;

export const activeTheme = () => active;
export const catalogStatus = () => status;
export const installedThemes = () => installed;

export function subscribeCatalog(listener: () => void) {
  catalogListeners.add(listener);
  return () => {
    catalogListeners.delete(listener);
  };
}
function setStatus(next: typeof status) {
  status = next;
  for (const listener of catalogListeners) listener();
}
export function retryThemeCatalog() {
  if (status === "failed") requestCatalog?.();
}
export function subscribeTheme(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function apply(persist = false) {
  // A saved filename cannot be resolved until the installed catalog arrives.
  // In particular, don't fetch the default sheet on the way to its real base.
  if (preference.endsWith(".json") && status === "loading") {
    pending?.remove();
    pending = undefined;
    return;
  }
  const custom = installed.find((t) => t.file === preference);
  const base =
    builtIns.find(({ id }) => id === (custom?.base ?? preference)) ??
    defaultBuiltIn;
  const next = custom?.file ?? base.id;
  if (pending && pending.getAttribute("href") !== base.href) {
    pending.remove();
    pending = undefined;
  }
  const root = document.documentElement;
  const commit = () => {
    for (const key of Object.keys(overrides))
      root.style.removeProperty(`--${key}`);
    overrides = custom?.tokens ?? {};
    for (const [key, value] of Object.entries(overrides))
      root.style.setProperty(`--${key}`, value);
    root.dataset.theme = base.id;
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute("content", overrides.bg ?? base.background);
    active = next;
    if (persist && next === preference) {
      try {
        localStorage.setItem(StorageKey.Theme, next);
      } catch {
        /* Storage is optional. */
      }
    }
    onReady?.(true);
    onReady = undefined;
    for (const listener of listeners) listener();
  };
  if (current?.getAttribute("href") === base.href) {
    if (active !== next) commit();
    return;
  }

  // Each sheet is scoped to its own data-theme. Keep the old sheet and
  // overrides intact until the replacement loads, even across rapid changes.
  const link = pending ?? document.createElement("link");
  link.onload = () => {
    if (pending !== link) return;
    pending = undefined;
    current?.remove();
    current = link;
    commit();
  };
  link.onerror = () => {
    if (pending !== link) return;
    pending = undefined;
    link.remove();
    if (current) {
      preference = active;
      return;
    }
    if (base.id !== defaultTheme) {
      preference = defaultTheme;
      apply();
    } else {
      onReady?.(false);
      onReady = undefined;
    }
  };
  if (!pending) {
    pending = link;
    link.rel = "stylesheet";
    link.href = base.href;
    document.head.append(link);
  }
}

export function selectTheme(theme: ThemeKey) {
  preference = theme;
  apply(true);
}
function storedTheme() {
  try {
    return localStorage.getItem(StorageKey.Theme) ?? defaultTheme;
  } catch {
    return undefined;
  }
}
export function initializeTheme(
  ready: (loaded: boolean) => void,
  load: typeof readThemeCatalog = readThemeCatalog,
) {
  const controller = new AbortController();
  onReady = ready;
  installed = [];
  preference = storedTheme() ?? defaultTheme;
  requestCatalog = () => {
    setStatus("loading");
    const signal = AbortSignal.any([
      controller.signal,
      AbortSignal.timeout(10000),
    ]);
    void load(signal).then(
      (items) => {
        if (controller.signal.aborted) return;
        installed = items;
        setStatus("ready");
        if (preference.endsWith(".json")) apply();
      },
      () => {
        if (controller.signal.aborted) return;
        setStatus("failed");
        if (preference.endsWith(".json")) apply();
      },
    );
  };
  requestCatalog();
  apply();
  window.addEventListener("online", retryThemeCatalog);
  const sync = (event: StorageEvent) => {
    if (event.key !== StorageKey.Theme && event.key !== null) return;
    const value = storedTheme();
    if (value !== undefined && value !== preference) {
      preference = value;
      apply();
    }
  };
  window.addEventListener("storage", sync);
  return () => {
    controller.abort();
    requestCatalog = undefined;
    pending?.remove();
    pending = undefined;
    current?.remove();
    current = undefined;
    onReady = undefined;
    window.removeEventListener("online", retryThemeCatalog);
    window.removeEventListener("storage", sync);
  };
}
