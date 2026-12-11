import { test, expect } from "./fixtures";
import { login, openScreen } from "./screens";
import { readAuthenticatedSession } from "./auth";
import type { Server } from "../web/src/api/servers";
import type { Spark } from "../web/src/api/sparks";

test("an imported Ember can declare 33 ports and publish a chosen 32", async ({
  page,
}) => {
  await login(page);
  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const required_ports = Array.from({ length: 33 }, (_, i) => ({
    container: i === 1 ? 123 : 25567 + i,
    protocol: "udp",
  }));
  const imported = await page.request.post("/api/v1/embers", {
    headers: { "X-CSRF-Token": csrf_token, Origin: "http://127.0.0.1:8099" },
    data: {
      schema: 2,
      name: "33-port fixture",
      images: { Alpine: "alpine:3.22" },
      startup: "sleep 3600",
      work_dir: "/home/container",
      user: "1000:1000",
      variables: [],
      required_ports,
    },
  });
  expect(imported.ok(), await imported.text()).toBe(true);
  await openScreen(page, "servers", "Servers");
  await page
    .getByRole("button", { name: "+ Create server", exact: true })
    .click();
  const drawer = page.getByRole("dialog", {
    name: "Create server",
    exact: true,
  });
  await drawer.getByLabel("Ember", { exact: true }).click();
  await page.getByRole("option", { name: /^33-port fixture ·/ }).click();
  await drawer.getByRole("button", { name: "Next: Resources & ports" }).click();
  await expect(
    drawer.getByLabel("Container port", { exact: true }),
  ).toHaveCount(33);
  await expect(
    drawer.getByText(/Rows to remove before continuing: 1/),
  ).toBeVisible();
  const next = drawer.getByRole("button", { name: "Next: Backups" });
  await expect(next).toBeDisabled();
  await drawer
    .getByRole("button", { name: "Remove mapping 1", exact: true })
    .click();
  const host = drawer.getByLabel("Host port", { exact: true }).first();
  await host.click();
  await page
    .getByRole("option", { name: /Add to Spark on create: .* · 123 \/ UDP/ })
    .first()
    .click();
  const hostBox = await host.boundingBox();
  const removeBox = await drawer
    .getByRole("button", { name: "Remove mapping 1", exact: true })
    .boundingBox();
  expect(hostBox).not.toBeNull();
  expect(removeBox).not.toBeNull();
  expect(hostBox!.x + hostBox!.width).toBeLessThanOrEqual(removeBox!.x);
  await next.click();
  await drawer
    .getByLabel("Local copies to keep", { exact: true })
    .first()
    .fill("9");
  for (const name of ["Next: Access", "Next: Review"])
    await drawer.getByRole("button", { name, exact: true }).click();
  const addition = drawer.getByText(/^Will add to .+ on create$/);
  await expect(addition).toBeVisible();
  await page.route(
    "**/api/v1/servers/*/backup-policy",
    (route) =>
      route.fulfill({
        status: 409,
        json: { error: "Test backup policy failure" },
      }),
    { times: 1 },
  );
  const result = page.waitForResponse(
    (r) =>
      r.url().endsWith("/api/v1/servers") && r.request().method() === "POST",
  );
  await drawer
    .getByRole("button", { name: "Create server", exact: true })
    .click();
  const confirm = page.getByRole("dialog", {
    name: "Save server changes?",
    exact: true,
  });
  await confirm
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  const saved = await result;
  expect(saved.ok(), await saved.text()).toBe(true);
  const server = (await saved.json()) as Server;
  expect(server.ports.map((p) => p.container_port)).toEqual(
    required_ports.slice(1).map((p) => p.container),
  );
  expect(server.ports[0]).toMatchObject({ host_port: 123, protocol: "udp" });
  await expect(drawer.getByRole("alert")).toContainText(
    /backup settings failed.*Test backup policy failure/i,
  );
  await drawer.getByRole("button", { name: /Resources & ports/ }).click();
  await expect(host).toHaveText(`${server.ports[0]?.bind_ip} · 123 / UDP`);
  for (const name of ["Next: Backups", "Next: Access", "Next: Review"])
    await drawer.getByRole("button", { name, exact: true }).click();
  await expect(addition).toHaveCount(0);
  const retry = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/api/v1/servers/${server.id}`) &&
      r.request().method() === "PUT",
  );
  await drawer
    .getByRole("button", { name: "Create server", exact: true })
    .click();
  await confirm
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  const retried = await retry;
  expect(retried.ok(), await retried.text()).toBe(true);
  expect(retried.request().postDataJSON()).not.toHaveProperty(
    "allocate_port_mappings",
  );
  await expect(drawer).toHaveCount(0);
  const policy = await page.request.get(
    `/api/v1/servers/${server.id}/backup-policy`,
  );
  expect(policy.ok(), await policy.text()).toBe(true);
  expect(await policy.json()).toMatchObject({ policy: { local_keep_last: 9 } });
  const updated = await page.request.get(`/api/v1/sparks/${server.spark_id}`);
  expect(((await updated.json()) as Spark).port_allocations).toContainEqual({
    bind_ip: server.ports[0]?.bind_ip,
    start: 123,
    end: 123,
    protocol: "udp",
  });
});

for (const [width, declared] of [
  [1280, false],
  [390, false],
  [1280, true],
] as const) {
  test(`server creation can leave all ports unpublished (declared=${declared}, ${width}px)`, async ({
    page,
  }) => {
    await login(page);
    const { csrf_token } = await readAuthenticatedSession(
      await page.request.get("/api/v1/auth/session"),
    );
    const sparks = (await (
      await page.request.get("/api/v1/sparks")
    ).json()) as Spark[];
    expect(
      sparks.some(
        (spark) => !spark.disabled && spark.port_allocations.length > 0,
      ),
    ).toBe(true);
    const imported = await page.request.post("/api/v1/embers", {
      headers: { "X-CSRF-Token": csrf_token, Origin: "http://127.0.0.1:8099" },
      data: {
        schema: 2,
        name: "Portless fixture",
        description: "No published ports",
        images: { Alpine: "alpine:3.22" },
        startup: "sleep 3600",
        work_dir: "/home/container",
        user: "1000:1000",
        variables: [],
        required_ports: declared
          ? [
              {
                container: 2456,
                protocol: "udp",
                description: "Valheim game",
                primary: true,
              },
              { container: 25599, protocol: "udp", description: "Query" },
            ]
          : [],
      },
    });
    expect(imported.ok(), await imported.text()).toBe(true);
    await page.setViewportSize({ width, height: 900 });
    await openScreen(page, "servers", "Servers");
    await page
      .getByRole("button", { name: "+ Create server", exact: true })
      .click();
    const drawer = page.getByRole("dialog", {
      name: "Create server",
      exact: true,
    });
    await drawer.getByRole("combobox", { name: "Ember", exact: true }).click();
    await page.getByRole("option", { name: /^Portless fixture ·/ }).click();
    await drawer
      .getByRole("button", { name: "Next: Resources & ports", exact: true })
      .click();
    const targets = drawer.getByLabel("Container port", { exact: true });
    await expect(targets).toHaveCount(declared ? 2 : 0);
    if (declared) {
      const hosts = drawer.getByLabel("Host port", { exact: true });
      await expect(targets.first()).toHaveValue("2456/udp");
      await expect(targets.first()).toHaveAccessibleDescription(
        "Valheim game · Primary",
      );
      await expect(hosts.first()).toHaveText("Select host port");
      const targetBox = await targets.first().boundingBox();
      const hostBox = await hosts.first().boundingBox();
      expect(targetBox).not.toBeNull();
      expect(hostBox).not.toBeNull();
      expect(hostBox!.y).toBeCloseTo(targetBox!.y, 0);
      const removeBox = await drawer
        .getByRole("button", { name: "Remove mapping 1", exact: true })
        .boundingBox();
      expect(removeBox).not.toBeNull();
      expect(removeBox!.y).toBeCloseTo(targetBox!.y, 0);
      await expect(hosts.nth(1)).toContainText("25599 / UDP");
      await expect(
        drawer.getByText(
          "SERVER_PORT: 25599 (First mapped container port; Ember primary 2456/udp is not mapped)",
        ),
      ).toBeVisible();
      const next = drawer.getByRole("button", {
        name: "Next: Backups",
        exact: true,
      });
      await expect(next).toBeDisabled();
      await expect(drawer.getByRole("alert")).toHaveCount(0);
      await expect(hosts.first()).not.toHaveAttribute("aria-invalid", "true");
      await drawer.getByRole("button", { name: "Remove mapping 2" }).click();
      await expect(next).toBeDisabled();
      await drawer.getByRole("button", { name: "Remove mapping 1" }).click();
      await expect(next).toBeEnabled();
      await expect(
        drawer.getByText("SERVER_PORT: 2456 (Primary)"),
      ).toBeVisible();
    }
    for (const name of ["Next: Backups", "Next: Access", "Next: Review"]) {
      await drawer.getByRole("button", { name, exact: true }).click();
    }
    const response = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v1/servers") &&
        response.request().method() === "POST",
    );
    await drawer
      .getByRole("button", { name: "Create server", exact: true })
      .click();
    const saved = await response;
    expect(saved.ok(), await saved.text()).toBe(true);
    expect(saved.request().postDataJSON()).toMatchObject({ ports: [] });
    const server = (await saved.json()) as Server;
    expect(server.ports).toEqual([]);
    const persisted = await page.request.get(`/api/v1/servers/${server.id}`);
    expect(persisted.ok()).toBe(true);
    expect(await persisted.json()).toMatchObject({
      ports: [],
      game_address_port: 0,
    });
  });
}
