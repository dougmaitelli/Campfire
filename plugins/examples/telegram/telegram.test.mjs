import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { test } from "node:test";

const archive = process.env.CAMPFIRE_TELEGRAM_PACKAGE;
assert.ok(archive, "Run make test-plugin-sdk to build and test the package");
const wasm = new WebAssembly.Module(
  execFileSync("unzip", ["-p", archive, "plugin.wasm"]),
);

// Exercise the packaged entry point with the v1 read, header and http imports.
// No sockets, credentials, Campfire process or Telegram account are involved.
function capture(overrides = {}, status = 200) {
  const values = {
    "setting.bot_token": "123:local_capture-ONLY",
    "setting.chat_id": "-123",
    "event.server_id": "srv-1",
    "event.title": "Server backup succeeded",
    ...overrides,
  };
  const requests = [];
  const headers = {};
  const decoder = new TextDecoder("utf-8", { fatal: true });
  const bytes = (ptr, size) => new Uint8Array(memory.buffer, ptr, size);
  const text = (ptr, size) => decoder.decode(bytes(ptr, size));
  const { memory, handle } = new WebAssembly.Instance(wasm, {
    campfire: {
      read(ptr, size, out, capacity) {
        const value = values[text(ptr, size)];
        if (value === undefined) return -1;
        const data = Buffer.from(value);
        if (data.length <= capacity) bytes(out, capacity).set(data);
        return data.length;
      },
      header(name, nameLen, value, valueLen) {
        if (requests.length) return -1;
        headers[text(name, nameLen)] = text(value, valueLen);
        return 0;
      },
      http(method, url, urlLen, body, bodyLen) {
        assert.equal(method, 2, "Telegram requires POST");
        requests.push({
          headers: { ...headers },
          url: text(url, urlLen),
          json: JSON.parse(text(body, bodyLen)),
        });
        return status;
      },
    },
  }).exports;
  return { result: handle(), requests };
}

test("a backup sends one plain-text message without exposing the token in the body", () => {
  assert.deepEqual(capture(), {
    result: 0,
    requests: [
      {
        headers: { "Content-Type": "application/json" },
        url: "https://api.telegram.org/bot123:local_capture-ONLY/sendMessage",
        json: {
          chat_id: "-123",
          text: "[srv-1] Server backup succeeded",
          link_preview_options: { is_disabled: true },
        },
      },
    ],
  });
});

test("JSON escaping preserves field boundaries and UTF-8 at Telegram's limit", () => {
  const title = 'Stopped "A\\B"\n<server>';
  const prefix = `[srv-1] ${title}\n`;
  const body = "\t".repeat(4095 - prefix.length);
  const { requests } = capture({
    "setting.chat_id": "@updates",
    "event.title": title,
    "event.body": `${body}ção`,
  });
  assert.equal(requests[0].json.chat_id, "@updates");
  assert.equal(requests[0].json.text, prefix + body);
});

test("missing, oversize or path-altering input fails before sending", () => {
  for (const invalid of [
    { "setting.bot_token": "123:secret/anotherMethod?" },
    { "setting.bot_token": "a".repeat(257) },
    { "setting.chat_id": "" },
    { "event.server_id": undefined },
    { "event.title": "a".repeat(1025) },
  ]) {
    assert.deepEqual(capture(invalid), { result: 1, requests: [] });
  }
});

test("request a retry only for rate limiting, never resend in one invocation", () => {
  for (const [status, expected] of [
    [429, 2],
    [401, 1],
    [500, 1],
    [-1, 1],
  ]) {
    const { result, requests } = capture({}, status);
    assert.equal(result, expected);
    assert.equal(requests.length, 1);
  }
});
