import { StorageKey } from "../config/browser";

export const themes = ["campfire", "parchment", "fjord"] as const;
export type Theme = (typeof themes)[number];
const fallback: Theme = "campfire";
const listeners = new Set<() => void>();

function resolve(value: string | null | undefined): Theme {
  return themes.find((theme) => theme === value) ?? fallback;
}
export function activeTheme(): Theme {
  return resolve(document.documentElement.dataset.theme);
}
export function subscribeTheme(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
function apply(theme: Theme) {
  document.documentElement.dataset.theme = theme;
  const background = getComputedStyle(document.documentElement)
    .getPropertyValue("--bg")
    .trim();
  if (background)
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute("content", background);
  for (const listener of listeners) listener();
}
export function selectTheme(theme: Theme) {
  apply(theme);
  try {
    localStorage.setItem(StorageKey.Theme, theme);
  } catch {
    /* Storage is optional in private or restricted browsers. */
  }
}
function storedTheme(): Theme | undefined {
  try {
    return resolve(localStorage.getItem(StorageKey.Theme));
  } catch {
    return undefined;
  }
}
export function initializeTheme() {
  apply(storedTheme() ?? fallback);
  const sync = (event: StorageEvent) => {
    if (event.key !== StorageKey.Theme && event.key !== null) return;
    // Events are queued; a subsequent local or remote write may already have won.
    const current = storedTheme();
    if (current !== undefined && current !== activeTheme()) apply(current);
  };
  window.addEventListener("storage", sync);
  return () => window.removeEventListener("storage", sync);
}
