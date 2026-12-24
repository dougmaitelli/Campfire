import assert from "node:assert/strict";
import test from "node:test";
import { checkReference, readSources } from "./check-api-reference.mjs";

const sources = readSources();
const { routes, permissions, handler, model, reference } = sources;

test("the current API reference passes", () => checkReference(sources));

test("a prose link is not another table row", () => {
  checkReference({
    ...sources,
    reference: reference + "\nSee `GET /servers/{id}/console/snippets`.",
  });
});

function rejects(name, error, changes) {
  test(name, () => {
    assert.throws(() => checkReference({ ...sources, ...changes }), error);
  });
}

rejects(
  "unrelated routes still need documentation",
  /Missing .*GET \/servers\nNo matching .*GET \/unexpected/,
  {
    reference: reference.replace("| `GET /servers`", "| `GET /unexpected`"),
  },
);

const grant = 'snippets", accessperm.ServerConsoleWrite';
rejects("wrong grant", /GET .*snippets.*server.console.read/, {
  routes: routes.replace(grant, 'snippets", accessperm.ServerConsoleRead'),
});
rejects("missing grant", /GET .*snippets.*missing server grant/, {
  routes: routes.replace(grant, 'snippets"'),
});
rejects("changed permission value", /POST .*snippets.*server.new/, {
  permissions: permissions.replace('"server.console.write"', '"server.new"'),
});
rejects("missing scope", /POST .*snippets.*scope/, {
  reference: reference.replace(
    /(`POST .*?snippets` *\| *)`server.console.write`/,
    "$1",
  ),
});

const deletion = /^.*DELETE .*console\/snippets.*$/m;
rejects(
  "selected route removed from both sides",
  /DELETE .*snippets.*registration/,
  {
    routes: routes.replace(deletion, ""),
    reference: reference.replace(deletion, ""),
  },
);

rejects("renamed request field", /POST .*snippets.*request/, {
  handler: handler.replace('json:"command"', 'json:"cmd"'),
});
rejects("wrong request example", /POST .*snippets.*request/, {
  reference: reference.replace('"name":"Players"', '"title":"Players"'),
});
rejects("renamed response field", /POST .*snippets.*response/, {
  model: model.replace('json:"id"', 'json:"number"'),
});
rejects("changed response type", /POST .*snippets.*response/, {
  model: model.replace("int64 ", "string "),
});
rejects("wrong list envelope", /GET .*snippets.*response/, {
  reference: reference.replace(/`\[(\{"id":1,.*?)\]`/, "`$1`"),
});
rejects("extra delete field", /DELETE .*snippets.*response/, {
  reference: reference.replace(
    /(`DELETE .*?snippets.*?`200` *\| *)`\{\}`/,
    '$1`{"ok":true}`',
  ),
});
