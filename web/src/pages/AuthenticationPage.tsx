import { MFAChallengeError, startRememberedOIDC } from "../api/auth";
import { AccountLimits } from "../config/policies";
import i18n from "../i18n";
import { useTranslation } from "react-i18next";
import { FormField } from "../components/forms/FormField";
import { CheckboxField } from "../components/forms/CheckboxField";
import { InlineMessage } from "../components/status/InlineMessage";
import { Button, ButtonLink } from "../components/forms/Button";
import { TextInput } from "../components/forms/TextInput";
import { EmailInput } from "../components/forms/EmailInput";
import {
  PasswordInput,
  passwordPolicy,
} from "../components/forms/PasswordInput";
import { useRef, useState, type ComponentProps } from "react";
import { ArrowRight, Eye, EyeOff } from "lucide-react";
import { CampfireMark } from "../components/navigation/CampfireMark";
import { useAuthentication } from "../hooks/useAuthentication";
import { useCurrentRoute } from "../routing/useCurrentPage";
import "./authentication.css";

function oidcErrorKey(code: string | null) {
  switch (code) {
    case "remembered_authentication_unavailable":
      return "authenticationPage.rememberedAuthenticationUnavailable";
    case "recent_authentication_required":
      return "accountMenu.linkRequiresRecentSignIn";
    case "email_required":
      return "email.providerAddressRequired";
    default:
      return "authenticationPage.openidConnectSignInFailedPleaseTryAgainOrContact";
  }
}

function AuthenticationPasswordInput(props: ComponentProps<"input">) {
  const { t } = useTranslation();
  const [visible, setVisible] = useState(false);
  return (
    <div className="authentication-password">
      <TextInput {...props} type={visible ? "text" : "password"} />
      <Button
        type="button"
        iconOnly
        className="authentication-password-toggle"
        aria-label={t(
          visible
            ? "authenticationPage.hidePassword"
            : "authenticationPage.showPassword",
        )}
        aria-pressed={visible}
        disabled={props.disabled}
        onClick={() => setVisible(!visible)}
      >
        {visible ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
      </Button>
    </div>
  );
}

export function AuthenticationPage() {
  const { t } = useTranslation();
  const auth = useAuthentication();
  const route = useCurrentRoute();
  const [username, setUsername] = useState("admin");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [staySignedIn, setStaySignedIn] = useState(false);
  const [secondFactor, setSecondFactor] = useState(false);
  const [recoverMFA, setRecoverMFA] = useState(false);
  const [code, setCode] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef(false);
  const setup = auth.session?.setup_required === true;
  const PasswordControl = setup ? PasswordInput : AuthenticationPasswordInput;
  const localLogin = auth.session?.local_login !== false;
  const showOIDC = !setup && !recoverMFA && auth.session?.oidc_enabled;
  const oidcLabel = showOIDC && (
    <>
      {t("authenticationPage.signInWithOpenIDConnect")}
      <ArrowRight size={18} aria-hidden="true" />
    </>
  );
  const sessionChoice = !setup && (
    <CheckboxField
      name="stay_signed_in"
      autoComplete="off"
      checked={staySignedIn}
      disabled={busy}
      onChange={(event) => setStaySignedIn(event.target.checked)}
    >
      {t("authenticationPage.staySignedIn")}
    </CheckboxField>
  );
  const oidcError = new URLSearchParams(window.location.search).get(
    "oidc_error",
  );
  async function submit(method: "local" | "oidc") {
    if (pending.current) return;
    if (setup && !Object.values(passwordPolicy(password)).every(Boolean)) {
      setError(t("passwordInput.invalid"));
      return;
    }
    if (setup && password !== confirmation) {
      setError(i18n.t("authenticationPage.thePasswordsDoNotMatch"));
      return;
    }
    pending.current = true;
    setBusy(true);
    setError(null);
    try {
      if (method === "oidc") {
        await startRememberedOIDC(route === "notifications");
        return;
      }
      await auth.signIn(
        {
          username,
          password,
          ...(secondFactor || recoverMFA ? { code } : {}),
          ...(!setup && staySignedIn ? { stay_signed_in: true } : {}),
          ...(setup ? { setup_token: token.trim(), email: email.trim() } : {}),
        },
        setup,
      );
      setPassword("");
      setConfirmation("");
      setToken("");
    } catch (cause) {
      if (cause instanceof MFAChallengeError) {
        setSecondFactor(true);
        return;
      }
      setError(
        cause instanceof Error
          ? cause.message
          : i18n.t("authenticationPage.unableToSignIn"),
      );
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <main className="authentication-page">
      <div className="authentication-card">
        <div className="authentication-introduction">
          <div className="authentication-brand">
            <CampfireMark />
            <span>{t("authenticationPage.campfire")}</span>
          </div>
          <div className="authentication-welcome">
            <p className="authentication-headline">
              {t("authenticationPage.aHomeForYourGameServers")}
            </p>
            <p className="authentication-tagline">
              {t("authenticationPage.bringYourServersTogether")}
            </p>
          </div>
        </div>
        <section
          className="authentication-content"
          aria-labelledby="auth-title"
        >
          <h1 id="auth-title">
            {!auth.session
              ? t("authenticationPage.welcomeToCampfire")
              : setup
                ? t("authenticationPage.setUpYourAdministrator")
                : recoverMFA
                  ? t("authenticationPage.recoverySignIn")
                  : t("authenticationPage.signIn")}
          </h1>
          {auth.error ? (
            <>
              <InlineMessage role="alert">{auth.error}</InlineMessage>
              <Button
                onClick={() => {
                  void auth.reload();
                }}
              >
                {t("authenticationPage.retry")}
              </Button>
            </>
          ) : !auth.session ? (
            <p role="status">{t("authenticationPage.connecting")}</p>
          ) : (
            <form
              className="authentication-form"
              onSubmit={(event) => {
                event.preventDefault();
                void submit("local");
              }}
            >
              <p className="authentication-description">
                {setup
                  ? t(
                      "authenticationPage.createTheAdministratorAccountToManageYourGameServers",
                    )
                  : recoverMFA
                    ? t("authenticationPage.recoverMFADescription")
                    : !localLogin && auth.session.oidc_enabled
                      ? t("authenticationPage.useYourOrganizationAccount")
                      : t("authenticationPage.signInToAccessYourGameServers")}
              </p>
              {(error !== null || oidcError) && (
                <InlineMessage role="alert">
                  {error ?? t(oidcErrorKey(oidcError))}
                </InlineMessage>
              )}
              {showOIDC && (
                <>
                  {sessionChoice}
                  {staySignedIn ? (
                    <Button
                      type="button"
                      variant="primary"
                      disabled={busy}
                      onClick={() => void submit("oidc")}
                    >
                      {oidcLabel}
                    </Button>
                  ) : (
                    <ButtonLink
                      variant="primary"
                      href={
                        route === "notifications"
                          ? "/api/v1/auth/oidc/start?inbox=true"
                          : "/api/v1/auth/oidc/start"
                      }
                    >
                      {oidcLabel}
                    </ButtonLink>
                  )}
                </>
              )}
              {showOIDC &&
                (localLogin ? (
                  <div className="authentication-divider">
                    {t("authenticationPage.orUseYourUsername")}
                  </div>
                ) : (
                  <p className="authentication-hint">
                    {t("authenticationPage.continueToIdentityProvider")}
                  </p>
                ))}
              {localLogin && (
                <>
                  {setup && (
                    <FormField
                      label={t("authenticationPage.setupToken")}
                      description={
                        <>
                          <span
                            id="setup-token-help"
                            className="authentication-hint"
                          >
                            {t(
                              "authenticationPage.copyTheOneTimeSetupTokenFromCampfireSStartup",
                            )}
                          </span>
                        </>
                      }
                    >
                      <TextInput
                        type="password"
                        name="setup_token"
                        autoComplete="off"
                        value={token}
                        maxLength={128}
                        required
                        disabled={busy}
                        onChange={(event) => setToken(event.target.value)}
                      />
                    </FormField>
                  )}
                  <FormField label={t("authenticationPage.username")}>
                    <TextInput
                      autoComplete="username"
                      name="username"
                      autoCapitalize="none"
                      spellCheck={false}
                      value={username}
                      minLength={setup ? 3 : 1}
                      maxLength={AccountLimits.UsernameMax}
                      required
                      disabled={busy}
                      onChange={(event) => setUsername(event.target.value)}
                    />
                  </FormField>
                  {setup && (
                    <FormField label={t("email.address")}>
                      <EmailInput
                        name="email"
                        value={email}
                        required
                        disabled={busy}
                        onChange={(event) => setEmail(event.target.value)}
                      />
                    </FormField>
                  )}
                  <FormField label={t("authenticationPage.password")}>
                    <PasswordControl
                      autoComplete={setup ? "new-password" : "current-password"}
                      name="password"
                      value={password}
                      minLength={setup ? AccountLimits.PasswordMin : 1}
                      maxLength={AccountLimits.PasswordMax}
                      required
                      disabled={busy}
                      onChange={(event) => setPassword(event.target.value)}
                    />
                  </FormField>
                  {setup && (
                    <FormField label={t("authenticationPage.confirmPassword")}>
                      <TextInput
                        type="password"
                        autoComplete="new-password"
                        name="confirmation"
                        value={confirmation}
                        minLength={AccountLimits.PasswordMin}
                        maxLength={AccountLimits.PasswordMax}
                        required
                        disabled={busy}
                        onChange={(event) =>
                          setConfirmation(event.target.value)
                        }
                      />
                    </FormField>
                  )}
                  {(secondFactor || recoverMFA) && (
                    <FormField
                      label={t(
                        recoverMFA
                          ? "authenticationPage.recoveryCode"
                          : "mfa.authenticatorCode",
                      )}
                      description={t(
                        recoverMFA
                          ? "authenticationPage.recoveryCodeHelp"
                          : "authenticationPage.authenticatorCodeHelp",
                      )}
                    >
                      <TextInput
                        autoFocus
                        autoComplete="one-time-code"
                        value={code}
                        maxLength={recoverMFA ? 64 : 6}
                        inputMode={recoverMFA ? "text" : "numeric"}
                        pattern={recoverMFA ? undefined : "[0-9]{6}"}
                        required
                        disabled={busy}
                        onChange={(event) => setCode(event.target.value)}
                      />
                    </FormField>
                  )}
                  {!showOIDC && sessionChoice}
                  <Button
                    variant="primary"
                    disabled={busy}
                    loading={busy}
                    loadingLabel={t("authenticationPage.pleaseWait")}
                  >
                    {setup
                      ? t("authenticationPage.createAdministrator")
                      : t("authenticationPage.signIn")}
                    <ArrowRight size={18} aria-hidden="true" />
                  </Button>
                  {!setup && (secondFactor || recoverMFA) && (
                    <button
                      type="button"
                      className="authentication-recovery-link"
                      disabled={busy}
                      onClick={() => {
                        setRecoverMFA(!recoverMFA);
                        setSecondFactor(recoverMFA);
                        setCode("");
                        setError(null);
                      }}
                    >
                      {t(
                        recoverMFA
                          ? "authenticationPage.useAuthenticator"
                          : "authenticationPage.lostAuthenticator",
                      )}
                    </button>
                  )}
                </>
              )}
            </form>
          )}
        </section>
      </div>
    </main>
  );
}
