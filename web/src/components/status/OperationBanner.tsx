import { useEffect, useEffectEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { InlineMessage } from "./InlineMessage";
import "./operation-banner.css";

export function OperationBanner({
  children,
  tone = "error",
  onDismiss,
}: {
  children: ReactNode;
  tone?: "error" | "info" | "success";
  onDismiss?: (() => void) | undefined;
}) {
  const { t } = useTranslation();
  // A poll can replace the callback without starting another five seconds.
  const expire = useEffectEvent(() => onDismiss?.());
  useEffect(() => {
    if (tone !== "success") return;
    const timer = setTimeout(() => expire(), 5000);
    return () => clearTimeout(timer);
  }, [tone]);

  return (
    <InlineMessage className="operation-feedback" tone={tone}>
      <span>{children}</span>
      {tone !== "success" && onDismiss && (
        <Button
          type="button"
          variant="ghost"
          size="small"
          iconOnly
          aria-label={t("operationMessage.dismiss")}
          onClick={onDismiss}
        >
          <NavigationIcon name="close" />
        </Button>
      )}
    </InlineMessage>
  );
}
