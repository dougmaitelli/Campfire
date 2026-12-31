import { useTranslation } from "react-i18next";
import { resourceUtilization, UTILIZATION_THRESHOLDS } from "./utilization";
import { ProgressBar } from "../status/ProgressBar";
import "./resource-meter.css";

export function ResourceMeter({
  label,
  used,
  allocated,
  warningAt = UTILIZATION_THRESHOLDS.warning,
  criticalAt = UTILIZATION_THRESHOLDS.critical,
}: {
  label: string;
  used: number | null;
  allocated: number;
  warningAt?: number;
  criticalAt?: number;
}) {
  const { t } = useTranslation();
  const { ratio, tone, title } = resourceUtilization(
    used,
    allocated,
    warningAt,
    criticalAt,
  );
  if (ratio === null) return null;
  return (
    <ProgressBar
      as="meter"
      className={`resource-meter resource-meter-${tone}`}
      min={0}
      max={1}
      low={warningAt}
      high={criticalAt}
      optimum={0}
      value={Math.min(ratio, 1)}
      aria-label={t("resourceMeter.usageAgainstAllocation", { label: label })}
      aria-valuetext={title}
      title={title}
    />
  );
}
