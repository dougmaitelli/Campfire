import i18n from "../../i18n";
import { normalizeFileName } from "./fileNames";

export function join(directory: string, name: string) {
  return `${directory}${name}`;
}

export function entryName(value: string | null): string | null {
  if (value === null) return null;
  const name = normalizeFileName(value);
  if (name === null)
    throw new Error(
      i18n.t("serverFileBrowser.enterAFileOrFolderNameWithoutSlashesOrControl"),
    );
  return name;
}
