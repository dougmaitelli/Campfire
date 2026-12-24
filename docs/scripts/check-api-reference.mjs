import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";

export function readSources() {
  const panel = new URL("../../backend/internal/campfire/", import.meta.url);
  const pages = new URL("../api/", import.meta.url);
  const read = (file) => readFileSync(new URL(file, panel), "utf8");
  return {
    routes: read("api/routes.go"),
    permissions: read("permissions/identifiers.go"),
    handler: read("api/console_library.go"),
    model: read("database/console.go"),
    reference: readdirSync(pages)
      .filter((file) => file.endsWith(".md"))
      .map((file) => readFileSync(new URL(file, pages), "utf8"))
      .join("\n"),
  };
}

function checkRoutes(routes, reference) {
  const registered = new Set();
  const documented = new Set();
  for (const match of routes.matchAll(/"([A-Z]+) \/api\/v1(\/[^"]*)"/g)) {
    registered.add(`${match[1]} ${match[2]}`);
  }
  for (const match of reference.matchAll(
    /\|[ \t]*`([A-Z]+ \/[^`\s]+)`[ \t]*\|/g,
  )) {
    documented.add(match[1]);
  }
  const errors = [];
  for (const route of registered.difference(documented)) {
    errors.push(`Missing from the panel API reference: ${route}`);
  }
  for (const route of documented.difference(registered)) {
    errors.push(`No matching panel API route: ${route}`);
  }
  if (errors.length) assert.fail(errors.join("\n"));
}

// Only the flat, tagged fields in the snippet request and result are in scope.
function checkObject(value, fields, label) {
  const expected = {};
  for (const [, type, key] of fields.matchAll(/(\w+)\s+`json:"([^"]+)"/g)) {
    if (key !== "-") expected[key] = type === "int64" ? "number" : type;
  }
  assert.deepEqual(
    Object.fromEntries(Object.entries(value).map(([k, v]) => [k, typeof v])),
    expected,
    label,
  );
}

export function checkReference({
  routes,
  permissions,
  handler,
  model,
  reference,
}) {
  checkRoutes(routes, reference);

  // Only direct server registrations for the shared consoleSnippets handler.
  const grants = new Map();
  for (const [, method, path, key] of routes.matchAll(
    /^\s*server\("([A-Z]+) \/api\/v1([^"]+)", accessperm\.(\w+), "[^"]*", a\.consoleSnippets\)$/gm,
  )) {
    grants.set(`${method} ${path}`, key);
  }
  const input = handler.match(
    /case http\.MethodPost:\s+var input struct \{([^}]+)\}/,
  )?.[1];
  const snippet = model.match(/type ConsoleSnippet struct \{([^}]+)\}/)?.[1];
  assert(input, "Missing console snippet request struct");
  assert(snippet, "Missing console snippet response struct");
  const snippets = "/servers/{id}/console/snippets";
  for (const method of ["POST", "GET", "DELETE"]) {
    const path = method === "DELETE" ? `${snippets}/{snippet}` : snippets;
    const route = `${method} ${path}`;
    const key = grants.get(route);
    assert(key, `${route}: missing server grant or snippet registration`);
    const scope = permissions.match(
      new RegExp(`^\\s*${key}\\s*=\\s*"([^"]+)"`, "m"),
    )?.[1];
    assert(scope, `${route}: unknown permission ${key}`);
    const rows = reference
      .split("\n")
      .filter((line) => line.startsWith(`| \`${route}\``));
    assert.equal(rows.length, 1, `${route}: expected one reference row`);
    const cells = rows[0].split("|").map((cell) => cell.trim());
    assert.equal(cells[2], `\`${scope}\``, `${route}: expected scope ${scope}`);
    if (method === "POST") {
      checkObject(
        JSON.parse(cells[3].slice(1, -1)),
        input,
        `${route}: request`,
      );
    } else {
      assert.equal(cells[3], "—", `${route}: unexpected request body`);
    }

    const response = JSON.parse(cells[5].slice(1, -1));
    const label = `${route}: response`;
    if (method === "DELETE") {
      assert.deepEqual(response, {}, label);
    } else if (method === "GET") {
      assert(Array.isArray(response) && response.length === 1, label);
      checkObject(response[0], snippet, label);
    } else {
      checkObject(response, snippet, label);
    }
  }
}

if (import.meta.main) checkReference(readSources());
