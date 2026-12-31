import { resolve } from "node:path";
import { ESLint } from "eslint";
import { expect, test } from "vitest";

test("acronym boundaries apply to declarations, not upstream spellings", async () => {
  const eslint = new ESLint({ cwd: resolve(import.meta.dirname, "../../..") });
  const [result] = await eslint.lintText(
    `import { useId } from "react";
     export type Identity = { serverIDs: string[]; apiURL: string; pageId: string };
     export function CpuField(serverIds: string[]) {
       const nextApiURL = useId();
       return { timezoneId: nextApiURL, serverIds, code: event.pointerId };
     }`,
    { filePath: "web/tests/unit/example.ts" },
  );
  const findings = result?.messages
    .filter(
      (message) => message.ruleId === "@typescript-eslint/naming-convention",
    )
    .map((message) => message.message);
  expect(findings).toEqual([
    expect.stringContaining("pageId"),
    expect.stringContaining("CpuField"),
    expect.stringContaining("serverIds"),
    expect.stringContaining("nextApiURL"),
  ]);
});
