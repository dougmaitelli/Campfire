import { type User } from "./access";
import { apiFetch, apiJSON, readJSON } from "./client";

export async function readProfile(signal: AbortSignal) {
  const body = await readJSON<{ user: User; local_password: boolean }>(
    await apiFetch("/api/v1/auth/profile", { signal }),
  );
  return { user: body.user, localPassword: body.local_password };
}
export async function saveProfile(
  name: string | undefined,
  email: string | undefined,
  password: string,
  currentPassword: string,
  code: string,
  language?: string,
) {
  return readJSON<User>(
    await apiJSON(
      "/api/v1/auth/profile",
      {
        name,
        email,
        language,
        password,
        current_password: currentPassword,
        code,
      },
      { method: "PUT" },
    ),
  );
}
