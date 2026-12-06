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

// Match exact BCP 47 variants before falling back to a parent or the base
// language's likely region.
export function matchCatalog(
  preference?: string,
  available = supportedLanguages,
) {
  if (!preference) return undefined;
  let locale: Intl.Locale;
  try {
    locale = new Intl.Locale(preference);
  } catch {
    return undefined;
  }
  const stem = [locale.language, locale.script].filter(Boolean).join("-");
  let key = locale.baseName;
  while (key) {
    if (available.includes(key)) return key;
    if (key === stem && locale.script) {
      const region = locale.region ?? locale.maximize().region;
      const candidate = `${locale.language}-${region}`;
      if (
        available.includes(candidate) &&
        new Intl.Locale(candidate).maximize().script === locale.script
      )
        return candidate;
    }
    const i = key.lastIndexOf("-");
    if (i < 0) break;
    key = key.slice(0, i);
  }
  const region = new Intl.Locale(stem).maximize().region;
  const likely = `${stem}-${region}`;
  return region && available.includes(likely) ? likely : undefined;
}

export function resolvePanelLanguage(accountLanguage?: string) {
  const preferences = navigator.languages.length
    ? navigator.languages
    : [navigator.language];
  for (const preference of [accountLanguage, ...preferences]) {
    const tag = matchCatalog(preference);
    if (tag) return tag;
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
  if (new Intl.Locale(language).region) return language;
  return (
    navigator.languages.find(
      (tag) => tag.toLowerCase().split("-")[0] === language,
    ) ?? language
  );
}

export default i18n;
