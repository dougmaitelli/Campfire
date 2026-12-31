import { expect, expectTypeOf, test, vi } from "vitest";
import { authenticate, logout, readSession } from "../../src/api/auth";
import { saveAccessGrants } from "../../src/api/access";
import { removeMFADevice } from "../../src/api/mfa";
import { authenticatedSession } from "../fixtures";

const credentials = { username: "friend", password: "test" };
const signedOut = {
  authenticated: false,
  setup_required: false,
  local_login: false,
  login_providers: [
    {
      id: "oidc",
      name: "OpenID Connect",
      linked: false,
      auto_link_email: false,
    },
  ],
};

test("session discovery drops stale identity and grants on sign-out; login cannot accept a signed-out response", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    Response.json({
      ...authenticatedSession,
      admin: true,
      ...signedOut,
      login_providers: [
        {
          ...signedOut.login_providers[0],
          linked: true,
          auto_link_email: true,
          csrf_token: "stale",
        },
      ],
    }),
  );
  expect(await readSession(new AbortController().signal)).toEqual(signedOut);
  await expect(authenticate(credentials, false)).rejects.toThrow(
    "Unexpected authentication response",
  );
});

test("profile picture metadata does not decide whether login or session discovery succeeds", async () => {
  const session: typeof authenticatedSession = {
    ...authenticatedSession,
    picture: null,
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    Response.json(session),
  );
  const expected = {
    authenticated: true,
    user_id: authenticatedSession.user_id,
    picture: null,
  };
  await expect(authenticate(credentials, false)).resolves.toMatchObject(
    expected,
  );
  await expect(
    readSession(new AbortController().signal),
  ).resolves.toMatchObject(expected);
});

test.each([
  { user_id: undefined },
  { csrf_token: " " },
  { permissions: "users.manage" },
  { permissions: ["not-a-panel-permission"] },
  { admin: "true" },
  { expires_at: null },
  { view_as: { admin_username: "admin" } },
])(
  "login and discovery reject a broken authenticated session: %j",
  async (invalid) => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
      Response.json({ ...authenticatedSession, ...invalid }),
    );
    await expect(readSession(new AbortController().signal)).rejects.toThrow(
      "Unexpected authentication response",
    );
    await expect(authenticate(credentials, false)).rejects.toThrow(
      "Unexpected authentication response",
    );
  },
);

test("view-as retains both identities and the effective principal's permissions", async () => {
  const viewAs = { admin_user_id: 1, admin_username: "admin", admin_name: "" };
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json({ ...authenticatedSession, view_as: viewAs }),
  );
  const session = await readSession(new AbortController().signal);
  if (!session.authenticated) throw new Error("Expected a signed-in session");
  expect(session.user_id).toBe(2);
  expect(session.view_as).toEqual(viewAs);
  expect(session.admin).toBe(false);
  expect(session.permissions).toEqual([]);
  expectTypeOf(session.csrf_token).toEqualTypeOf<string>();
  expectTypeOf(session.user_id).toEqualTypeOf<number>();
});

test("logout accepts an expired session but rejects an unexpected success", async () => {
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(Response.json({}));
  await expect(logout()).resolves.toBeUndefined();
  await expect(logout()).rejects.toThrow("Expected HTTP 204");
});

test("the MFA removal proof stays in the DELETE body; a JSON acknowledgement is not removal", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json({}));
  await expect(removeMFADevice("one/two", "123456")).rejects.toThrow(
    "Expected HTTP 204",
  );
  expect(fetch.mock.calls[0]).toMatchObject([
    "/api/v1/auth/mfa/devices/one%2Ftwo",
    { method: "DELETE", body: '{"code":"123456"}' },
  ]);
});

test("an ambiguous grant addition requires review before removing old access", async () => {
  const oldGrant = {
    id: 4,
    role_id: 2,
    role_name: "Creator",
    user_id: null,
    username: "",
    access_role_id: 5,
    access_role: "Operator",
  };
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(Response.json({ grants: [oldGrant] }))
    .mockResolvedValueOnce(Response.json({ accepted: true }, { status: 202 }));
  await expect(
    saveAccessGrants(
      "/api/v1/servers/game/access",
      [{ ...oldGrant, id: 0, role_id: 3, role_name: "User" }],
      [oldGrant],
    ),
  ).rejects.toThrow(/review the current grants/i);
  expect(fetch.mock.calls.map(([, init]) => init?.method ?? "GET")).toEqual([
    "GET",
    "POST",
  ]);
});
