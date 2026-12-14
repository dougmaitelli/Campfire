import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { AccountMenu } from "../../src/components/navigation/AccountMenu";
import { Sidebar } from "../../src/components/navigation/Sidebar";
import { navigation } from "../../src/routing/navigation";
import {
  AuthenticationProvider,
  useAuthentication,
} from "../../src/hooks/useAuthentication";
import { AuthenticationPage } from "../../src/pages/AuthenticationPage";
import i18n from "../../src/i18n";
import { authenticatedSession } from "../fixtures";

const session = {
  ...authenticatedSession,
  local_login: false,
  oidc_enabled: true,
  oidc_linked: true,
  username: "oidc-user",
  name: "",
  csrf_token: "oidc-csrf",
};

function Account() {
  const auth = useAuthentication();
  return auth.session?.authenticated ? <AccountMenu /> : <p>Signed out</p>;
}

afterEach(() => vi.unstubAllGlobals());

test("login explains a connection failure and Retry loads the sign-in options", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockRejectedValueOnce(
        new TypeError("NetworkError when attempting to fetch resource."),
      )
      .mockResolvedValueOnce(
        Response.json({
          authenticated: false,
          setup_required: false,
          local_login: true,
          oidc_enabled: false,
          oidc_linked: false,
        }),
      ),
  );
  render(
    <AuthenticationProvider>
      <AuthenticationPage />
    </AuthenticationProvider>,
  );
  expect((await screen.findByRole("alert")).textContent).toBe(
    i18n.t("useAuthentication.signInOptionsUnavailable"),
  );
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByRole("button", { name: "Sign in" })).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
});

test("an expired OIDC linking attempt tells the signed-in user how to retry", async () => {
  const originalURL = window.location.href;
  try {
    window.history.replaceState(
      {},
      "",
      "/?oidc_error=recent_authentication_required",
    );
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json(session)),
    );
    render(
      <AuthenticationProvider>
        <Account />
      </AuthenticationProvider>,
    );
    expect((await screen.findByRole("alert")).textContent).toMatch(
      /sign out first.*sign in again/i,
    );
  } finally {
    window.history.replaceState({}, "", originalURL);
  }
});

test.each([true, false])(
  "only unlinked accounts see Link OIDC (linked: %s)",
  async (linked) => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockImplementation(async () =>
          Response.json({ ...session, oidc_linked: linked }),
        ),
    );
    render(
      <AuthenticationProvider>
        <Account />
      </AuthenticationProvider>,
    );
    fireEvent.click(
      await screen.findByRole("button", {
        name: "Account options for oidc-user",
      }),
    );
    expect(screen.queryByRole("button", { name: /Link OIDC/i }) !== null).toBe(
      !linked,
    );
  },
);

test.each(["v1.2.3", "dev-1234567890abcdef", undefined])(
  "sidebar displays the running version when available (%s)",
  async (version) => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockImplementation(async () => Response.json({ ...session, version })),
    );
    render(
      <AuthenticationProvider>
        <Sidebar page={navigation[0]!} />
      </AuthenticationProvider>,
    );
    await screen.findByRole("button", {
      name: "Account options for oidc-user",
    });
    const label = document.querySelector(".brand-version");
    if (version) {
      expect(label?.textContent).toBe(
        version.startsWith("dev-") ? "dev-12345678…" : version,
      );
      expect(label?.getAttribute("title")).toBe(version);
    } else {
      expect(label).toBeNull();
    }
  },
);

test("expired logout finishing push cleanup does not replace a newer login", async () => {
  let finish!: (value: boolean) => void;
  const cleanup = new Promise<boolean>((resolve) => {
    finish = resolve;
  });
  const unsubscribe = vi.fn(() => cleanup);
  const registration = {
    pushManager: { getSubscription: async () => ({ unsubscribe }) },
  };
  const previous = Object.getOwnPropertyDescriptor(navigator, "serviceWorker");
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: { getRegistration: async () => registration },
  });

  function LoginGate() {
    return useAuthentication().session?.authenticated ? (
      <AccountMenu />
    ) : (
      <AuthenticationPage />
    );
  }

  try {
    const signedOut = {
      authenticated: false,
      setup_required: false,
      local_login: true,
      oidc_enabled: false,
      oidc_linked: false,
    };
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValueOnce(Response.json(session))
        .mockResolvedValueOnce(new Response(null, { status: 401 }))
        .mockResolvedValueOnce(Response.json(signedOut))
        .mockResolvedValueOnce(Response.json(authenticatedSession))
        .mockImplementation(async () => Response.json(signedOut)),
    );
    render(
      <AuthenticationProvider>
        <LoginGate />
      </AuthenticationProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    fireEvent.change(await screen.findByLabelText("Password"), {
      target: { value: "new sign-in password" },
    });
    expect(unsubscribe).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    const account = { name: "Account options for Friend" };
    await screen.findByRole("button", account);
    await act(async () => {
      finish(true);
      await cleanup;
    });
    expect(screen.getByRole("button", account)).toBeTruthy();
  } finally {
    finish(true);
    if (previous) Object.defineProperty(navigator, "serviceWorker", previous);
    else Reflect.deleteProperty(navigator, "serviceWorker");
  }
});

test("OIDC logout sends the session CSRF token and leaves the app signed out", async () => {
  const fetchMock = vi
    .fn()
    .mockResolvedValueOnce(Response.json(session))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(
      Response.json({
        authenticated: false,
        setup_required: false,
        local_login: false,
        oidc_enabled: true,
        oidc_linked: false,
      }),
    );
  vi.stubGlobal("fetch", fetchMock);
  render(
    <AuthenticationProvider>
      <Account />
    </AuthenticationProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
  await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3));
  expect(fetchMock.mock.calls[1]![0]).toBe("/api/v1/auth/logout");
  const options = fetchMock.mock.calls[1]![1] as RequestInit;
  expect(options.method).toBe("POST");
  expect(new Headers(options.headers).get("X-CSRF-Token")).toBe("oidc-csrf");
  expect(await screen.findByText("Signed out")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull();
});
