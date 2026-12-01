import i18n, { formattingLocale } from "../i18n";

export function cpuUsageDivisor(cores: number): number {
  return cores > 0 ? cores : 100;
}

export function formatCPUUsage(value: number, cores: number): string {
  return cores > 0
    ? `${value.toLocaleString(formattingLocale(), { maximumFractionDigits: 1 })}%`
    : i18n.t("resourceReadings.coreCount", {
        value: value.toLocaleString(formattingLocale(), {
          maximumFractionDigits: 2,
        }),
      });
}
