import {
  apiFetch,
  apiJSON,
  API_REQUEST_TIMEOUT_MS,
  expectStatus,
  readJSON,
} from "./client";

const url = "/api/v1/auth/profile/push";
const owner = "campfire.push.owner";
const off = "campfire.push.off";
const deviceEndpoint = "campfire.push.endpoint";

// Serialize browser subscription changes across logout and authenticated trees.
let queued: Promise<void> = Promise.resolve();

export function queueDevicePush(operation: () => Promise<void>) {
  queued = queued.then(operation);
  return queued;
}

export function unsubscribeOnLogout(loggedOut: Promise<void>) {
  // Reserve our place before a 401 can trigger a new sign-in.
  return queueDevicePush(async () => {
    try {
      await loggedOut;
      if (!("serviceWorker" in navigator)) return;
      const registration = await navigator.serviceWorker.getRegistration("/");
      if (registration && "pushManager" in registration) {
        const sub = await registration.pushManager.getSubscription();
        if (sub) await unsubscribe(sub);
      }
      localStorage.removeItem(owner);
      localStorage.removeItem(deviceEndpoint);
    } catch {
      // The caller handles server errors. Browser cleanup is best effort and
      // must not turn a completed logout into a failed one.
    }
  });
}

function requestSignal(signal: AbortSignal) {
  return AbortSignal.any([signal, AbortSignal.timeout(API_REQUEST_TIMEOUT_MS)]);
}

export function deviceOptedOut() {
  return localStorage.getItem(off) !== null;
}

export function setDeviceOptOut(disabled: boolean) {
  if (disabled) localStorage.setItem(off, "1");
  else localStorage.removeItem(off);
}

export function installed() {
  return (
    (typeof window.matchMedia === "function" &&
      window.matchMedia("(display-mode: standalone)").matches) ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true
  );
}

export function supportsPush() {
  return (
    window.isSecureContext &&
    "serviceWorker" in navigator &&
    "PushManager" in window &&
    "Notification" in window &&
    typeof Notification.requestPermission === "function"
  );
}

async function unsubscribe(subscription: PushSubscription) {
  if (!(await subscription.unsubscribe()))
    throw new Error("Unsubscribe failed");
}

export async function disablePush(signal: AbortSignal) {
  const registration = await navigator.serviceWorker.getRegistration("/");
  const sub = await registration?.pushManager.getSubscription();
  signal.throwIfAborted();
  if (sub) localStorage.setItem(deviceEndpoint, sub.endpoint);
  const endpoint = localStorage.getItem(deviceEndpoint);
  if (endpoint) {
    // Revoke locally even when the panel is unreachable. Keep the endpoint to
    // retry the server-side deletion on the next visit.
    try {
      await expectStatus(
        await apiJSON(
          url,
          { endpoint },
          { method: "DELETE", signal: requestSignal(signal) },
        ),
        204,
      );
    } finally {
      if (sub) await unsubscribe(sub);
    }
    localStorage.removeItem(deviceEndpoint);
  }
  localStorage.removeItem(owner);
}

export async function enablePush(user: number, signal: AbortSignal) {
  const { public_key: encoded } = await readJSON<{ public_key: string }>(
    await apiFetch(url, { signal: requestSignal(signal) }),
  );
  const key = Uint8Array.from(
    atob(encoded.replace(/-/g, "+").replace(/_/g, "/")),
    (c) => c.charCodeAt(0),
  );
  signal.throwIfAborted();
  await navigator.serviceWorker.register("/service-worker.js", { scope: "/" });
  const { pushManager } = await navigator.serviceWorker.ready;
  let sub = await pushManager.getSubscription();
  signal.throwIfAborted();
  const existing = sub?.options.applicationServerKey;
  if (
    sub &&
    (localStorage.getItem(owner) !== String(user) ||
      !existing ||
      existing.byteLength !== key.length ||
      !new Uint8Array(existing).every((v, i) => v === key[i]))
  ) {
    await unsubscribe(sub);
    sub = null;
  }
  for (let attempt = 0; ; attempt++) {
    signal.throwIfAborted();
    sub ??= await pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: key,
    });
    const { endpoint, keys } = sub.toJSON();
    const response = await apiJSON(
      url,
      { endpoint, keys },
      { method: "PUT", signal: requestSignal(signal) },
    );
    if (response.status !== 409 || attempt > 0) {
      await expectStatus(response, 204);
      localStorage.setItem(owner, String(user));
      localStorage.setItem(deviceEndpoint, sub.endpoint);
      return;
    }
    await unsubscribe(sub);
    sub = null;
  }
}
