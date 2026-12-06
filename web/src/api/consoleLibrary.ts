import { apiFetch, apiJSON, readJSON } from "./client";
import { isRecord } from "../utils/validation";
import i18n from "../i18n";

const base = (id: string) =>
  `/api/v1/servers/${encodeURIComponent(id)}/console`;
export type Snippet = { id: number; name: string; command: string };
export type HistoryItem = {
  id: number;
  username: string;
  created_at: string;
  command: string;
};
function isSnippet(v: unknown): v is Snippet {
  return (
    isRecord(v) &&
    typeof v.id === "number" &&
    typeof v.name === "string" &&
    typeof v.command === "string"
  );
}
function isHistoryItem(v: unknown): v is HistoryItem {
  return (
    isRecord(v) &&
    typeof v.id === "number" &&
    typeof v.username === "string" &&
    typeof v.created_at === "string" &&
    typeof v.command === "string"
  );
}
function invalid(): never {
  throw new Error(i18n.t("serverTerminal.invalidLibrary"));
}
export async function snippets(id: string): Promise<Snippet[]> {
  const body = await readJSON(await apiFetch(`${base(id)}/snippets`));
  return Array.isArray(body) && body.every(isSnippet) ? body : invalid();
}
export async function saveSnippet(id: string, name: string, command: string) {
  const body = await readJSON(
    await apiJSON(`${base(id)}/snippets`, { name, command }),
  );
  return isSnippet(body) ? body : invalid();
}
export async function deleteSnippet(id: string, snippet: number) {
  await readJSON(
    await apiFetch(`${base(id)}/snippets/${snippet}`, { method: "DELETE" }),
  );
}
export async function commandHistory(id: string): Promise<HistoryItem[]> {
  const body = await readJSON(await apiFetch(`${base(id)}/history`));
  return Array.isArray(body) && body.every(isHistoryItem) ? body : invalid();
}
