import type { Page } from "@playwright/test";
import type { AuthState } from "../../web/src/api/auth";

// Change only what the browser sees. The harness must keep its e2e build
// identity so displaying a release number doesn't enable upstream checks.
export async function displaySessionVersion(page: Page, version: string) {
  await page.route("**/api/v1/auth/{session,login,setup}", async (route) => {
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({ response });
    const state = (await response.json()) as AuthState;
    await route.fulfill({ response, json: { ...state, version } });
  });
}
