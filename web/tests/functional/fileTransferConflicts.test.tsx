import { Permission } from "../../src/contracts/permissions";
import {
  RuntimeState,
  ExtractionAction,
  ExtractionOutcomeStatus,
  ExtractionState,
} from "../../src/contracts/domains";
import { beforeAll, afterAll, beforeEach, expect, test, vi } from "vitest";
import {
  act,
  fireEvent,
  isInaccessible,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ServerFileBrowser } from "../../src/components/servers/ServerFileBrowser";
import { APIError } from "../../src/api/client";
import {
  manageFiles,
  uploadLimit,
  type FileEntry,
  type FileRequest,
  type ExtractionStatus,
  type ExtractionConflict,
} from "../../src/api/files";
import { FileKind, FileOperation } from "../../src/contracts/domains";
import { availableFileName } from "../../src/components/files/fileNames";
import { FileConflictDialog } from "../../src/components/files/FileConflictDialog";
import { useFileConflicts } from "../../src/components/files/useFileConflicts";
import type { ResolveFileConflict } from "../../src/components/files/fileConflicts";
import { serverFixture } from "../fixtures";

vi.mock("../../src/api/files", async () => ({
  ...(await vi.importActual("../../src/api/files")),
  manageFiles: vi.fn(),
  uploadLimit: vi.fn(),
}));

const descriptors = new Map<string, PropertyDescriptor | undefined>();
beforeAll(() => {
  for (const name of ["showModal", "close"]) {
    descriptors.set(
      name,
      Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, name),
    );
    Object.defineProperty(HTMLDialogElement.prototype, name, {
      configurable: true,
      value: function (this: HTMLDialogElement) {
        if (name === "showModal") this.setAttribute("open", "");
        else this.removeAttribute("open");
      },
    });
  }
});
afterAll(() => {
  for (const [name, descriptor] of descriptors) {
    if (descriptor)
      Object.defineProperty(HTMLDialogElement.prototype, name, descriptor);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, name);
  }
});

const server = serverFixture({
  id: "game",
  name: "Game",
  spark_id: "spark",
  permissions: [
    Permission.ServerView,
    Permission.ServerConsoleRead,
    Permission.ServerOperate,
    Permission.ServerFilesRead,
    Permission.ServerFilesWrite,
  ],
  spark_name: "Spark",
  status: RuntimeState.Running,
  created_at: "2026-11-01",
});
const entry = (
  name: string,
  kind: FileEntry["kind"] = FileKind.File,
): FileEntry => ({
  name,
  kind,
  size: 3,
  modified_at: "2026-11-01T00:00:00Z",
  mode: 0o600,
});
let files: Map<string, { entry: FileEntry; revision: string }>;
let calls: (FileRequest & { headers?: Headers })[];
let stages: Map<string, string | null>;
let serial: number;
let commitError: Error | null;
let statError: APIError | null;
let extractionState: ExtractionStatus;
let extractionConflicts: ExtractionConflict[];
let extractionAnswer: ((input: FileRequest) => boolean) | null;
let extractionAfterAnswer: (() => void) | null;
let extractionOnStatus: (() => void) | null;
beforeEach(() => {
  files = new Map();
  calls = [];
  stages = new Map();
  serial = 0;
  commitError = null;
  statError = null;
  configureExtraction([]);
  extractionAnswer = null;
  extractionAfterAnswer = null;
  extractionOnStatus = null;
  vi.mocked(uploadLimit).mockResolvedValue(1024 ** 3);
  // Exercise the real write client so the fixture sees the JSON and headers
  // independently, just as the file endpoint does.
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_, init) => {
    const input: FileRequest = JSON.parse(String(init?.body));
    const headers = new Headers(init?.headers);
    calls.push({ ...input, headers });
    if ("revision" in input)
      return Response.json({ error: "Unexpected revision." }, { status: 400 });
    const name = input.path.slice(1);
    const current = files.get(name)?.revision ?? null;
    const match = headers.get("If-Match");
    const none = headers.get("If-None-Match");
    if (none !== null && (none !== "*" || match !== null))
      return Response.json({ error: "Invalid precondition." }, { status: 400 });
    if (
      (match !== null && (current === null || match !== `"${current}"`)) ||
      (none === "*" && current !== null)
    )
      return Response.json(
        {
          code: "file_conflict",
          error: "Destination changed or already exists.",
        },
        { status: 412 },
      );
    const result = { server_id: server.id, path: input.path };
    if (input.operation === FileOperation.UploadBegin) {
      const uploadID = `upload-${++serial}`;
      stages.set(uploadID, current);
      return Response.json({ ...result, upload_id: uploadID });
    }
    if (input.operation === FileOperation.Write) {
      const revision = `revision-${++serial}`;
      files.set(name, { entry: entry(name), revision });
      return Response.json({ ...result, revision });
    }
    throw new Error(`Unexpected request: ${input.operation}`);
  });
  vi.mocked(manageFiles)
    .mockReset()
    .mockImplementation(async (id, input) => {
      calls.push(input);
      const result = { server_id: id, path: input.path };
      const name = input.path.slice(1);
      if (input.operation === FileOperation.List) {
        const prefix =
          input.path === "/" ? "" : `${input.path.replace(/^\/|\/$/g, "")}/`;
        return {
          ...result,
          entries: [...files.entries()]
            .filter(
              ([key]) =>
                key.startsWith(prefix) &&
                !key.slice(prefix.length).includes("/"),
            )
            .map(([key, item]) => ({
              ...item.entry,
              name: key.slice(prefix.length),
            })),
        };
      }
      if (input.operation.startsWith("extract.")) {
        extractionState.id = input.extraction!.id;
        if (input.operation === FileOperation.ExtractStatus)
          extractionOnStatus?.();
        if (input.operation === FileOperation.ExtractResolve) {
          if (
            !extractionAnswer?.(input) &&
            extractionState.conflict?.id === input.extraction?.conflict_id
          ) {
            const chosen = extractionConflicts.shift()!;
            const action = input.extraction?.action;
            extractionState.outcomes = extractionState.outcomes.map((item) =>
              item.path === chosen.path
                ? {
                    ...item,
                    status:
                      action === ExtractionAction.Skip
                        ? ExtractionOutcomeStatus.Skipped
                        : action === ExtractionAction.Rename
                          ? ExtractionOutcomeStatus.Renamed
                          : action === ExtractionAction.Overwrite
                            ? ExtractionOutcomeStatus.Overwritten
                            : ExtractionOutcomeStatus.Extracted,
                  }
                : item,
            );
            extractionState.version++;
            extractionState.pending_conflicts = extractionConflicts.length;
            extractionState.remaining_entries = extractionConflicts.length;
            extractionState.state = extractionConflicts.length
              ? ExtractionState.Waiting
              : ExtractionState.Completed;
            delete extractionState.message;
            if (extractionConflicts[0])
              extractionState.conflict = extractionConflicts[0];
            else delete extractionState.conflict;
            extractionAfterAnswer?.();
          }
        }
        if (input.operation === FileOperation.ExtractCancel) {
          extractionState = {
            ...extractionState,
            version: extractionState.version + 1,
            state: ExtractionState.Cancelled,
            pending_conflicts: 0,
            remaining_entries: 0,
            outcomes: extractionState.outcomes.map((item) => ({
              ...item,
              status:
                item.status === ExtractionOutcomeStatus.Pending
                  ? ExtractionOutcomeStatus.Cancelled
                  : item.status,
            })),
          };
          delete extractionState.conflict;
        }
        return { ...result, extraction: structuredClone(extractionState) };
      }
      if (input.operation === FileOperation.Stat) {
        if (statError) throw statError;
        if (input.path === "/")
          return {
            ...result,
            revision: "root-revision",
            entries: [entry("/", FileKind.Directory)],
          };
        const found = files.get(name);
        if (!found) throw new APIError("File not found.", 404);
        return { ...result, revision: found.revision, entries: [found.entry] };
      }
      if (input.operation === FileOperation.UploadCommit) {
        if (commitError) throw commitError;
        const stage = stages.get(input.upload_id!);
        if (stage !== (files.get(name)?.revision ?? null))
          throw new APIError("Destination changed during upload.", 409);
        files.set(name, { entry: entry(name), revision: `revision-${serial}` });
        stages.delete(input.upload_id!);
      }
      if (input.operation === FileOperation.UploadCancel)
        stages.delete(input.upload_id!);
      return result;
    });
});
function existing(name: string, kind: FileEntry["kind"] = FileKind.File) {
  files.set(name, { entry: entry(name, kind), revision: `original-${name}` });
}
async function start(names: string[]) {
  const user = userEvent.setup();
  const view = render(<ServerFileBrowser server={server} canWrite />);
  await waitFor(() =>
    expect(
      screen
        .getAllByRole("button", { name: "Upload Files" })[0]!
        .hasAttribute("disabled"),
    ).toBe(false),
  );
  const input =
    view.container.querySelector<HTMLInputElement>('input[type="file"]')!;
  await user.upload(
    input,
    names.map((name) => new File([], name)),
  );
  return { user, view };
}
async function choose(
  user: ReturnType<typeof userEvent.setup>,
  action: string,
  all = false,
  operation: "upload" | "extract" = "upload",
) {
  const dialog = await screen.findByRole("dialog", {
    name:
      operation === "upload"
        ? "Resolve upload conflict"
        : /^(Resolve extraction conflict|Extract into existing folder)$/,
  });
  await user.click(within(dialog).getByRole("radio", { name: action }));
  if (all)
    await user.click(
      within(dialog).getByRole("checkbox", {
        name: "Apply this action to remaining conflicts",
      }),
    );
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
}

test("dropping selected files reviews the destination without moving on cancel", async () => {
  existing("one.txt");
  existing("two.txt");
  existing("world", FileKind.Directory);
  const { user } = await start([]);
  for (const name of ["one.txt", "two.txt"])
    await user.click(screen.getByRole("checkbox", { name: `Select ${name}` }));

  const values = new Map<string, string>();
  const dataTransfer = {
    get types() {
      return [...values.keys()];
    },
    clearData: () => values.clear(),
    setData: (key: string, value: string) => values.set(key, value),
    getData: (key: string) => values.get(key) ?? "",
  };
  fireEvent.dragStart(screen.getByRole("button", { name: "one.txt" }), {
    dataTransfer,
  });
  expect(screen.getByText(/Moving 2 items/)).toBeDefined();
  fireEvent.drop(screen.getByRole("button", { name: "world" }), {
    dataTransfer,
  });
  const dialog = within(
    await screen.findByRole("dialog", { name: "Move selected items" }),
  );
  expect(dialog.getByDisplayValue("/world/")).toBeDefined();
  expect(dialog.getByText(/Move 2 selected items/)).toBeDefined();
  await user.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(calls.some((call) => call.operation === FileOperation.Rename)).toBe(
    false,
  );
  expect(
    screen.getByRole<HTMLInputElement>("checkbox", { name: "Select one.txt" })
      .checked,
  ).toBe(true);

  const move = screen.getByRole<HTMLButtonElement>("button", { name: "Move" });
  expect(move.disabled).toBe(false);
  await user.click(screen.getByRole("button", { name: "world" }));
  await screen.findByText("This folder is empty.");
  expect(move.disabled).toBe(true);
  await user.click(screen.getByRole("button", { name: "Server data" }));
  expect(
    (
      await screen.findByRole<HTMLInputElement>("checkbox", {
        name: "Select one.txt",
      })
    ).checked,
  ).toBe(false);
});

async function openSettings() {
  existing("settings.txt");
  const { user } = await start([]);
  const file = { server_id: server.id, path: "/settings.txt" };
  vi.mocked(manageFiles).mockResolvedValueOnce({
    ...file,
    revision: files.get("settings.txt")!.revision,
    data: btoa("initial"),
  });
  await user.click(screen.getByRole("button", { name: "settings.txt" }));
  return { user, file };
}

test("back to files keeps a dirty draft until discard is confirmed", async () => {
  const { user } = await openSettings();
  await user.type(await screen.findByDisplayValue("initial"), " draft");
  const back = screen.getByRole("button", { name: "Back to files" });
  await user.click(back);
  const prompt = within(
    screen.getByRole("dialog", { name: "Discard unsaved file changes?" }),
  );
  await user.click(prompt.getByRole("button", { name: "Cancel" }));
  expect(screen.getByDisplayValue("initial draft")).toBeDefined();
  expect(
    fireEvent(window, new Event("beforeunload", { cancelable: true })),
  ).toBe(false);
  await user.click(back);
  await user.click(screen.getByRole("button", { name: "Discard changes" }));
  await screen.findByRole("button", { name: "settings.txt" });
  expect(
    fireEvent(window, new Event("beforeunload", { cancelable: true })),
  ).toBe(true);
  expect(calls.some((call) => call.operation === FileOperation.Write)).toBe(
    false,
  );
});

test("file saves use the last acknowledged revision and reset the dirty guard", async () => {
  const { user, file } = await openSettings();
  const input = await screen.findByDisplayValue("initial");
  for (const next of ["first", "second"]) {
    const revision = files.get("settings.txt")!.revision;
    await user.clear(input);
    await user.type(input, next);
    await user.click(screen.getByRole("button", { name: "Save file" }));
    const saved = calls.at(-1)!;
    expect(saved).toEqual({
      operation: FileOperation.Write,
      path: file.path,
      data: btoa(next),
      headers: expect.any(Headers),
    });
    expect(saved.headers?.get("If-Match")).toBe(`"${revision}"`);
    expect(saved.headers?.has("If-None-Match")).toBe(false);
    expect(screen.queryByText("Unsaved changes")).toBeNull();
    expect(
      fireEvent(window, new Event("beforeunload", { cancelable: true })),
    ).toBe(true);
  }
});

test("a stale save keeps the draft and never retries without the read revision", async () => {
  const { user } = await openSettings();
  await user.type(await screen.findByDisplayValue("initial"), " draft");
  files.get("settings.txt")!.revision = "concurrent";
  await user.click(screen.getByRole("button", { name: "Save file" }));
  await screen.findByText("Destination changed or already exists.");
  expect(screen.getByDisplayValue("initial draft")).toBeDefined();
  expect(screen.getByText("Unsaved changes")).toBeDefined();
  expect(files.get("settings.txt")?.revision).toBe("concurrent");
  const writes = calls.filter((call) => call.operation === FileOperation.Write);
  expect(writes).toHaveLength(1);
  expect(writes[0]?.headers?.get("If-Match")).toBe('"original-settings.txt"');
});

test("a new file requires an unused name and keeps the draft on collision", async () => {
  const { user } = await start([]);
  await user.click(screen.getByRole("button", { name: "Create file" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "New file" }),
  );
  await user.type(dialog.getByRole("textbox"), "new.txt");
  await user.click(dialog.getByRole("button", { name: "Create file" }));
  const editor = await screen.findByRole("textbox", { name: "/new.txt" });
  await user.type(editor, "draft");
  existing("new.txt");
  await user.click(screen.getByRole("button", { name: "Save file" }));
  await screen.findByText("Destination changed or already exists.");
  expect(screen.getByDisplayValue("draft")).toBeDefined();
  expect(files.get("new.txt")?.revision).toBe("original-new.txt");
  const write = calls.find((call) => call.operation === FileOperation.Write);
  expect(write?.headers?.get("If-None-Match")).toBe("*");
  expect(write?.headers?.has("If-Match")).toBe(false);
  expect(write).not.toHaveProperty("revision");
});

test("search reveals the matching row in its directory even with read-only access", async () => {
  existing("world/notes.txt");
  const user = userEvent.setup();
  render(
    <ServerFileBrowser
      server={{
        ...server,
        permissions: [Permission.ServerView, Permission.ServerFilesRead],
      }}
      canWrite
    />,
  );
  await screen.findByText("This folder is empty.");
  await user.click(screen.getByRole("button", { name: "Find a file" }));
  await user.type(screen.getByRole("searchbox"), "notes");
  vi.mocked(manageFiles).mockResolvedValueOnce({
    server_id: server.id,
    path: "/",
    entries: [entry("world/notes.txt")],
  });
  await user.click(screen.getByRole("button", { name: "Search" }));
  const original = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = vi.fn();
  try {
    await user.click(
      await screen.findByRole("button", { name: "world/notes.txt" }),
    );
    const row = await screen.findByRole("row", { name: /notes.txt/ });
    expect(document.activeElement).toBe(row);
    expect(calls.at(-1)).toMatchObject({
      operation: FileOperation.List,
      path: "/world/",
      browse: { reveal: "notes.txt" },
    });
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Upload Files" })).toBeNull();
  } finally {
    HTMLElement.prototype.scrollIntoView = original;
  }
});

test("uploads new files without prompting and reports every completed file", async () => {
  await start(["one.txt", "two.txt"]);
  await screen.findByText("2 files uploaded.");
  expect(
    screen.getByText(
      "Upload results: 2 completed, 0 skipped, 0 failed, 0 not uploaded.",
    ),
  ).toBeDefined();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(files.has("two.txt")).toBe(true);
  expect(
    calls
      .filter((c) => c.operation === FileOperation.UploadBegin)
      .map((c) => c.headers?.get("If-None-Match")),
  ).toEqual(["*", "*"]);
});
test("skip-all conflicts preserves existing files and still uploads nonconflicting files", async () => {
  existing("one.txt");
  existing("two.txt");
  const { user } = await start(["one.txt", "two.txt", "new.txt"]);
  expect(
    calls.filter((c) => c.operation === FileOperation.UploadBegin),
  ).toHaveLength(0);
  await choose(user, "Skip", true);
  await screen.findByText(
    "Upload results: 1 completed, 2 skipped, 0 failed, 0 not uploaded.",
  );
  expect(files.get("one.txt")?.revision).toBe("original-one.txt");
  expect(
    calls
      .filter((c) => c.operation === FileOperation.UploadBegin)
      .map((c) => c.path),
  ).toEqual(["/new.txt"]);
});
test("overwrite uses the observed revision, never an unconditional overwrite flag", async () => {
  existing("one.txt");
  const { user } = await start(["one.txt"]);
  await choose(user, "Overwrite");
  await screen.findByText("1 file uploaded.");
  expect(
    calls
      .find((c) => c.operation === FileOperation.UploadBegin)
      ?.headers?.get("If-Match"),
  ).toBe('"original-one.txt"');
  expect(files.get("one.txt")?.revision).not.toBe("original-one.txt");
  expect(screen.getByText(/Existing file replaced/)).toBeDefined();
});
test("rename-all generates distinct names and does not replace existing files", async () => {
  existing("one.txt");
  existing("one copy.txt");
  existing("two.txt");
  const { user } = await start(["one.txt", "two.txt"]);
  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByRole("radio", { name: "Rename" }));
  expect(
    within(dialog).getByRole<HTMLInputElement>("textbox", {
      name: "New filename",
    }).value,
  ).toBe("one copy 2.txt");
  await user.click(within(dialog).getByRole("checkbox"));
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
  await screen.findByText("2 files uploaded.");
  expect(files.has("one copy 2.txt")).toBe(true);
  expect(files.has("two copy.txt")).toBe(true);
  expect(files.get("one.txt")?.revision).toBe("original-one.txt");
  expect(
    calls
      .filter((c) => c.operation === FileOperation.UploadBegin)
      .map((c) => c.headers?.get("If-None-Match")),
  ).toEqual(["*", "*"]);
});
test("rename validates occupied names and path traversal before continuing", async () => {
  existing("one.txt");
  const { user } = await start(["one.txt", "future.txt"]);
  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByRole("radio", { name: "Rename" }));
  const input = within(dialog).getByRole("textbox", { name: "New filename" });
  for (const value of ["../escape", "future.txt", "one.txt"]) {
    await user.clear(input);
    await user.type(input, value);
    expect(
      within(dialog)
        .getByRole("button", { name: "Continue" })
        .hasAttribute("disabled"),
    ).toBe(true);
  }
  await user.clear(input);
  await user.type(input, "chosen.txt");
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
  await screen.findByText("2 files uploaded.");
  expect(files.has("chosen.txt")).toBe(true);
});
test("duplicate names within a batch prompt rather than silently dropping a file", async () => {
  const { user } = await start(["one.txt", "one.txt"]);
  await screen.findByText("Another file in this upload batch uses this name.");
  await choose(user, "Skip");
  await screen.findByText(
    "Upload results: 1 completed, 1 skipped, 0 failed, 0 not uploaded.",
  );
  expect(
    calls.filter((c) => c.operation === FileOperation.UploadCommit),
  ).toHaveLength(1);
});
test("directories cannot be overwritten, even after applying overwrite-all", async () => {
  existing("one.txt");
  existing("folder", FileKind.Directory);
  const { user } = await start(["one.txt", "folder"]);
  await choose(user, "Overwrite", true);
  await screen.findByText(
    "The destination is not a regular file and cannot be overwritten.",
  );
  const dialog = await screen.findByRole("dialog");
  expect(
    within(dialog)
      .getByRole("radio", { name: "Overwrite" })
      .hasAttribute("disabled"),
  ).toBe(true);
  await choose(user, "Skip");
  await screen.findByText(
    "Upload results: 1 completed, 1 skipped, 0 failed, 0 not uploaded.",
  );
});
test("closing a conflict cancels remaining files and reports completed work", async () => {
  existing("conflict.txt");
  const { user } = await start(["new.txt", "conflict.txt", "remaining.txt"]);
  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await screen.findByText(
    "Upload results: 1 completed, 0 skipped, 0 failed, 2 not uploaded.",
  );
  expect(
    screen.queryByText("Upload cancelled. Completed files are kept."),
  ).toBeNull();
  expect(
    screen.getByText(
      "Upload results: 1 completed, 0 skipped, 0 failed, 2 not uploaded.",
    ),
  ).toBeDefined();
  expect(files.has("remaining.txt")).toBe(false);
});
test("failed metadata lookup never falls back to uploading", async () => {
  statError = new APIError("Permission denied.", 403);
  await start(["one.txt", "two.txt"]);
  await screen.findByText(
    "Upload results: 0 completed, 0 skipped, 2 failed, 0 not uploaded.",
  );
  expect(calls.some((c) => c.operation === FileOperation.UploadBegin)).toBe(
    false,
  );
});
test("a concurrent change at commit reports failure and cleans the staging session", async () => {
  existing("one.txt");
  commitError = new APIError("Destination changed during upload.", 409);
  const { user } = await start(["one.txt"]);
  await choose(user, "Overwrite");
  await screen.findByText(
    "Some files could not be uploaded. Check the upload results.",
  );
  expect(
    screen.getByText(
      "Upload results: 0 completed, 0 skipped, 1 failed, 0 not uploaded.",
    ),
  ).toBeDefined();
  expect(calls.some((c) => c.operation === FileOperation.UploadCancel)).toBe(
    true,
  );
  expect(files.get("one.txt")?.revision).toBe("original-one.txt");
  expect(screen.queryByText("1 file uploaded.")).toBeNull();
});
test("unmounting while choosing a conflict never starts the upload", async () => {
  existing("one.txt");
  const { view } = await start(["one.txt"]);
  await screen.findByRole("dialog");
  view.unmount();
  await waitFor(() =>
    expect(calls.some((c) => c.operation === FileOperation.UploadBegin)).toBe(
      false,
    ),
  );
});
test("Escape cancels a conflict without uploading", async () => {
  existing("one.txt");
  await start(["one.txt"]);
  fireEvent(
    await screen.findByRole("dialog"),
    new Event("cancel", { cancelable: true }),
  );
  await screen.findByText(
    "Upload results: 0 completed, 0 skipped, 0 failed, 1 not uploaded.",
  );
});
test("a changed destination while the dialog is open fails instead of overwriting", async () => {
  existing("one.txt");
  const { user } = await start(["one.txt"]);
  await screen.findByRole("dialog");
  files.set("one.txt", { entry: entry("one.txt"), revision: "concurrent" });
  await choose(user, "Overwrite");
  await screen.findByText(
    "Upload results: 0 completed, 0 skipped, 1 failed, 0 not uploaded.",
  );
  expect(files.get("one.txt")?.revision).toBe("concurrent");
  expect(calls.some((c) => c.operation === FileOperation.UploadCommit)).toBe(
    false,
  );
});
test("a lost commit response is unconfirmed, not falsely failed or cancelled", async () => {
  commitError = new DOMException("Response lost", "AbortError");
  await start(["one.txt", "remaining.txt"]);
  await screen.findByText(
    "Upload completion could not be confirmed. Check the destination before retrying.",
  );
  expect(
    screen.getByText(
      "Upload results: 0 completed, 0 skipped, 0 failed, 1 not uploaded, 1 unconfirmed.",
    ),
  ).toBeDefined();
  expect(
    calls.filter((c) => c.operation === FileOperation.UploadBegin),
  ).toHaveLength(1);
});
test("overwrite-all makes explicit revision-checked replacements for every conflict", async () => {
  existing("one.txt");
  existing("two.txt");
  const { user } = await start(["one.txt", "two.txt"]);
  await choose(user, "Overwrite", true);
  await screen.findByText("2 files uploaded.");
  expect(
    calls
      .filter((c) => c.operation === FileOperation.UploadBegin)
      .map((c) => c.headers?.get("If-Match")),
  ).toEqual(['"original-one.txt"', '"original-two.txt"']);
});
test("large batches still check and report every duplicate rather than bypassing preflight", async () => {
  existing("one.txt");
  const { user } = await start(Array.from({ length: 1001 }, () => "one.txt"));
  await choose(user, "Skip", true);
  await screen.findByText(
    "Upload results: 0 completed, 1001 skipped, 0 failed, 0 not uploaded.",
  );
  expect(calls.filter((c) => c.operation === FileOperation.Stat)).toHaveLength(
    1001,
  );
  expect(calls.some((c) => c.operation === FileOperation.UploadBegin)).toBe(
    false,
  );
});
test("generated rename suggestions preserve extensions and dotfiles", () => {
  expect(
    availableFileName("world.tar.gz", new Set(["world copy.tar.gz"])),
  ).toBe("world copy 2.tar.gz");
  expect(availableFileName(".env", new Set())).toBe(".env copy");
});

test("a single upload conflict hides apply-to-all even when nonconflicting files follow", async () => {
  existing("one.txt");
  const { user } = await start(["one.txt", "fresh.txt"]);
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve upload conflict",
  });
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  await choose(user, "Skip");
  await screen.findByText(
    "Upload results: 1 completed, 1 skipped, 0 failed, 0 not uploaded.",
  );
});

test("apply-to-all disappears on the last upload conflict", async () => {
  existing("one.txt");
  existing("two.txt");
  const { user } = await start(["one.txt", "two.txt"]);
  let dialog = await screen.findByRole("dialog", {
    name: "Resolve upload conflict",
  });
  expect(within(dialog).getByRole("checkbox")).toBeDefined();
  await choose(user, "Skip");
  dialog = await screen.findByRole("dialog", {
    name: "Resolve upload conflict",
  });
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  await choose(user, "Skip");
  await screen.findByText(
    "Upload results: 0 completed, 2 skipped, 0 failed, 0 not uploaded.",
  );
});

test("rename rejects the original name even without a reservation and cannot confirm it", async () => {
  const onResolve = vi.fn();
  const user = userEvent.setup();
  render(
    <FileConflictDialog
      operation="upload"
      hasRemainingConflicts={false}
      conflict={{
        name: "one.txt",
        size: 3,
        existing: entry("one.txt"),
        duplicate: false,
        suggestedName: "one copy.txt",
      }}
      reserved={new Set()}
      onResolve={onResolve}
    />,
  );
  const dialog = screen.getByRole("dialog");
  await user.click(within(dialog).getByRole("radio", { name: "Rename" }));
  const input = within(dialog).getByRole("textbox", { name: "New filename" });
  await user.clear(input);
  await user.type(input, "one.txt");
  expect(
    within(dialog).getByRole<HTMLButtonElement>("button", { name: "Continue" })
      .disabled,
  ).toBe(true);
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
  expect(onResolve).not.toHaveBeenCalled();
  await user.clear(input);
  await user.type(input, "different.txt");
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
  expect(onResolve).toHaveBeenCalledWith({
    action: "rename",
    name: "different.txt",
    applyToAll: false,
  });
});

async function startExtraction(destination?: string) {
  existing("bundle.zip");
  existing("bundle", FileKind.Directory);
  const view = await start([]);
  const trigger = screen.getByRole("button", {
    name: "Actions for bundle.zip",
  });
  await view.user.click(trigger);
  // jsdom has no native popover API; browser tests exercise the real trigger.
  const menu = document.getElementById(trigger.getAttribute("popovertarget")!)!;
  menu.removeAttribute("popover");
  Object.assign(menu, { hidePopover: vi.fn() });
  await view.user.click(
    within(menu).getByRole("menuitem", { name: "Extract" }),
  );
  const dialog = screen.getByRole("dialog", { name: "Extract archive" });
  if (destination) {
    const input = within(dialog).getByRole("textbox", {
      name: "Destination folder",
    });
    await view.user.clear(input);
    await view.user.type(input, destination);
  }
  await view.user.click(
    within(dialog).getByRole("button", { name: "Extract" }),
  );
  return view;
}
function configureExtraction(names: string[] = ["one.txt"], completed = true) {
  extractionConflicts = names.map((name, index) => ({
    id: `conflict-${index}`,
    path: name,
    destination: `bundle/${name}`,
    kind: FileKind.File,
    size: 3,
    existing: entry(name),
  }));
  extractionState = {
    id: "",
    version: 1,
    state: names.length ? ExtractionState.Waiting : ExtractionState.Completed,
    expires_at: new Date(Date.now() + 900000).toISOString(),
    pending_conflicts: names.length,
    remaining_entries: names.length,
    outcomes: [
      ...(completed
        ? [
            {
              path: "fresh.txt",
              destination: "bundle/fresh.txt",
              status: ExtractionOutcomeStatus.Extracted,
            },
          ]
        : []),
      ...names.map((name) => ({
        path: name,
        destination: `bundle/${name}`,
        status: ExtractionOutcomeStatus.Pending,
      })),
    ],
    ...(extractionConflicts[0] ? { conflict: extractionConflicts[0] } : {}),
  };
}

test("existing destination directories are not conflicts; unrelated entries are already extracted", async () => {
  configureExtraction();
  existing("bundle/one.txt");
  const { user } = await startExtraction();
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  expect(
    within(dialog).getByText(/Choose what to do with one.txt/),
  ).toBeDefined();
  expect(
    screen.queryByRole("dialog", { name: "Extract into existing folder" }),
  ).toBeNull();
  expect(
    screen.queryByRole("dialog", { name: "Review extraction" }),
  ).toBeNull();
  expect(extractionState.outcomes[0]?.status).toBe("extracted");
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  await choose(user, "Overwrite", false, "extract");
  await screen.findByText(
    "Extraction results: 2 completed, 0 skipped, 0 failed, 0 not extracted.",
  );
  const decision = calls.find(
    (call) => call.operation === FileOperation.ExtractResolve,
  );
  expect(decision?.extraction).toMatchObject({
    conflict_id: "conflict-0",
    action: "overwrite",
  });
});
test("aborting a dispatched fresh-folder extraction reports unconfirmed completion", async () => {
  const implementation = vi.mocked(manageFiles).getMockImplementation()!;
  let dispatched = false;
  vi.mocked(manageFiles).mockImplementation(async (...args) => {
    if (args[1].operation === FileOperation.ExtractCancel) {
      calls.push(args[1]);
      throw new TypeError("Cancellation acknowledgement lost");
    }
    if (args[1].operation === FileOperation.ExtractStart) {
      dispatched = true;
      return new Promise((_, reject) => {
        args[2]!.addEventListener(
          "abort",
          () => reject(new DOMException("Response aborted", "AbortError")),
          { once: true },
        );
      });
    }
    return implementation(...args);
  });
  const { user } = await startExtraction("fresh folder");
  expect(dispatched).toBe(true);
  const dialog = screen.getByRole("dialog", { name: "Extract archive" });
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await screen.findByText(
    "Extraction completion could not be confirmed. Check the destination before retrying.",
  );
  expect(
    screen.queryByText("Extraction finished. Check the entry results below."),
  ).toBeNull();
  expect(
    screen.getByText(
      "Extraction results: 0 completed, 0 skipped, 0 failed, 0 not extracted, 1 unconfirmed.",
    ),
  ).toBeDefined();
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractCancel),
  ).toBe(true);
});

test("a fresh folder uses the observable extraction session with aggregate results", async () => {
  configureExtraction([]);
  await startExtraction("fresh folder");
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 0 failed, 0 not extracted.",
  );
  expect(
    calls.find((call) => call.operation === FileOperation.ExtractStart),
  ).toMatchObject({
    destination: "/fresh folder",
    extraction: { fresh: true },
  });
  expect(calls.some((call) => call.operation === FileOperation.Extract)).toBe(
    false,
  );
});

test("extraction without collisions completes without a destination question or final review", async () => {
  configureExtraction([]);
  await startExtraction();
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 0 failed, 0 not extracted.",
  );
  expect(
    calls.filter((call) => call.operation === FileOperation.ExtractStart),
  ).toHaveLength(1);
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractResolve),
  ).toBe(false);
});
test("apply-to-all handles known conflicts without affecting already extracted entries", async () => {
  configureExtraction(["one.txt", "two.txt"]);
  const { user } = await startExtraction();
  await choose(user, "Skip", true, "extract");
  await screen.findByText(
    "Extraction results: 1 completed, 2 skipped, 0 failed, 0 not extracted.",
  );
  expect(
    calls
      .filter((call) => call.operation === FileOperation.ExtractResolve)
      .map((call) => call.extraction?.action),
  ).toEqual(["skip", "skip"]);
});
test("the last extraction conflict hides apply-to-all", async () => {
  configureExtraction(["one.txt", "two.txt"]);
  const { user } = await startExtraction();
  await choose(user, "Skip", false, "extract");
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  await choose(user, "Skip", false, "extract");
  await screen.findByText(
    "Extraction results: 1 completed, 2 skipped, 0 failed, 0 not extracted.",
  );
});
test("extraction refuses file-over-directory overwrite and allows a new name", async () => {
  configureExtraction();
  extractionConflicts[0]!.existing = entry("one.txt", FileKind.Directory);
  const { user } = await startExtraction();
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  expect(
    within(dialog).getByRole<HTMLInputElement>("radio", { name: "Overwrite" })
      .disabled,
  ).toBe(true);
  await user.click(within(dialog).getByRole("radio", { name: "Rename" }));
  await user.click(within(dialog).getByRole("button", { name: "Continue" }));
  await screen.findByText(
    "Extraction results: 2 completed, 0 skipped, 0 failed, 0 not extracted.",
  );
  expect(
    calls.find((call) => call.operation === FileOperation.ExtractResolve)
      ?.extraction?.action,
  ).toBe("rename");
});
test("a stale overwrite requires another explicit answer even after apply-to-all", async () => {
  configureExtraction(["one.txt", "two.txt"]);
  let first = true;
  extractionAnswer = () => {
    if (first) {
      first = false;
      extractionConflicts[0] = {
        ...extractionConflicts[0]!,
        id: "changed-conflict",
        changed: true,
      };
      extractionState = {
        ...extractionState,
        version: extractionState.version + 1,
        conflict: extractionConflicts[0]!,
        message: "The destination changed. Review this conflict again.",
      };
      return true;
    }
    return false;
  };
  const { user } = await startExtraction();
  await choose(user, "Overwrite", true, "extract");
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  expect(
    within(dialog).getByText(
      "The destination changed. Review this conflict again.",
    ),
  ).toBeDefined();
  expect(
    calls.filter((call) => call.operation === FileOperation.ExtractResolve),
  ).toHaveLength(1);
  await choose(user, "Skip", false, "extract");
  await screen.findByText(
    "Extraction results: 2 completed, 1 skipped, 0 failed, 0 not extracted.",
  );
});
test("cancelling a conflict keeps completed entries and cancels only unresolved work", async () => {
  configureExtraction(["one.txt", "two.txt"]);
  const { user } = await startExtraction();
  const dialog = await screen.findByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 0 failed, 2 not extracted.",
  );
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractCancel),
  ).toBe(true);
});
test("unmounting while waiting sends cancellation instead of a conflict decision", async () => {
  configureExtraction();
  const { view } = await startExtraction();
  await screen.findByRole("dialog", { name: "Resolve extraction conflict" });
  view.unmount();
  await waitFor(() =>
    expect(
      calls.some((call) => call.operation === FileOperation.ExtractCancel),
    ).toBe(true),
  );
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractResolve),
  ).toBe(false);
});
test("a lost decision response is retried with the exact idempotent token", async () => {
  configureExtraction();
  let lost = true;
  extractionAfterAnswer = () => {
    if (lost) {
      lost = false;
      throw new TypeError("Failed to fetch");
    }
  };
  const { user } = await startExtraction();
  await choose(user, "Overwrite", false, "extract");
  await screen.findByText(
    "Extraction results: 2 completed, 0 skipped, 0 failed, 0 not extracted.",
  );
  const decisions = calls.filter(
    (call) => call.operation === FileOperation.ExtractResolve,
  );
  expect(decisions).toHaveLength(2);
  expect(decisions[0]?.extraction).toEqual(decisions[1]?.extraction);
});
test("late archive failure retains partial results and reports the failure", async () => {
  configureExtraction([]);
  extractionState.state = ExtractionState.Failed;
  extractionState.message =
    "Invalid archive checksum. Earlier entries were kept.";
  await startExtraction();
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 1 failed, 0 not extracted.",
  );
});

async function expectVisibleMessage(message: string) {
  const element = await screen.findByText(message);
  expect(isInaccessible(element)).toBe(false);
}

function expectExtractionRequests(
  destination: string,
  ...operations: FileOperation[]
) {
  const requests = calls.filter((call) =>
    call.operation.startsWith("extract."),
  );
  expect(
    requests
      .filter((call) => call.operation !== FileOperation.ExtractStatus)
      .map((call) => call.operation),
  ).toEqual(operations);
  const id = requests[0]?.extraction?.id;
  expect(id).toBeTruthy();
  for (const request of requests) {
    expect(request).toMatchObject({
      path: "/bundle.zip",
      destination,
      extraction: { id },
    });
  }
}

test.each([
  [
    ExtractionState.Failed,
    'Archive contains duplicate path "save.dat". Earlier entries were kept.',
  ],
  [ExtractionState.Expired, "Extraction expired while waiting for a response."],
] as const)(
  "partial extraction (%s) keeps completed entries and reports stopped work",
  async (state, message) => {
    configureExtraction();
    extractionState.state = state;
    extractionState.pending_conflicts = 0;
    extractionState.remaining_entries = 0;
    delete extractionState.conflict;
    extractionState.outcomes = extractionState.outcomes.map((item) => ({
      ...item,
      status:
        item.status === ExtractionOutcomeStatus.Pending
          ? ExtractionOutcomeStatus.Cancelled
          : item.status,
    }));
    extractionState.message = message;
    await startExtraction();
    await expectVisibleMessage(
      "Extraction results: 1 completed, 0 skipped, 1 failed, 1 not extracted.",
    );
    await expectVisibleMessage(
      "Some entries could not be extracted. Check the entry results; completed entries are kept.",
    );
    expect(
      screen.queryByText("Extraction finished. Check the entry results below."),
    ).toBeNull();
    expectExtractionRequests("/bundle", FileOperation.ExtractStart);
  },
);

test.each([false, true])(
  "confirmed scanner cancellation preserves encountered results (completed=%s) without a finished banner",
  async (completed) => {
    configureExtraction([], completed);
    extractionState.state = ExtractionState.Running;
    const { user } = await startExtraction();
    const dialog = screen.getByRole("dialog", { name: "Extract archive" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await expectVisibleMessage(
      `Extraction results: ${completed ? 1 : 0} completed, 0 skipped, 0 failed, 0 not extracted.`,
    );
    expect(
      screen.queryByRole("dialog", { name: "Extract archive" }),
    ).toBeNull();
    expectExtractionRequests(
      "/bundle",
      FileOperation.ExtractStart,
      FileOperation.ExtractCancel,
    );
    expect(
      screen.queryByText("Extraction finished. Check the entry results below."),
    ).toBeNull();
    expect(
      screen.queryByText(
        "Extraction completion could not be confirmed. Check the destination before retrying.",
      ),
    ).toBeNull();
  },
);

test.each([false, true])(
  "lost cancellation of an active scanner marks the operation unconfirmed (completed=%s)",
  async (completed) => {
    configureExtraction([], completed);
    extractionState.state = ExtractionState.Running;
    const implementation = vi.mocked(manageFiles).getMockImplementation()!;
    vi.mocked(manageFiles).mockImplementation(async (...args) => {
      if (args[1].operation === FileOperation.ExtractCancel) {
        calls.push(args[1]);
        throw new TypeError("Failed to fetch");
      }
      return implementation(...args);
    });
    const { user } = await startExtraction();
    const dialog = screen.getByRole("dialog", { name: "Extract archive" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await expectVisibleMessage(
      "Extraction completion could not be confirmed. Check the destination before retrying.",
    );
    expect(
      screen.queryByRole("dialog", { name: "Extract archive" }),
    ).toBeNull();
    expectExtractionRequests(
      "/bundle",
      FileOperation.ExtractStart,
      FileOperation.ExtractCancel,
    );
    expect(
      screen.queryByText("Extraction finished. Check the entry results below."),
    ).toBeNull();
    await expectVisibleMessage(
      `Extraction results: ${completed ? 1 : 0} completed, 0 skipped, 0 failed, 0 not extracted, 1 unconfirmed.`,
    );
  },
);

test("an open conflict dismisses itself on expiry without requiring a decision", async () => {
  configureExtraction();
  extractionState.expires_at = new Date(Date.now() + 100).toISOString();
  extractionOnStatus = () => {
    extractionState.version++;
    extractionState.state = ExtractionState.Expired;
    extractionState.pending_conflicts = 0;
    extractionState.remaining_entries = 0;
    delete extractionState.conflict;
    extractionState.outcomes = extractionState.outcomes.map((item) => ({
      ...item,
      status:
        item.status === ExtractionOutcomeStatus.Pending
          ? ExtractionOutcomeStatus.Cancelled
          : item.status,
    }));
    extractionState.message =
      "Extraction expired while waiting for a response.";
  };
  await startExtraction();
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 1 failed, 1 not extracted.",
  );
  expect(
    screen.queryByRole("dialog", { name: "Resolve extraction conflict" }),
  ).toBeNull();
  expect(
    calls.some(
      (call) =>
        call.operation === FileOperation.ExtractResolve ||
        call.operation === FileOperation.ExtractCancel,
    ),
  ).toBe(false);
});

test("a failed conflict observation closes the prompt and preserves results during cancellation", async () => {
  configureExtraction();
  extractionState.expires_at = new Date(Date.now() - 100).toISOString();
  extractionOnStatus = () => {
    throw new APIError("Could not observe extraction.", 403);
  };
  await startExtraction();
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 1 failed, 1 not extracted.",
  );
  expect(
    screen.queryByRole("dialog", { name: "Resolve extraction conflict" }),
  ).toBeNull();
  expect(screen.getByText(/Could not observe extraction\./)).toBeDefined();
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractResolve),
  ).toBe(false);
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractCancel),
  ).toBe(true);
});

test("an early browser deadline keeps the prompt open until the server confirms expiry", async () => {
  configureExtraction();
  extractionState.expires_at = new Date(Date.now() - 100).toISOString();
  let observations = 0;
  extractionOnStatus = () => {
    observations++;
    if (observations < 2) return;
    extractionState.version++;
    extractionState.state = ExtractionState.Expired;
    extractionState.pending_conflicts = 0;
    extractionState.remaining_entries = 0;
    delete extractionState.conflict;
    extractionState.outcomes = extractionState.outcomes.map((item) => ({
      ...item,
      status:
        item.status === ExtractionOutcomeStatus.Pending
          ? ExtractionOutcomeStatus.Cancelled
          : item.status,
    }));
  };
  await startExtraction();
  expect(
    await screen.findByRole("dialog", { name: "Resolve extraction conflict" }),
  ).toBeDefined();
  await screen.findByText(
    "Extraction results: 1 completed, 0 skipped, 1 failed, 1 not extracted.",
    {},
    { timeout: 3000 },
  );
  expect(observations).toBeGreaterThanOrEqual(2);
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractCancel),
  ).toBe(false);
});

test("aborting a conflict promise closes the dialog and releases its resolver", async () => {
  let resolve!: ResolveFileConflict;
  function Harness() {
    const conflicts = useFileConflicts();
    resolve = conflicts.createSession("extract");
    return conflicts.dialog;
  }
  render(<Harness />);
  const controller = new AbortController();
  const conflict = {
    name: "one.txt",
    size: 1,
    existing: entry("one.txt"),
    duplicate: false,
  };
  let pending!: ReturnType<ResolveFileConflict>;
  act(() => {
    pending = resolve(conflict, {
      reserved: new Set(),
      signal: controller.signal,
    });
  });
  await screen.findByRole("dialog", { name: "Resolve extraction conflict" });
  await act(async () => {
    controller.abort();
    expect(await pending).toBeNull();
  });
  expect(screen.queryByRole("dialog")).toBeNull();
  await expect(
    resolve(conflict, { reserved: new Set(), signal: controller.signal }),
  ).resolves.toBeNull();
  act(() => {
    pending = resolve(conflict, { reserved: new Set() });
  });
  await screen.findByRole("dialog", { name: "Resolve extraction conflict" });
  fireEvent(
    screen.getByRole("dialog"),
    new Event("cancel", { cancelable: true }),
  );
  await expect(pending).resolves.toBeNull();
});

test.each([".", "./"])(
  "destination %s extracts into the current folder without a root conflict",
  async (destination) => {
    configureExtraction([]);
    await startExtraction(destination);
    await expectVisibleMessage(
      "Extraction results: 1 completed, 0 skipped, 0 failed, 0 not extracted.",
    );
    expectExtractionRequests("/", FileOperation.ExtractStart);
    expect(
      screen.queryByRole("dialog", { name: "Resolve extraction conflict" }),
    ).toBeNull();
    expect(
      screen.queryByRole("dialog", { name: "Review extraction" }),
    ).toBeNull();
    expect(screen.queryByText(/Choose what to do with \//)).toBeNull();
  },
);
test("metadata failures do not fall back to blind extraction", async () => {
  configureExtraction();
  statError = new APIError("Permission denied.", 403);
  await startExtraction();
  await screen.findByText("Permission denied.");
  expect(
    calls.some((call) => call.operation === FileOperation.ExtractStart),
  ).toBe(false);
});
