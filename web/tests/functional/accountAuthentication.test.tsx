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

const nativeProvider = {
  id: "oidc",
  name: "OpenID Connect",
  linked: false,
  auto_link_email: false,
};

const session = {
  ...authenticatedSession,
  local_login: false,
  login_providers: [{ ...nativeProvider, linked: true }],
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

const provider = {
  id: "example.team-login",
  name: "Team ID",
  issuer: "https://id.example.org/tenant",
  revision: "team-v1_Ax9",
  auto_link_email: false,
  linked: false,
};
const otherProvider = {
  ...provider,
  id: "example.other",
  name: "Other ID",
  revision: "other-v2",
};
const signedOutWithProvider = {
  authenticated: false,
  setup_required: false,
  local_login: true,
  login_providers: [otherProvider, provider],
};

function renderProviderFlow(
  state: { authenticated: boolean },
  response?: Response,
) {
  const request = vi.fn().mockResolvedValueOnce(Response.json(state));
  if (response) request.mockResolvedValueOnce(response);
  vi.stubGlobal("fetch", request);
  render(
    <AuthenticationProvider>
      {state.authenticated ? <Account /> : <AuthenticationPage />}
    </AuthenticationProvider>,
  );
  return request;
}

function stubRedirect(path = "/") {
  const assign = vi.fn();
  vi.stubGlobal(
    "location",
    Object.assign(new URL(path, window.location.href), { assign }),
  );
  return assign;
}

const allProviders = {
  ...signedOutWithProvider,
  login_providers: [nativeProvider, otherProvider, provider],
};

test.each([false, true])(
  "OIDC alongside other providers uses a native link until remember is selected (inbox: %s)",
  async (inbox) => {
    const assign = stubRedirect(inbox ? "/#notifications" : "/");
    const url = "https://organization.example.org/authorize";
    const request = renderProviderFlow(allProviders, Response.json({ url }));
    const oidc = { name: "Sign in with OIDC" };
    expect((await screen.findByRole("link", oidc)).getAttribute("href")).toBe(
      inbox ? "/api/v1/auth/oidc/start?inbox=true" : "/api/v1/auth/oidc/start",
    );
    expect(screen.getByRole("button", { name: /Team ID/ })).toBeTruthy();
    expect(screen.getByText(/link.*existing Campfire account/i)).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: /stay signed in/i }));
    expect(screen.queryByRole("link", oidc)).toBeNull();
    fireEvent.click(screen.getByRole("button", oidc));
    await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
    expect(request).toHaveBeenCalledTimes(2);
    expect(request.mock.calls[1]).toMatchObject([
      "/api/v1/auth/oidc/start",
      { method: "POST", body: JSON.stringify({ stay_signed_in: true, inbox }) },
    ]);
  },
);

test.each([
  [false, true],
  [true, false],
  [true, true],
])(
  "provider sign-in sends the displayed revision and choices (remember: %s, inbox: %s)",
  async (remember, inbox) => {
    const assign = stubRedirect(inbox ? "/#notifications" : "/");
    const url = "https://id.example.org/authorize";
    const request = renderProviderFlow(allProviders, Response.json({ url }));
    const button = await screen.findByRole("button", {
      name: "Sign in with Team ID https://id.example.org/tenant",
    });
    expect(screen.getByText(/link.*existing Campfire account/i)).toBeTruthy();
    const choice = screen.getByRole("checkbox", { name: /stay signed in/i });
    if (remember) fireEvent.click(choice);
    fireEvent.click(button);
    await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
    expect(request.mock.calls[1]).toMatchObject([
      "/api/v1/auth/plugins/example.team-login/start",
      {
        method: "POST",
        credentials: "same-origin",
        body: JSON.stringify({
          revision: provider.revision,
          stay_signed_in: remember,
          inbox,
        }),
      },
    ]);
  },
);

test("sign-in stops if the issuer origin changed after opening the login page", async () => {
  const assign = stubRedirect();
  renderProviderFlow(
    signedOutWithProvider,
    Response.json({ url: "https://new.example.org/authorize" }),
  );
  const button = await screen.findByRole("button", { name: /Team ID/ });
  await act(async () => {
    fireEvent.click(button);
  });
  expect(assign).not.toHaveBeenCalled();
  expect(screen.getByRole("alert").textContent).toMatch(
    /provider sign-in failed/i,
  );
});

test.each([false, true])(
  "broken provider entries do not hide other sign-in options or the account (signed in: %s)",
  async (signedIn) => {
    const state = {
      ...(signedIn ? session : signedOutWithProvider),
      login_providers: [
        null,
        { ...otherProvider, issuer: "not a URL" },
        {
          ...provider,
          id: "example.broken",
          name: "Broken ID",
          issuer: "https://xn--a.example.org",
        },
        {
          ...provider,
          id: "example.legacy",
          name: "Legacy ID",
          revision: undefined,
        },
        provider,
      ],
    };
    renderProviderFlow(state);
    if (signedIn) {
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Account options for oidc-user",
        }),
      );
    } else {
      await screen.findByLabelText("Password");
    }
    expect(screen.getByRole("button", { name: /Team ID/ })).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: /Broken|Legacy|Other ID/ }),
    ).toBeNull();
  },
);

test("setup does not offer provider sign-in", async () => {
  const setup = { ...allProviders, setup_required: true };
  renderProviderFlow(setup);
  await screen.findByLabelText(/Setup token/);
  expect(screen.queryByText(/Sign in with OIDC/)).toBeNull();
  expect(screen.queryByRole("button", { name: /Team ID/ })).toBeNull();
});

test("local recovery hides all providers until returning to the MFA challenge", async () => {
  renderProviderFlow(
    allProviders,
    Response.json({ code: "auth.mfa_required" }, { status: 401 }),
  );
  fireEvent.change(await screen.findByLabelText("Password"), {
    target: { value: "password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Lost your authenticator?" }),
  );
  expect(screen.getByLabelText("Recovery code")).toBeTruthy();
  expect(screen.queryByText(/Sign in with (OIDC|Team ID|Other ID)/)).toBeNull();
  expect(screen.queryByText(/link.*existing Campfire account/i)).toBeNull();
  fireEvent.click(
    screen.getByRole("button", { name: "Use an authenticator code" }),
  );
  expect(screen.getByRole("link", { name: "Sign in with OIDC" })).toBeTruthy();
  expect(screen.getByRole("button", { name: /Team ID/ })).toBeTruthy();
});

test("linking OIDC alongside another provider sends only the session CSRF token", async () => {
  const assign = stubRedirect();
  const url = "https://organization.example.org/link";
  const state = { ...session, login_providers: [nativeProvider, provider] };
  const request = renderProviderFlow(state, Response.json({ url }));
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Account options for oidc-user",
    }),
  );
  expect(screen.getByRole("button", { name: /Link Team ID/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Link OIDC" }));
  await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
  expect(request).toHaveBeenCalledTimes(2);
  const [path, options] = request.mock.calls[1]!;
  expect(path).toBe("/api/v1/auth/oidc/link");
  expect(options.method).toBe("POST");
  expect(options.body).toBeUndefined();
  expect(new Headers(options.headers).get("X-CSRF-Token")).toBe(
    session.csrf_token,
  );
});

test.each([false, true])(
  "only unlinked providers can be linked to your own account (view as: %s)",
  async (preview) => {
    const assign = stubRedirect();
    const url = "https://id.example.org/link";
    const state = {
      ...session,
      login_providers: [
        { ...nativeProvider, linked: !preview },
        { ...otherProvider, linked: true },
        provider,
      ],
      view_as: preview
        ? { admin_user_id: 1, admin_username: "admin", admin_name: "" }
        : undefined,
    };
    const request = renderProviderFlow(state, Response.json({ url }));
    fireEvent.click(
      await screen.findByRole("button", {
        name: "Account options for oidc-user",
      }),
    );
    expect(screen.queryByRole("button", { name: /Link Other ID/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Link OIDC" })).toBeNull();
    if (preview) {
      expect(screen.queryByRole("button", { name: /Link Team ID/ })).toBeNull();
      return;
    }
    fireEvent.click(
      screen.getByRole("button", {
        name: "Link Team ID https://id.example.org/tenant",
      }),
    );
    await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
    expect(request.mock.calls[1]).toMatchObject([
      "/api/v1/auth/plugins/example.team-login/link",
      {
        method: "POST",
        credentials: "same-origin",
        body: JSON.stringify({ revision: provider.revision }),
      },
    ]);
    expect(
      new Headers(request.mock.calls[1]![1].headers).get("X-CSRF-Token"),
    ).toBe(session.csrf_token);
  },
);

test.each([
  [false, "1", /provider sign-in failed/i],
  [true, "1", /could not link/i],
  [true, "recent_authentication_required", /sign out first.*sign in again/i],
  [
    false,
    "remembered_authentication_unavailable",
    /without selecting.*stay signed in/i,
  ],
  [false, "private-detail", /provider sign-in failed/i],
] as const)(
  "provider callback failure (signed in: %s, code: %s) gives safe guidance",
  async (signedIn, code, message) => {
    stubRedirect(`/?provider_error=${code}#notifications`);
    renderProviderFlow(signedIn ? session : signedOutWithProvider);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(message);
    expect(alert.textContent).not.toContain("private-detail");
  },
);

test("OIDC sign-in explains a missing email even with other providers enabled", async () => {
  stubRedirect("/?oidc_error=email_required");
  renderProviderFlow(allProviders);
  expect((await screen.findByRole("alert")).textContent).toBe(
    i18n.t("email.providerAddressRequired"),
  );
});

test("local sign-in clears the provider failure but preserves the notification destination", async () => {
  const original = window.location.href;
  try {
    window.history.replaceState(
      {},
      "",
      "/?provider_error=1&oidc_error=email_required#notifications",
    );
    const state = { ...signedOutWithProvider, login_providers: null };
    renderProviderFlow(state, Response.json(session));
    expect((await screen.findByRole("alert")).textContent).toMatch(
      /provider sign-in failed/i,
    );
    fireEvent.change(await screen.findByLabelText("Password"), {
      target: { value: "password" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    await waitFor(() => expect(window.location.search).toBe(""));
    expect(window.location.hash).toBe("#notifications");
  } finally {
    window.history.replaceState({}, "", original);
  }
});

test.each([
  [false, 401, "plugin.failed", /provider sign-in failed/i],
  [
    true,
    403,
    "auth.recent_authentication_required",
    /sign out first.*sign in again/i,
  ],
  [false, 409, "plugin.failed", /provider sign-in failed/i],
  [true, 409, "plugin.failed", /could not link/i],
] as const)(
  "provider failure preserves the session and hides details (linking: %s, HTTP %s, %s)",
  async (linking, status, code, message) => {
    const assign = stubRedirect();
    const state = linking
      ? { ...session, login_providers: [provider] }
      : signedOutWithProvider;
    const request = renderProviderFlow(
      state,
      Response.json({ error: "private-detail", code }, { status }),
    );
    if (linking)
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Account options for oidc-user",
        }),
      );
    fireEvent.click(await screen.findByRole("button", { name: /Team ID/ }));
    const alert = await screen.findByRole("alert");
    expect(assign).not.toHaveBeenCalled();
    expect(request).toHaveBeenCalledTimes(2);
    expect(alert.textContent).not.toMatch(/private-detail/i);
    expect(alert.textContent).toMatch(message);
    if (linking)
      expect(screen.getByRole("button", { name: "Sign out" })).toBeTruthy();
    else expect(screen.getByLabelText("Password")).toBeTruthy();
  },
);

test.each([false, true])(
  "a changed provider refreshes choices and waits for explicit reselection (linking: %s)",
  async (linking) => {
    const assign = stubRedirect("/#notifications");
    const changed = {
      ...provider,
      issuer: "https://id.example.org/new-tenant",
      revision: "team-v2_By8",
    };
    const state = linking
      ? { ...session, login_providers: [provider] }
      : signedOutWithProvider;
    const refreshed = {
      ...state,
      ...(linking ? { csrf_token: "refreshed-csrf" } : {}),
      login_providers: [changed],
    };
    const url = `${changed.issuer}/authorize`;
    const request = renderProviderFlow(
      state,
      Response.json(
        { code: "plugin.conflict", error: "private-detail", url },
        { status: 409 },
      ),
    )
      .mockResolvedValueOnce(Response.json(refreshed))
      .mockResolvedValueOnce(Response.json({ url }));

    const account = { name: "Account options for oidc-user" };
    const label = linking ? "Link Team ID" : "Sign in with Team ID";
    if (linking) fireEvent.click(await screen.findByRole("button", account));
    else
      fireEvent.click(
        await screen.findByRole("checkbox", { name: /stay signed in/i }),
      );
    const original = { name: `${label} ${provider.issuer}` };
    fireEvent.click(screen.getByRole("button", original));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(/provider.*changed.*choose again/i);
    expect(alert.textContent).not.toContain("private-detail");
    expect(request).toHaveBeenCalledTimes(3);
    expect(request.mock.calls[2]![0]).toBe("/api/v1/auth/session");
    expect(assign).not.toHaveBeenCalled();

    if (linking) fireEvent.click(screen.getByRole("button", account));
    else expect(screen.getByLabelText("Password")).toBeTruthy();
    expect(screen.queryByRole("button", original)).toBeNull();
    fireEvent.click(
      screen.getByRole("button", { name: `${label} ${changed.issuer}` }),
    );
    await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
    expect(assign).toHaveBeenCalledOnce();
    expect(request).toHaveBeenCalledTimes(4);
    const path = `/api/v1/auth/plugins/example.team-login/${linking ? "link" : "start"}`;
    const options = linking ? {} : { stay_signed_in: true, inbox: true };
    for (const [index, revision, csrf] of [
      [1, provider.revision, session.csrf_token],
      [3, changed.revision, "refreshed-csrf"],
    ] as const) {
      const [endpoint, init] = request.mock.calls[index]!;
      expect(endpoint).toBe(path);
      expect(init.method).toBe("POST");
      expect(JSON.parse(init.body)).toEqual({ revision, ...options });
      expect(new Headers(init.headers).get("X-CSRF-Token")).toBe(
        linking ? csrf : null,
      );
    }
  },
);

test("a removed provider disappears without starting another sign-in", async () => {
  const assign = stubRedirect();
  const request = renderProviderFlow(
    signedOutWithProvider,
    Response.json({ code: "plugin.not_found" }, { status: 404 }),
  ).mockResolvedValueOnce(
    Response.json({
      ...signedOutWithProvider,
      login_providers: [nativeProvider],
    }),
  );
  fireEvent.click(await screen.findByRole("button", { name: /Team ID/ }));
  expect((await screen.findByRole("alert")).textContent).toMatch(
    /provider.*changed.*choose again/i,
  );
  expect(screen.queryByRole("button", { name: /Team ID/ })).toBeNull();
  expect(screen.queryByText(/link.*existing Campfire account/i)).toBeNull();
  expect(screen.getByRole("link", { name: "Sign in with OIDC" })).toBeTruthy();
  expect(screen.getByLabelText("Password")).toBeTruthy();
  expect(request).toHaveBeenCalledTimes(3);
  expect(assign).not.toHaveBeenCalled();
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
      vi.fn().mockImplementation(async () =>
        Response.json({
          ...session,
          login_providers: [{ ...nativeProvider, linked }],
        }),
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
        login_providers: [nativeProvider],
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
