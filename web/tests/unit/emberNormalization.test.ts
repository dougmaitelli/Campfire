import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import {
  CURRENT_EMBER_SCHEMA,
  type Ember,
  normalizeEmber,
} from "../../src/contracts/ember";
import { NetworkProtocol } from "../../src/contracts/domains";
import { completeEmber } from "../fixtures/ember";

type Definition = Pick<Ember, "schema" | "required_ports">;
const examples: { name: string; input: Definition; expected: Definition }[] =
  JSON.parse(
    readFileSync(
      "../backend/internal/shared/model/testdata/ember_normalization.json",
      "utf8",
    ),
  );

test.each(examples)("$name", ({ input, expected }) => {
  const base = completeEmber();
  delete base.required_ports;
  const source = { ...base, ...input };
  const before = structuredClone(source);
  const normalized = normalizeEmber(source);
  expect(normalized.schema).toBe(CURRENT_EMBER_SCHEMA);
  expect(normalized).toStrictEqual({ ...base, ...expected });
  expect(source).toStrictEqual(before);
  expect(normalizeEmber(normalized)).toStrictEqual({ ...base, ...expected });
});

test("every supported schema normalizes to the current version", () => {
  for (let schema = 1; schema <= CURRENT_EMBER_SCHEMA; schema++) {
    const source = {
      ...completeEmber(),
      schema,
      required_ports: [{ container: 25565, protocol: NetworkProtocol.TCP }],
    };
    const normalized = normalizeEmber(source);
    expect(normalized.schema).toBe(CURRENT_EMBER_SCHEMA);
    expect(normalized.required_ports?.[0]?.primary === true).toBe(schema === 1);
    expect(source.required_ports[0]).not.toHaveProperty("primary");
    expect(normalizeEmber(normalized)).toEqual(normalized);
  }
});
