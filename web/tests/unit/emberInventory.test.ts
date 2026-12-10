import { expect, test, vi } from "vitest";
import { listEmbers, listEmberUpdates } from "../../src/api/embers";
import { completeEmber } from "../fixtures/ember";

const signal = new AbortController().signal;

test("Ember inventory retains nullable fields from native and script installers", async () => {
  const script = completeEmber();
  const native = {
    ...script,
    installer: { type: "steamcmd", app_id: 123 },
    variables: null,
    required_ports: null,
    origin: { ...script.origin, warnings: null },
    configs: [{ path: "settings.json", parser: "json", values: null }],
    future_field: "keep me",
  };
  const fetch = vi.spyOn(globalThis, "fetch");
  fetch.mockResolvedValueOnce(Response.json([script, native]));
  await expect(listEmbers(signal)).resolves.toEqual([script, native]);
});

test("update identities come from Ember IDs", async () => {
  const update = { ember_id: "survival", checked_at: 1, available: false };
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(Response.json([update]));
  await expect(listEmberUpdates(signal)).resolves.toEqual([
    { ...update, id: "survival" },
  ]);
});
