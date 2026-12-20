import bundledCron from "cronstrue/i18n";
import i18n, { formattingLocale, matchCatalog } from "../i18n";

// The CommonJS i18n entry can expose the descriptor directly or under `default`.
function descriptor(
  module: typeof bundledCron | { default: typeof bundledCron },
) {
  return "default" in module ? module.default : module;
}
const cronstrue = descriptor(bundledCron);

// cronstrue registers its regional locales with underscores, not BCP 47 hyphens.
const cronLocales = Object.keys(cronstrue.locales).map((tag) =>
  tag.replaceAll("_", "-"),
);

function clockTime(hour: number, minute: number, locale: string) {
  const options = {
    hour: "numeric",
    minute: "2-digit",
    timeZone: "UTC",
  } as const;
  let clock = new Intl.DateTimeFormat(locale, options);
  if (minute === 0 && clock.resolvedOptions().hour12) {
    clock = new Intl.DateTimeFormat(locale, {
      hour: "numeric",
      timeZone: "UTC",
    });
  }
  // Keep compact schedule names while preserving the locale's digits, separators
  // and day-period placement. Cron fields represent wall time, not UTC instants.
  return clock
    .formatToParts(Date.UTC(2000, 0, 1, hour, minute))
    .map(({ type, value }) =>
      type === "dayPeriod"
        ? value.toLocaleLowerCase(locale)
        : type === "literal"
          ? value.trim()
          : value,
    )
    .join("");
}

export function formatCronSchedule(
  expression: string,
  action: string,
  namedAction = false,
): string {
  const normalized = expression.trim().replace(/\s+/g, " ");
  const fallback = () => i18n.t("scheduleNames.recurring", { action });
  if (normalized.split(" ").length !== 5) return fallback();
  try {
    const tag = matchCatalog(i18n.resolvedLanguage, cronLocales);
    const locale = formattingLocale();
    const description = cronstrue.toString(normalized, {
      locale: (tag ?? cronstrue.defaultLocale).replaceAll("-", "_"),
      use24HourTimeFormat: true,
      throwExceptionOnParseError: true,
    });
    // Plugin names are free-form phrases. Append the localized time rather
    // than prefixing them like built-in operations (e.g. "Daily Daily report").
    const daily = !namedAction && /^(\d+) (\d+) \* \* \*$/.exec(normalized);
    if (daily)
      return i18n.t("scheduleNames.daily", {
        action,
        time: clockTime(Number(daily[2]), Number(daily[1]), locale),
      });
    if (!namedAction && normalized === "0 * * * *")
      return i18n.t("scheduleNames.hourly", { action });
    if (!tag) return fallback();
    const localized = description.replace(
      /\b(\d{2}):(\d{2})\b/g,
      (_, h: string, m: string) => clockTime(Number(h), Number(m), locale),
    );
    return i18n.t("scheduleNames.description", {
      action,
      description:
        localized.charAt(0).toLocaleLowerCase(locale) + localized.slice(1),
    });
  } catch {
    // Expressions are incomplete while typing; the server validates on preview.
    return fallback();
  }
}
