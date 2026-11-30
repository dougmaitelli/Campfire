import { it, expect } from "vitest";
import {
  indexFolderSizes,
  sizedListing,
} from "../../src/components/files/folderSizes";
import { FileKind } from "../../src/contracts/domains";
import type { FileEntry } from "../../src/api/files";

it("adds only folder totals, preserving live file sizes, membership and order", () => {
  const file: FileEntry = {
    name: "log",
    kind: FileKind.File,
    size: 7,
    modified_at: "2026-01-01",
  };
  const dir = { ...file, name: "world", kind: FileKind.Directory, size: 0 };
  const cache = indexFolderSizes({
    server_id: "s",
    path: "/",
    entries: [
      { ...dir, folder_bytes: 100 },
      { ...dir, name: "removed", folder_bytes: 90 },
      { ...file, size: 3 },
    ],
  });
  expect(sizedListing([file, dir], cache.folders)).toEqual([
    file,
    { ...dir, folder_bytes: 100 },
  ]);
});
