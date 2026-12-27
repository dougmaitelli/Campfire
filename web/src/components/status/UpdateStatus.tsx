import { useTranslation } from "react-i18next";
import { StatusPill } from "./StatusPill";

interface UpdateCheck {
  checked_at: number;
  available: boolean;
  error?: string | undefined;
}

export function UpdateStatus({ status }: { status: UpdateCheck | undefined }) {
  const { t } = useTranslation();
  if (status?.error)
    return <StatusPill tone="negative">{t("common.checkFailed")}</StatusPill>;
  if (status?.available)
    return (
      <StatusPill tone="pending">{t("common.updateAvailable")}</StatusPill>
    );
  if (status?.checked_at)
    return <StatusPill tone="positive">{t("common.upToDate")}</StatusPill>;
  return <StatusPill>{t("common.neverChecked")}</StatusPill>;
}
