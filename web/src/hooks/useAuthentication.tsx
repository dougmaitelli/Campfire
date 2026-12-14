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
  readSession,
  type AuthState,
  type Credentials,
} from "../api/auth";
import { setCSRFToken, API_READ_TIMEOUT_MS } from "../api/client";

interface Authentication {
  session: AuthState | null;
  error: string | null;
  signIn: (credentials: Credentials, setup: boolean) => Promise<void>;
  signOut: () => Promise<void>;
  reload: () => Promise<void>;
}

const AuthenticationContext = createContext<Authentication | null>(null);

export function AuthenticationProvider({ children }: { children: ReactNode }) {
  useTranslation();
  const [session, setSession] = useState<AuthState | null>(null);
  const [error, setError] = useState<string | null>(null);
  const generation = useRef(0);
  const accept = useCallback((next: AuthState | null) => {
    generation.current += 1;
    setCSRFToken(next?.authenticated ? next.csrf_token : "");
    void i18n.changeLanguage(
      resolvePanelLanguage(next?.authenticated ? next.language : undefined),
    );
    setSession(next);
    setError(null);
  }, []);
  const load = useCallback(
    (signal: AbortSignal) => {
      const current = generation.current;
      return readSession(signal)
        .then((next) => {
          if (!signal.aborted && current === generation.current) accept(next);
        })
        .catch((cause: unknown) => {
          const timedOut =
            signal.reason instanceof DOMException &&
            signal.reason.name === "TimeoutError";
          if ((!signal.aborted || timedOut) && current === generation.current)
            setError(
              timedOut
                ? i18n.t(
                    "useAuthentication.theConnectionTimedOutRetryToConnectToCampfire",
                  )
                : cause instanceof Error && !(cause instanceof TypeError)
                  ? cause.message
                  : i18n.t("useAuthentication.signInOptionsUnavailable"),
            );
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
    if (url.searchParams.has("oidc_error")) {
      url.searchParams.delete("oidc_error");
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
    await load(AbortSignal.timeout(API_READ_TIMEOUT_MS));
  }
  return (
    <AuthenticationContext.Provider
      value={{ session, error, signIn, signOut, reload }}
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
