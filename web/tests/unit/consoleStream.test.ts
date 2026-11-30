import assert from "node:assert/strict";
import { test } from "vitest";
import i18n, { supportedLanguages } from "../../src/i18n";
import {
  connectConsole,
  type ConsoleStreamMode,
} from "../../src/components/servers/consoleStream";

class FakeEventSource extends EventTarget {
  CLOSED = 2;
  readyState = 1;
  onerror: ((event: Event) => void) | null = null;
  close() {
    this.readyState = this.CLOSED;
  }
  emit(type: string, value: unknown = {}) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(value) }));
  }
  disconnect() {
    this.readyState = 0;
    this.onerror?.(new Event("error"));
    // The browser only reconnects automatically if close() was not called.
    if (this.readyState !== this.CLOSED) this.emit("ready");
  }
}

function subscribe(mode: ConsoleStreamMode, preserveTimestamps = false) {
  const stream = new FakeEventSource();
  const connections: { label: string; tone: string }[] = [];
  const output: { content: string; replace: boolean }[] = [];
  let opened = 0;
  const close = connectConsole(
    {
      url: "/console/stream",
      mode,
      preserveTimestamps,
      onConnection: (value) => connections.push(value),
      onOutput: (content, replace) => output.push({ content, replace }),
    },
    () => {
      opened++;
      return stream as unknown as EventSource;
    },
  );
  return { stream, connections, output, close, opened };
}

test("completed stopped-server logs close the stream and stay steady", () => {
  const { stream, connections, output } = subscribe("snapshot");
  stream.emit("ready");
  stream.emit("output", { content: "Install Complete\n" });
  stream.emit("ended", { end: true });
  assert.equal(stream.readyState, stream.CLOSED);
  assert.deepEqual(
    connections.map((value) => value.label),
    ["Loading logs…", "Stopped"],
  );
  assert.deepEqual(output, [
    { content: "", replace: true },
    { content: "Install Complete\n", replace: false },
  ]);
});

test("failed stopped-server log requests do not automatically reconnect", () => {
  const { stream, connections, output } = subscribe("snapshot");
  stream.disconnect();
  assert.equal(stream.readyState, stream.CLOSED);
  assert.equal(connections.at(-1)?.label, "Logs unavailable");
  assert.deepEqual(output, []);
});

test("live reconnect resets the terminal even when the new replay is empty", () => {
  const { stream, output, close } = subscribe("live");
  stream.emit("ready");
  stream.emit("output", { content: "Running\n" });
  stream.disconnect();
  assert.notEqual(stream.readyState, stream.CLOSED);
  assert.deepEqual(output, [
    { content: "", replace: true },
    { content: "Running\n", replace: false },
    { content: "", replace: true },
  ]);
  stream.emit("output", { content: "Running again\n" });
  assert.equal(output.at(-1)?.replace, false);
  close();
  assert.equal(stream.readyState, stream.CLOSED);
});

test("Spark stream preserves dates across midnight and equal times on different days", () => {
  const { stream, output } = subscribe("live", true);
  stream.emit("ready");
  const content =
    "2026-03-01T08:00:00Z INFO · Spark connected\n2026-03-02T08:00:00Z INFO · Spark connected\n";
  stream.emit("output", { content });
  assert.equal(output.at(-1)?.content, content);
});

test.each(supportedLanguages)(
  "stream states use the selected catalog (%s) without changing game output",
  async (lang) => {
    await i18n.changeLanguage(lang);
    const live = subscribe("live");
    live.stream.emit("output", { content: "Original game output" });
    assert.equal(live.output.at(-1)?.content, "Original game output");
    live.stream.dispatchEvent(
      new MessageEvent("output", { data: "malformed" }),
    );
    assert.equal(
      live.connections.at(-1)?.label,
      i18n.t("consoleStream.invalidOutput"),
    );
    live.stream.emit("ended");
    assert.equal(
      live.connections.at(-1)?.label,
      i18n.t("consoleStream.waitingForOutput"),
    );
    live.stream.emit("denied");
    assert.equal(
      live.connections.at(-1)?.label,
      i18n.t("consoleStream.accessEnded"),
    );
    const snapshot = subscribe("snapshot");
    snapshot.stream.emit("ended");
    assert.equal(snapshot.connections.at(-1)?.label, i18n.t("common.stopped"));
  },
);

test("waiting for runtime status does not open a stream", () => {
  const { opened, connections } = subscribe("waiting");
  assert.equal(opened, 0);
  assert.equal(connections.at(-1)?.label, "Waiting for server status…");
});

test("a new operation can open a live stream after stopped logs finish", () => {
  const idle = subscribe("snapshot");
  idle.stream.emit("ended");
  const active = subscribe("live");
  active.stream.emit("ready");
  active.stream.emit("output", { content: "Installing again\n" });
  assert.equal(active.connections.at(-1)?.label, "Live");
  assert.deepEqual(active.output, [
    { content: "", replace: true },
    { content: "Installing again\n", replace: false },
  ]);
  active.close();
});
