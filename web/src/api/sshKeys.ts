import i18n from "../i18n";
import { isRecord } from "../utils/validation";
import { apiFetch, apiJSON, readJSON } from "./client";

const endpoint = "/api/v1/auth/profile/ssh-keys";
interface SSHKey {
  id: number;
  name: string;
  fingerprint: string;
}
function isKey(value: unknown): value is SSHKey {
  return (
    isRecord(value) &&
    typeof value.id === "number" &&
    Number.isSafeInteger(value.id) &&
    value.id > 0 &&
    typeof value.name === "string" &&
    typeof value.fingerprint === "string"
  );
}
export async function listSSHKeys(signal: AbortSignal) {
  const body = await readJSON(await apiFetch(endpoint, { signal }));
  if (!Array.isArray(body) || !body.every(isKey))
    throw new Error(i18n.t("sshKeys.failed"));
  return body;
}
export async function addSSHKey(name: string, publicKey: string) {
  const body = await readJSON(
    await apiJSON(
      endpoint,
      { name, public_key: publicKey },
      { method: "POST" },
    ),
  );
  if (!isKey(body)) throw new Error(i18n.t("sshKeys.failed"));
  return body;
}
export async function revokeSSHKey(id: number) {
  const res = await apiFetch(`${endpoint}/${id}`, { method: "DELETE" });
  if (res.status !== 204) await readJSON(res);
}
