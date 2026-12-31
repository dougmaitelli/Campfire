import { expect, test, vi } from "vitest";
import {
  APIError,
  ConnectionError,
  apiFetch,
  apiJSON,
  jsonRequest,
  readJSON,
  readJSONArray,
  setCSRFToken,
} from "../../src/api/client";
import { readResourceHistory } from "../../src/api/resourceHistory";
import { saveUser, type User } from "../../src/api/access";
import { RoleScope } from "../../src/contracts/domains";
import type { ResourceHistory } from "../../src/api/resourceHistory";

test("admin edits send only changed fields, including explicit clears", async () => {
  const original: User = {
    id: 2,
    username: "sam",
    name: "Sam",
    email: "sam@example.test",
    language: "",
    picture: "",
    deleted_at: null,
    oidc_name_managed: false,
    oidc_email_managed: false,
    role_id: 3,
    disabled: true,
    role: { id: 3, name: "User", scope: RoleScope.Platform, builtin: true },
    created_at: 1,
  };
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async () => Response.json(original));
  const form = { ...original, password: "" };
  expect(await saveUser(form, original)).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
  await saveUser({ ...form, name: "Samuel" }, original);
  expect(fetch.mock.calls[0]?.[1]).toMatchObject({
    method: "PATCH",
    body: '{"name":"Samuel"}',
  });
  await saveUser(
    {
      ...form,
      email: "updated@example.test",
      role_id: 2,
      disabled: false,
      password: "Replacement password1!",
    },
    original,
  );
  expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toEqual({
    email: "updated@example.test",
    role_id: 2,
    disabled: false,
    password: "Replacement password1!",
  });
});

test("JSON requests preserve methods, caller headers, cancellation and CSRF", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json({}));
  const signal = new AbortController().signal;
  setCSRFToken("session-token");
  await apiJSON(
    "/api/v1/example",
    { enabled: false },
    {
      method: "PUT",
      headers: { "X-Request-ID": "example" },
      signal,
    },
  );
  const request = fetch.mock.calls[0]?.[1];
  expect(request).toMatchObject({
    method: "PUT",
    body: '{"enabled":false}',
    signal,
  });
  const headers = new Headers(request?.headers);
  expect(headers.get("Content-Type")).toBe("application/json");
  expect(headers.get("X-CSRF-Token")).toBe("session-token");
  expect(headers.get("X-Request-ID")).toBe("example");
  expect(jsonRequest({}).method).toBeUndefined();
  setCSRFToken("");
});

test.each([404, 403, 500])(
  "preserves HTTP status %i for missing-resource navigation",
  async (status) => {
    const response = readJSON(
      Response.json({ error: "Resource unavailable" }, { status }),
    );
    await expect(response).rejects.toBeInstanceOf(APIError);
    await expect(response).rejects.toMatchObject({ status, name: "APIError" });
  },
);

test("history requests use bounded ranges and preserve missing measurements", async () => {
  const history: ResourceHistory = {
    from: 100,
    to: 400,
    interval_seconds: 300,
    samples: [
      {
        collected_at: 100,
        cpu_limit: 2,
        usage: {
          cpu_percent: null,
          memory_bytes: 0,
        },
      },
    ],
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const parsed = new URL(String(input), "https://panel.test");
    expect(parsed.pathname).toBe("/api/v1/servers/one%2Ftwo/metrics/history");
    expect(parsed.searchParams.get("limit")).toBe("240");
    expect(
      Number(parsed.searchParams.get("to")) -
        Number(parsed.searchParams.get("from")),
    ).toBe(86400);
    return Response.json(history);
  });
  const result = await readResourceHistory(
    "one/two",
    24,
    new AbortController().signal,
  );
  expect(result.samples[0]?.usage.cpu_percent).toBeNull();
  expect(result.samples[0]?.usage.memory_bytes).toBe(0);
  history.interval_seconds = 0;
  await expect(
    readResourceHistory("one/two", 24, new AbortController().signal),
  ).rejects.toThrow("Unexpected resource history response");
});

test("history accepts an empty window with no completed bucket", async () => {
  const empty = { from: 300, to: 300, interval_seconds: 300, samples: [] };
  vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(empty));
  await expect(
    readResourceHistory("one/two", 0, new AbortController().signal),
  ).resolves.toEqual(empty);
});

test("list bounds allow the exact limit and reject an oversized response", async () => {
  await expect(readJSONArray<number>(Response.json([]), 0)).resolves.toEqual(
    [],
  );
  await expect(
    readJSONArray<number>(Response.json([0, 1]), 2),
  ).resolves.toEqual([0, 1]);
  await expect(readJSONArray<number>(Response.json([1]), 0)).rejects.toThrow(
    "exceeds the limit of 0",
  );
});

test("list validation preserves the original HTTP failure", async () => {
  const response = Response.json(
    { error: "Permission denied." },
    { status: 403 },
  );
  await expect(readJSONArray(response)).rejects.toMatchObject({
    status: 403,
    message: "Permission denied.",
  });
});

test("preserves JSON responses and backend error messages", async () => {
  await expect(
    readJSON(Response.json({ token: "one-time-token" })),
  ).resolves.toEqual({ token: "one-time-token" });
  await expect(
    readJSON(
      Response.json(
        { error: "the panel agent HTTPS listener is not configured" },
        { status: 503 },
      ),
    ),
  ).rejects.toThrow("The panel agent HTTPS listener is not configured.");
});

test.each([
  [502, "text/html", "<html>private proxy response</html>"],
  [404, "text/plain", "private backend response"],
  [201, "application/json", "invalid private token response"],
  [200, "text/html", "<html>private login page</html>"],
] as const)(
  "non-JSON HTTP %i responses identify the endpoint without leaking content",
  async (status, contentType, body) => {
    const response = new Response(body, {
      status,
      headers: { "Content-Type": contentType },
    });
    Object.defineProperty(response, "url", {
      value: "https://panel.test/api/v1/sparks/node/enrollment?secret=hidden",
    });
    const failure: unknown = await readJSON(response).catch(
      (error: unknown) => error,
    );
    expect(failure).toBeInstanceOf(Error);
    expect((failure as Error).message).toContain(
      "/api/v1/sparks/node/enrollment",
    );
    expect((failure as Error).message).toContain(
      `HTTP ${status}, ${contentType}`,
    );
    expect((failure as Error).message).not.toMatch(/private|hidden/);
  },
);

test("classifies transport failures while preserving their cause", async () => {
  const failure = new TypeError("connection interrupted");
  const response = Response.json({});
  vi.spyOn(response, "json").mockRejectedValue(failure);
  const result = readJSON(response);
  await expect(result).rejects.toBeInstanceOf(ConnectionError);
  await expect(result).rejects.toHaveProperty("cause", failure);
});

test("requests advertise JSON while preserving explicit Accept headers", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(Response.json({}));
  await apiFetch("/api/v1/sparks/node/enrollment", { method: "POST" });
  await apiFetch("/api/v1/sparks", {
    headers: { Accept: "application/problem+json" },
  });
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("Accept")).toBe(
    "application/json",
  );
  expect(new Headers(fetch.mock.calls[1]?.[1]?.headers).get("Accept")).toBe(
    "application/problem+json",
  );
});
