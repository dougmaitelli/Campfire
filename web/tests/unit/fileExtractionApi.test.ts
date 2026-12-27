import {
  BrowserPublicationStatus,
  ExtractionState,
  ExtractionOutcomeStatus,
  FileOperation,
  FileKind,
} from "../../src/contracts/domains";
import { expect, test, vi } from "vitest";
import {
  manageFiles,
  type ExtractionStatus,
  type FileRequest,
} from "../../src/api/files";
import { extractArchive } from "../../src/components/files/extractArchive";

// Browser-only statuses must not become valid server extraction outcomes.
// @ts-expect-error Uploads are a distinct publication protocol.
export const uploadOutcome: ExtractionOutcomeStatus = "uploaded";
// @ts-expect-error Unconfirmed is derived in the UI, never sent by Spark.
export const uncertainOutcome: ExtractionOutcomeStatus = "unconfirmed";

const base = { server_id: "game", path: "/existing/" };
const operation: ExtractionStatus = {
  id: "operation",
  version: 1,
  state: ExtractionState.Completed,
  expires_at: "2026-11-17T12:00:00Z",
  pending_conflicts: 0,
  remaining_entries: 0,
  outcomes: [],
};
const request = {
  operation: FileOperation.ExtractStatus as const,
  path: "/input.zip",
  destination: "/existing",
  extraction: { id: "operation" },
};

test.each([undefined, null, {}, { ...operation, id: "other-operation" }])(
  "requires the requested extraction ID %#",
  async (extraction) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        ...base,
        ...(extraction === undefined ? {} : { extraction }),
      }),
    );
    await expect(manageFiles("game", request)).rejects.toThrow(
      "Unexpected file response",
    );
  },
);

test.each(Object.values(ExtractionOutcomeStatus))(
  "accepts the declared Spark outcome %s",
  async (status) => {
    const body = {
      ...base,
      extraction: {
        ...operation,
        outcomes: [{ path: "a", destination: "existing/a", status }],
      },
    };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(manageFiles("game", request)).resolves.toEqual(body);
  },
);

test.each([{}, [{ path: "a", destination: "a", status: "uploaded" }]])(
  "does not report completion for an unrecognized extraction outcome: %j",
  async (outcomes) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      Response.json({ ...base, extraction: { ...operation, outcomes } }),
    );
    await expect(manageFiles("game", request)).rejects.toThrow();
  },
);

test.each(Object.values(ExtractionState))(
  "accepts the declared extraction state %s",
  async (state) => {
    const body = { ...base, extraction: { ...operation, state } };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(manageFiles("game", request)).resolves.toEqual(body);
  },
);

test("accepts empty completion and live conflict snapshots", async () => {
  const snapshots: ExtractionStatus[] = [
    operation,
    {
      ...operation,
      state: ExtractionState.Waiting,
      pending_conflicts: 1,
      remaining_entries: 1,
      outcomes: [
        {
          path: "a",
          destination: "existing/a",
          status: ExtractionOutcomeStatus.Pending,
        },
      ],
      conflict: {
        id: "conflict",
        path: "a",
        destination: "existing/a",
        kind: FileKind.File,
        size: 3,
        changed: true,
        existing: {
          name: "a",
          kind: FileKind.File,
          size: 3,
          modified_at: "2026-11-01T00:00:00Z",
        },
      },
    },
  ];
  for (const extraction of snapshots) {
    const body = { ...base, extraction };
    vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
    await expect(manageFiles("game", request)).resolves.toEqual(body);
  }
});

test("an unknown extraction state with no remaining entries is unconfirmed", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_, init) => {
    const input: FileRequest = JSON.parse(String(init?.body));
    if (input.operation === FileOperation.Stat)
      return Response.json({ error: "Not found" }, { status: 404 });
    return Response.json({
      ...base,
      extraction: { ...operation, id: input.extraction!.id, state: "unknown" },
    });
  });
  await expect(
    extractArchive({
      id: "game",
      source: request.path,
      destination: request.destination,
      directory: "/",
      resolve: vi.fn(),
      signal: new AbortController().signal,
    }),
  ).resolves.toMatchObject({
    state: BrowserPublicationStatus.Unconfirmed,
    outcomes: [
      {
        name: request.path,
        target: request.destination,
        status: BrowserPublicationStatus.Unconfirmed,
      },
    ],
  });
});
