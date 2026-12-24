import { expect, test } from "vitest";
import { authenticatedSession } from "../fixtures";
import { getCurrentPage } from "../../src/routing/navigation";
import { formatVersion } from "../../src/utils/formatVersion";
import { createResourceLinks } from "../../src/routing/resourceLinks";
import { ResourceKind, ServerTab } from "../../src/contracts/domains";
import {
  canAccessPage,
  getRoute,
  getResourceRoute,
  parseResourceRoute,
} from "../../src/routing/routeRegistry";

test("development versions shorten SHAs without changing release versions", () => {
  expect(formatVersion("dev-e00ac7305d2a2311b8b88136c8829d8a8b3cc746")).toBe(
    "dev-e00ac730…",
  );
  for (const version of ["1.0.0", "v1.0.0-rc.1", "dev", "dev-12345678"])
    expect(formatVersion(version)).toBe(version);
});

test("registry resolves page access and resource inspection destinations", () => {
  expect(getRoute("dashboard")?.access).toBe("all");
  expect(getRoute("users")?.access).toBe("administration");
  expect(getRoute("plugins")?.access).toBe("managePlugins");
  expect(getRoute("notifications")?.placement).toBe("toolbar");
  expect(getResourceRoute(ResourceKind.User)?.[0]).toBe("users");
  expect(getResourceRoute(ResourceKind.User)?.[1].resource?.operation).toBe(
    "manageUsers",
  );
  expect(
    getResourceRoute(ResourceKind.Server)?.[1].resource?.Drawer,
  ).toBeDefined();
  for (const unknown of ["missing", "constructor", "toString", "__proto__"]) {
    expect(getRoute(unknown)).toBeUndefined();
    expect(getResourceRoute(unknown as ResourceKind)).toBeUndefined();
  }
});

test("direct links use route access independently of sidebar placement", () => {
  const admin = { ...authenticatedSession, admin: true };
  const preview = {
    ...admin,
    view_as: { admin_user_id: 1, admin_name: "Admin", admin_username: "admin" },
  };
  expect(getCurrentPage("notifications").id).toBe("notifications");
  expect(canAccessPage(authenticatedSession, "notifications")).toBe(true);
  expect(canAccessPage(authenticatedSession, "users")).toBe(false);
  expect(canAccessPage(authenticatedSession, "plugins")).toBe(false);
  expect(canAccessPage(admin, "plugins")).toBe(true);
  expect(canAccessPage(preview, "users")).toBe(true);
  expect(canAccessPage(preview, "plugins")).toBe(false);
});

test("routes decode IDs and tolerate malformed URLs", () => {
  expect(parseResourceRoute("#servers/server%20%2F%231/backups")).toEqual({
    page: "servers",
    id: "server /#1",
    tab: "backups",
  });
  expect(parseResourceRoute("servers/%zz/console")).toEqual({
    page: "servers",
    id: "",
    tab: "console",
  });
  expect(parseResourceRoute("dashboard")).toEqual({
    page: "dashboard",
    id: "",
    tab: undefined,
  });
});

test("links encode IDs and honor destination permissions", () => {
  const links = createResourceLinks(() => true);
  expect(links.server("server /#1")).toBe("#servers/server%20%2F%231/console");
  expect(links.server("one", ServerTab.Backups)).toBe("#servers/one/backups");
  expect(links.spark("node")).toBe("#sparks/node");
  expect(links.ember("game")).toBe("#embers/game");
  expect(links.user(12)).toBe("#users/12");
  expect(links.role(3)).toBe("#roles/3");
  expect(links.spark("")).toBeUndefined();
  expect(links.user(0)).toBeUndefined();
  const restricted = createResourceLinks(
    (operation) => operation === "manageUsers",
  );
  expect(restricted.user(12)).toBe("#users/12");
  expect(restricted.spark("node")).toBeUndefined();
  expect(restricted.ember("game")).toBeUndefined();
  expect(restricted.role(3)).toBeUndefined();
  expect(restricted.target("spark:node")).toBeUndefined();
});

test("audit links recognize only supported resource targets", () => {
  const links = createResourceLinks(() => true);
  expect(links.target("server:abc")).toBe("#servers/abc/console");
  expect(links.target("schedule:once")).toBe("#schedules/once");
  expect(links.target("user:12")).toBe("#users/12");
  expect(links.target("role:3")).toBe("#roles/3");
  for (const target of [
    "auth:login",
    "api",
    "server",
    "server:",
    "user:abc",
    "server:one:extra",
    "token:3",
  ])
    expect(links.target(target)).toBeUndefined();
});
