import { BrowserEvent, StorageKey } from "../config/browser";
import i18n, { resolvePanelLanguage } from "../i18n";
import { useTranslation } from "react-i18next";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import type { ReactNode } from "react";
import {
  authenticate,
  logout,
  ProviderChangedError,
  readSession,
  type AuthState,
  type Credentials,
} from "../api/auth";
import { setCSRFToken, API_READ_TIMEOUT_MS } from "../api/client";

interface Authentication {
  session: AuthState | null;
  error: string | null;
  signIn: (credentials: Credentials, setup: boolean) => Promise<void>;
  runProviderAction: (action: () => Promise<void>) => Promise<void>;
  signOut: () => Promise<void>;
  reload: () => Promise<boolean>;
}

const AuthenticationContext = createContext<Authentication | null>(null);

export function AuthenticationProvider({ children }: { children: ReactNode }) {
  useTranslation();
  const [session, setSession] = useState<AuthState | null>(null);
  const [error, setError] = useState<string | null>(null);
  const generation = useRef(0);
  const latestRead = useRef<AbortSignal | null>(null);
  const accept = useCallback((next: AuthState | null) => {
    generation.current += 1;
    latestRead.current = null;
    setCSRFToken(next?.authenticated ? next.csrf_token : "");
    void i18n.changeLanguage(
      resolvePanelLanguage(next?.authenticated ? next.language : undefined),
    );
    setSession(next);
    setError(null);
  }, []);
  const load = useCallback(
    (signal: AbortSignal) => {
      // Consecutive provider changes can start a newer read before the first
      // returns. Only the latest read may replace the current session.
      latestRead.current = signal;
      return readSession(signal)
        .then((next) => {
          if (signal.aborted || latestRead.current !== signal) return false;
          accept(next);
          return next.authenticated;
        })
        .catch((cause: unknown) => {
          const timedOut =
            signal.reason instanceof DOMException &&
            signal.reason.name === "TimeoutError";
          if ((signal.aborted && !timedOut) || latestRead.current !== signal)
            return false;
          // A provider edit can revoke this browser. Until Retry confirms the
          // session, discard the old principal and CSRF token, not the cookie.
          accept(null);
          setError(
            timedOut
              ? i18n.t(
                  "useAuthentication.theConnectionTimedOutRetryToConnectToCampfire",
                )
              : cause instanceof Error && !(cause instanceof TypeError)
                ? cause.message
                : i18n.t("useAuthentication.signInOptionsUnavailable"),
          );
          return false;
        });
    },
    [accept],
  );
  useEffect(() => {
    const controller = new AbortController();
    const expired = () => {
      accept(null);
      void load(AbortSignal.timeout(API_READ_TIMEOUT_MS));
    };
    window.addEventListener(BrowserEvent.Unauthenticated, expired);
    function viewAsChanged(event: StorageEvent) {
      if (event.key === StorageKey.ViewAsChanged) window.location.reload();
    }
    window.addEventListener("storage", viewAsChanged);
    void load(
      AbortSignal.any([
        controller.signal,
        AbortSignal.timeout(API_READ_TIMEOUT_MS),
      ]),
    );
    return () => {
      controller.abort();
      window.removeEventListener(BrowserEvent.Unauthenticated, expired);
      window.removeEventListener("storage", viewAsChanged);
    };
  }, [accept, load]);
  async function signIn(credentials: Credentials, setup: boolean) {
    const next = await authenticate(credentials, setup);
    const url = new URL(window.location.href);
    if (
      url.searchParams.has("oidc_error") ||
      url.searchParams.has("provider_error")
    ) {
      url.searchParams.delete("oidc_error");
      url.searchParams.delete("provider_error");
      window.history.replaceState(window.history.state, "", url);
    }
    accept(next);
  }
  async function signOut() {
    const current = generation.current;
    await logout();
    // An expired logout can trigger session discovery and a new login while
    // the old installation is still unsubscribing from push.
    if (current !== generation.current) return;
    accept(null);
    await load(AbortSignal.timeout(API_READ_TIMEOUT_MS));
  }
  async function reload() {
    setError(null);
    return load(AbortSignal.timeout(API_READ_TIMEOUT_MS));
  }
  async function runProviderAction(action: () => Promise<void>) {
    const current = generation.current;
    try {
      await action();
    } catch (cause) {
      // Refresh the choices, never replay consent against a new revision.
      if (
        cause instanceof ProviderChangedError &&
        current === generation.current
      )
        await reload();
      throw cause;
    }
  }
  return (
    <AuthenticationContext.Provider
      value={{ session, error, signIn, signOut, reload, runProviderAction }}
    >
      {children}
    </AuthenticationContext.Provider>
  );
}

export function useAuthentication(): Authentication {
  const value = useContext(AuthenticationContext);
  if (!value)
    throw new Error(
      i18n.t("useAuthentication.authenticationProviderIsMissing"),
    );
  return value;
}
