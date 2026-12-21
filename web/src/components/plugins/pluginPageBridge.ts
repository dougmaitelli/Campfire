import { getPluginPageServer, type PluginPage } from "../../api/pluginPages";
import {
  listServerPluginActions,
  runServerPluginAction,
  type PluginActionSummary,
} from "../../api/plugins";
import { APIError } from "../../api/client";
import { RequestTimeout } from "../../config/policies";
import sdk from "./pluginPageSDK.js?raw";

const second = 1000;
const confirmationTimeout = 60 * second;
const replyGrace = 5 * second;
const limits = {
  pending: 8,
  requestsPerSecond: 16,
  messagesPerSecond: 32,
  readTimeout: RequestTimeout.Read + replyGrace,
  actionTimeout:
    RequestTimeout.Read +
    confirmationTimeout +
    RequestTimeout.Default +
    replyGrace,
};

export type PageFailure = "interrupted" | "timeout" | "overloaded";

type Request = { id: number; method: string; action?: unknown };

function isRequest(value: unknown): value is Request {
  return (
    value !== null &&
    typeof value === "object" &&
    "id" in value &&
    typeof value.id === "number" &&
    Number.isSafeInteger(value.id) &&
    "method" in value &&
    typeof value.method === "string"
  );
}

// Start the cache window on completion, not dispatch: a slow read is still
// the only in-flight request. A failed read also observes the cooldown.
function serverSnapshot(
  page: PluginPage,
  serverID: string,
  signal: AbortSignal,
) {
  let snapshot: Promise<unknown> | undefined;
  let expires = 0;
  return () => {
    if (!snapshot || performance.now() >= expires) {
      expires = Infinity;
      snapshot = getPluginPageServer(
        page,
        serverID,
        AbortSignal.any([signal, AbortSignal.timeout(RequestTimeout.Read)]),
      ).finally(() => {
        expires = performance.now() + second;
      });
    }
    return snapshot;
  };
}

// The guest supplies no URLs, revisions, server or plugin IDs. Only a private
// port from this document can request work; no window-level RPC listener.
export function connectPluginPage(
  shell: Window,
  page: PluginPage,
  serverID: string | undefined,
  html: string,
  confirm: (action: PluginActionSummary) => Promise<boolean>,
  ready: () => void,
  fail: (reason: PageFailure) => void,
) {
  const { port1: control, port2 } = new MessageChannel();
  const controller = new AbortController();
  const { signal } = controller;
  const read =
    serverID && page.location === "server"
      ? serverSnapshot(page, serverID, signal)
      : undefined;
  let guest: MessagePort | undefined;
  let confirming = false;
  let clickExpires = 0;
  let confirmationTimer: number | undefined;

  function close() {
    controller.abort();
    clearTimeout(confirmationTimer);
    control.close();
    guest?.close();
  }

  function stop(reason: PageFailure) {
    close();
    fail(reason);
  }

  async function request(message: Request) {
    if (!serverID || !read) throw new Error("unavailable");
    if (message.method === "server.get") return read();

    // Consume before any await. A click in the panel (including Cancel) may
    // activate the parent, but cannot mint a new click on this private port.
    const clicked = performance.now() < clickExpires;
    clickExpires = 0;
    if (
      message.method !== "actions.run" ||
      typeof message.action !== "string" ||
      message.action.length > 64 ||
      confirming ||
      !clicked ||
      !navigator.userActivation.isActive
    )
      throw new Error("unavailable");

    confirming = true;
    try {
      const plugins = await listServerPluginActions(
        serverID,
        AbortSignal.any([signal, AbortSignal.timeout(RequestTimeout.Read)]),
      );
      const plugin = plugins.find(
        (item) =>
          item.plugin_id === page.plugin_id && item.revision === page.revision,
      );
      const action = plugin?.actions.find(({ id }) => id === message.action);
      signal.throwIfAborted();
      if (!plugin || !action) throw new Error("unavailable");
      confirmationTimer = window.setTimeout(
        () => stop("timeout"),
        confirmationTimeout,
      );
      const accepted = await confirm(action);
      clearTimeout(confirmationTimer);
      signal.throwIfAborted();
      if (!accepted) return false;
      await runServerPluginAction(serverID, plugin, action.id);
      return true;
    } finally {
      confirming = false;
    }
  }

  control.onmessage = (event: MessageEvent<unknown>) => {
    if (signal.aborted) return;
    if (event.data !== "ready" || guest || !event.ports[0]) {
      stop("interrupted");
      return;
    }
    const port = event.ports[0];
    guest = port;
    ready();
    let pending = 0;
    let messages = 0;
    let requests = 0;
    let resetAt = 0;
    port.onmessage = ({ data }: MessageEvent<unknown>) => {
      if (signal.aborted) return;
      const now = performance.now();
      if (now >= resetAt) {
        resetAt = now + second;
        messages = 0;
        requests = 0;
      }
      // Bound even malformed traffic and the cost of sending rejections.
      if (++messages > limits.messagesPerSecond) return stop("overloaded");
      if (data === "click") {
        if (!confirming) clickExpires = now + second;
        return;
      }
      if (!isRequest(data)) return;
      const { id } = data;
      if (++requests > limits.requestsPerSecond || pending >= limits.pending) {
        clickExpires = 0;
        port.postMessage({ id, error: "rate_limited" });
        return;
      }
      pending++;
      void respond(data);
    };

    async function respond(message: Request) {
      const { id } = message;
      try {
        const result = await request(message);
        if (!signal.aborted) port.postMessage({ id, result });
      } catch (error) {
        if (!signal.aborted)
          port.postMessage({
            id,
            error:
              error instanceof APIError && error.status === 429
                ? "rate_limited"
                : "unavailable",
          });
      } finally {
        pending--;
      }
    }
  };

  const metadata = encodeURIComponent(
    JSON.stringify({
      id: page.id,
      name: page.name,
      location: page.location,
      plugin_id: page.plugin_id,
    }),
  );
  // Only the trusted, opaque-origin container receives this transfer. Never
  // assign package HTML to a DOM element in the panel document.
  shell.postMessage(
    {
      title: page.name,
      document: `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><script data-page="${metadata}" data-limits='${JSON.stringify(limits)}'>${sdk}</script>${html}`,
    },
    "*",
    [port2],
  );
  return close;
}
