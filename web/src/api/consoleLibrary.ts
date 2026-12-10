import {
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";

const base = (id: string) =>
  `/api/v1/servers/${encodeURIComponent(id)}/console`;
export type Snippet = { id: number; name: string; command: string };
export type HistoryItem = {
  id: number;
  username: string;
  created_at: string;
  command: string;
};

export async function snippets(id: string): Promise<Snippet[]> {
  return readJSONArray<Snippet>(await apiFetch(`${base(id)}/snippets`));
}
export async function saveSnippet(id: string, name: string, command: string) {
  return readJSON<Snippet>(
    await apiJSON(`${base(id)}/snippets`, { name, command }),
  );
}
export async function deleteSnippet(id: string, snippet: number) {
  const response = await apiFetch(`${base(id)}/snippets/${snippet}`, {
    method: "DELETE",
  });
  await readJSON(await expectStatus(response, 200));
}
export async function commandHistory(id: string): Promise<HistoryItem[]> {
  return readJSONArray<HistoryItem>(await apiFetch(`${base(id)}/history`));
}
