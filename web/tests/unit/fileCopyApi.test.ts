import { expect, test, vi } from "vitest";
import { manageFiles } from "../../src/api/files";
import { RequestTimeout } from "../../src/config/policies";
import { FileOperation } from "../../src/contracts/domains";

test("copy allows the panel's 28-second copy deadline to return a result", async () => {
  const timeout = vi.spyOn(AbortSignal, "timeout");
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    Response.json({ server_id: "game", path: "/new" }),
  );
  await manageFiles("game", {
    operation: FileOperation.Copy,
    path: "/source",
    destination: "/new",
  });
  expect(timeout).toHaveBeenCalledWith(RequestTimeout.Default);
  expect(RequestTimeout.Default).toBeGreaterThan(28_000);
});
