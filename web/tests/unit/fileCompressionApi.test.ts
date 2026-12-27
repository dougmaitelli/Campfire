import { CompressionState, FileOperation } from "../../src/contracts/domains";
import { expect, test, vi } from "vitest";
import { manageFiles, type FileRequest } from "../../src/api/files";
import { isCompressionTerminal } from "../../src/api/fileTypes";
import { compressArchive } from "../../src/components/files/compressArchive";

const request = {
  operation: FileOperation.CompressStatus as const,
  path: "/source",
  destination: "/archive.tar.gz",
  compression: { id: "operation" },
};
test.each([
  [CompressionState.Running, false],
  [CompressionState.Cancelling, false],
  [CompressionState.Completed, true],
  [CompressionState.Cancelled, true],
  [CompressionState.Failed, true],
] as const)("classifies %s terminal state as %s", (state, terminal) => {
  expect(isCompressionTerminal(state)).toBe(terminal);
});
const base = { server_id: "game", path: "/archive.tar.gz" };
test.each([undefined, null, {}, { id: "other", state: "completed" }])(
  "requires the requested compression ID %#",
  async (compression) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        ...base,
        ...(compression === undefined ? {} : { compression }),
      }),
    );
    await expect(manageFiles("game", request)).rejects.toThrow(
      "Unexpected file response",
    );
  },
);
test.each(Object.values(CompressionState))(
  "accepts compression state %s",
  async (state) => {
    const body = { ...base, compression: { id: "operation", state } };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(manageFiles("game", request)).resolves.toEqual(body);
  },
);

test("an unknown compression state reports unconfirmed publication without polling", async () => {
  const operations: FileOperation[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_, init) => {
    const input: FileRequest = JSON.parse(String(init?.body));
    operations.push(input.operation);
    return Response.json({
      ...base,
      compression: {
        id: input.compression!.id,
        state:
          input.operation === FileOperation.CompressStatus
            ? CompressionState.Completed
            : "unknown",
      },
    });
  });
  await expect(
    compressArchive({
      id: "game",
      path: request.path,
      destination: request.destination,
      signal: new AbortController().signal,
      onProgress: vi.fn(),
    }),
  ).rejects.toThrow(/unconfirmed/i);
  expect(operations).toEqual([
    FileOperation.CompressStart,
    FileOperation.CompressCancel,
  ]);
});
