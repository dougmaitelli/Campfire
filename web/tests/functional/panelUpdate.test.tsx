import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { PANEL_UPDATE_REFRESH_INTERVAL_MS } from "../../src/api/panelUpdate";
import { DashboardLayout } from "../../src/components/layout/DashboardLayout";
import type { AuthenticatedSession } from "../../src/contracts/auth";
import { AuthenticationProvider } from "../../src/hooks/useAuthentication";
import { PanelUpdateProvider } from "../../src/hooks/usePanelUpdate";
import { navigation } from "../../src/routing/navigation";
import { authenticatedSession } from "../fixtures";

async function mount(session: Partial<AuthenticatedSession>) {
  vi.useFakeTimers();
  vi.stubGlobal("matchMedia", () => new EventTarget());
  const status = vi.fn<() => Promise<Response>>();
  const changelog = vi.fn(() => new Response(null, { status: 204 }));
  vi.stubGlobal("fetch", async (url: string) => {
    if (url === "/api/v1/auth/session")
      return Response.json({
        ...authenticatedSession,
        version: "v1.0.0",
        ...session,
      });
    if (url === "/api/v1/panel/update-status") return status();
    if (url === "/api/v1/panel/changelog") return changelog();
    throw new Error(`Unexpected request: ${url}`);
  });
  status.mockRejectedValueOnce(new TypeError("offline"));
  await act(async () => {
    render(
      <AuthenticationProvider>
        <PanelUpdateProvider>
          <DashboardLayout page={navigation[0]!}>
            <p>Page content</p>
          </DashboardLayout>
        </PanelUpdateProvider>
      </AuthenticationProvider>,
    );
  });
  return { status, changelog };
}

async function poll() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(PANEL_UPDATE_REFRESH_INTERVAL_MS);
  });
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test("one shared check recovers quietly and links to the available panel release", async () => {
  const { status, changelog } = await mount({ admin: true });
  expect(status).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("link", { name: /update available/i })).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();

  status.mockResolvedValueOnce(Response.json({ available_version: "v1.1.0" }));
  await poll();
  expect(status).toHaveBeenCalledTimes(2);
  expect(
    screen
      .getByRole("link", { name: "Update available: v1.1.0" })
      .getAttribute("href"),
  ).toBe("https://github.com/dougmaitelli/Campfire/releases/tag/v1.1.0");

  status.mockResolvedValueOnce(Response.json({}));
  await poll();
  expect(screen.queryByRole("link", { name: /update available/i })).toBeNull();
  expect(changelog).toHaveBeenCalledTimes(1);
});

test.each([
  {},
  {
    view_as: {
      admin_user_id: 1,
      admin_username: "admin",
      admin_name: "Admin",
    },
  },
])(
  "non-admin effective sessions never poll for updates (%j)",
  async (session) => {
    const { status, changelog } = await mount(session);
    await poll();
    expect(status).not.toHaveBeenCalled();
    expect(changelog).not.toHaveBeenCalled();
    expect(screen.queryByTitle("Read release notes")).toBeNull();
  },
);
