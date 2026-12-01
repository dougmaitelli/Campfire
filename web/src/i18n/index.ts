import i18n from "i18next";
import { initReactI18next } from "react-i18next";

const modules = import.meta.glob<{ default: Record<string, unknown> }>(
  "./locales/*.json",
  { eager: true },
);
const resources: Record<string, { translation: Record<string, unknown> }> = {};
for (const [path, module] of Object.entries(modules)) {
  const language = path.match(/\/([^/]+)\.json$/)?.[1];
  if (language) resources[language] = { translation: module.default };
}

export const supportedLanguages = Object.keys(resources);

export function resolvePanelLanguage(accountLanguage?: string) {
  const preferences = navigator.languages.length
    ? navigator.languages
    : [navigator.language];
  for (const preference of [accountLanguage, ...preferences]) {
    let tag = preference?.toLowerCase();
    while (tag) {
      if (supportedLanguages.includes(tag)) return tag;
      const boundary = tag.lastIndexOf("-");
      if (boundary < 0) break;
      tag = tag.slice(0, boundary);
    }
  }
  return "en";
}

void i18n.use(initReactI18next).init({
  lng: resolvePanelLanguage(),
  fallbackLng: "en",
  supportedLngs: supportedLanguages,
  resources,
  interpolation: { escapeValue: false },
});

function updateDocumentLanguage() {
  document.documentElement.lang = i18n.resolvedLanguage ?? "en";
}
i18n.on("languageChanged", updateDocumentLanguage);
updateDocumentLanguage();

// Keep regional number/date conventions when the browser offers a variant of the
// active panel language; otherwise use the account language, not the browser default.
export function formattingLocale() {
  const resolved = i18n.resolvedLanguage;
  const language =
    resolved && supportedLanguages.includes(resolved) ? resolved : "en";
  return (
    navigator.languages.find(
      (tag) => tag.toLowerCase().split("-")[0] === language,
    ) ?? language
  );
}

export default i18n;
