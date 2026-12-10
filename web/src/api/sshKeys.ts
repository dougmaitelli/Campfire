import {
  apiDelete,
  apiFetch,
  apiJSON,
  readJSON,
  readJSONArray,
} from "./client";

const endpoint = "/api/v1/auth/profile/ssh-keys";
interface SSHKey {
  id: number;
  name: string;
  fingerprint: string;
}

export async function listSSHKeys(signal: AbortSignal) {
  return readJSONArray<SSHKey>(await apiFetch(endpoint, { signal }));
}
export async function addSSHKey(name: string, publicKey: string) {
  return readJSON<SSHKey>(
    await apiJSON(
      endpoint,
      { name, public_key: publicKey },
      { method: "POST" },
    ),
  );
}
export async function revokeSSHKey(id: number) {
  await apiDelete(`${endpoint}/${id}`);
}
