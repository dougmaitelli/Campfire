import { useTranslation } from "react-i18next";
import type { Execution } from "../../api/activity";
import { ResourceLink } from "../navigation/ResourceLink";

export function ExecutionTrigger({
  run,
  href,
}: {
  run: Execution;
  href?: string | undefined;
}) {
  const { t } = useTranslation();
  return (
    <>
      <ResourceLink href={href}>
        {run.trigger === "manual"
          ? t("schedulesPage.manual")
          : run.recurring
            ? t("schedulesPage.recurring")
            : t("schedulesPage.oneOff")}
      </ResourceLink>
      {run.retry_of && t("schedulesPage.retry")}
    </>
  );
}
