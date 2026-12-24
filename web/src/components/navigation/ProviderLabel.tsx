import { useTranslation } from "react-i18next";
import type { SignInProvider } from "../../api/auth";
import { NavigationIcon } from "./NavigationIcon";

export function ProviderLabel({
  provider: { name, issuer },
  action,
}: {
  provider: SignInProvider;
  action: "start" | "link";
}) {
  const { t } = useTranslation();
  const linking = action === "link";
  const label = t(
    linking
      ? "accountMenu.linkProvider"
      : "authenticationPage.signInWithProvider",
    { name },
  );
  return (
    <>
      {linking && <NavigationIcon name="link" />}
      {issuer ? (
        <span
          className={linking ? "account-provider" : "authentication-provider"}
        >
          <bdi>{label}</bdi> <small dir="ltr">{issuer}</small>
        </span>
      ) : (
        label
      )}
    </>
  );
}
