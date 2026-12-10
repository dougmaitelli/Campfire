import { expect, expectTypeOf, test, vi } from "vitest";
import { readAuthenticatedSession } from "../../../e2e/auth";
import { authenticatedSession } from "../fixtures";

function response(body: unknown, status = 200) {
  return {
    ok: () => status >= 200 && status < 300,
    status: () => status,
    json: vi.fn(async () => body),
  };
}

test("E2E session setup preserves the canonical session and requires its token", async () => {
  const body = {
    ...authenticatedSession,
    csrf_token: "test-csrf-token",
    view_as: { admin_user_id: 1, admin_username: "admin", admin_name: "Admin" },
  };
  const session = await readAuthenticatedSession(response(body));
  expect(session).toEqual(body);
  expectTypeOf(session.csrf_token).toEqualTypeOf<string>();
});

test.each([
  null,
  {},
  { ...authenticatedSession, authenticated: false },
  { ...authenticatedSession, authenticated: "true" },
  { authenticated: true },
  { ...authenticatedSession, csrf_token: "" },
  { ...authenticatedSession, csrf_token: null },
  { ...authenticatedSession, csrf_token: 1 },
  { ...authenticatedSession, user_id: 0 },
])(
  "E2E session setup rejects missing authentication or token: %j",
  async (body) => {
    await expect(readAuthenticatedSession(response(body))).rejects.toThrow(
      "Expected an authenticated session with a CSRF token",
    );
  },
);

test("E2E session setup rejects failed HTTP responses before reading their body", async () => {
  const failed = response(
    { authenticated: true, csrf_token: "test-csrf-token" },
    401,
  );
  await expect(readAuthenticatedSession(failed)).rejects.toThrow("HTTP 401");
  expect(failed.json).not.toHaveBeenCalled();
});
