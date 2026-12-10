import i18n from "../i18n";
import { apiFetch, apiJSON, expectStatus, readJSON } from "./client";

export interface MFAStatus {
  enabled: boolean;
  available: boolean;
  recovery_remaining: number;
  devices: MFADevice[];
}
export interface MFADevice {
  id: string;
  name: string;
  created_at: number;
}
export interface MFAEnrollment {
  secret: string;
  uri: string;
  qr_code: string;
  expires_at: number;
}
function unexpected(): never {
  throw new Error(i18n.t("mfa.unexpectedResponse"));
}
export async function readMFA(signal: AbortSignal): Promise<MFAStatus> {
  return readJSON<MFAStatus>(await apiFetch("/api/v1/auth/mfa", { signal }));
}
export async function beginMFA(name: string): Promise<MFAEnrollment> {
  const body = await readJSON<MFAEnrollment>(
    await apiJSON("/api/v1/auth/mfa/enroll", { name }),
  );
  if (!body.qr_code.startsWith("data:image/png;base64,")) return unexpected();
  return body;
}
export async function confirmMFA(code: string): Promise<string[]> {
  const body = await readJSON<{ recovery_codes: string[] }>(
    await apiJSON("/api/v1/auth/mfa/confirm", { code }),
  );
  return body.recovery_codes;
}
export async function resetUserMFA(id: number): Promise<void> {
  const response = await apiJSON(`/api/v1/users/${id}/reset-2fa`, {});
  await expectStatus(response, 204);
}
export async function removeMFADevice(id: string, code: string): Promise<void> {
  const response = await apiJSON(
    `/api/v1/auth/mfa/devices/${encodeURIComponent(id)}`,
    { code },
    { method: "DELETE" },
  );
  await expectStatus(response, 204);
}
