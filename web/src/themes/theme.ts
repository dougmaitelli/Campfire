import { StorageKey } from "../config/browser";
import {
  builtIns,
  readThemeCatalog,
  type InstalledTheme,
  type ThemeKey,
} from "./catalog";

const fallback = "campfire";
const listeners = new Set<() => void>();
let installed: readonly InstalledTheme[] = [];
let preference: string = fallback;
let active: ThemeKey = fallback;
let overrides: Record<string, string> = {};
export const activeTheme = () => active;
const catalogListeners = new Set<() => void>();
let status: "loading" | "ready" | "failed" = "loading";
export const catalogStatus = () => status;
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
let requestCatalog: (() => void) | undefined;
export function retryThemeCatalog() {
  if (status === "failed") requestCatalog?.();
}
export const installedThemes = () => installed;
export function subscribeTheme(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
function apply() {
  const custom = installed.find((t) => t.file === preference);
  const base =
    custom?.base ?? builtIns.find((t) => t === preference) ?? fallback;
  active = custom?.file ?? base;
  const root = document.documentElement;
  for (const key of Object.keys(overrides))
    root.style.removeProperty(`--${key}`);
  root.dataset.theme = base;
  overrides = custom?.tokens ?? {};
  for (const [k, v] of Object.entries(overrides))
    root.style.setProperty(`--${k}`, v);
  const background = getComputedStyle(root).getPropertyValue("--bg").trim();
  if (background)
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute("content", background);
  for (const listener of listeners) listener();
}
export function selectTheme(theme: ThemeKey) {
  preference = theme;
  apply();
  try {
    localStorage.setItem(StorageKey.Theme, theme);
  } catch {
    /* Storage is optional. */
  }
}
function storedTheme() {
  try {
    return localStorage.getItem(StorageKey.Theme) ?? fallback;
  } catch {
    return undefined;
  }
}
export function initializeTheme(
  load: typeof readThemeCatalog = readThemeCatalog,
) {
  const controller = new AbortController();
  installed = [];
  preference = storedTheme() ?? fallback;
  apply();
  // Do not delay the application or overwrite a newer user choice while discovering files.
  requestCatalog = () => {
    setStatus("loading");
    void load(AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]))
      .then((items) => {
        if (!controller.signal.aborted) {
          installed = items;
          apply();
          setStatus("ready");
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) setStatus("failed");
      });
  };
  requestCatalog();
  window.addEventListener("online", retryThemeCatalog);
  const sync = (event: StorageEvent) => {
    if (event.key !== StorageKey.Theme && event.key !== null) return;
    const current = storedTheme();
    if (current !== undefined && current !== preference) {
      preference = current;
      apply();
    }
  };
  window.addEventListener("storage", sync);
  return () => {
    controller.abort();
    requestCatalog = undefined;
    window.removeEventListener("online", retryThemeCatalog);
    window.removeEventListener("storage", sync);
  };
}
