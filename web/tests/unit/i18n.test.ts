import { expect, test } from "vitest";
import ts from "typescript";
import i18n, { matchCatalog, supportedLanguages } from "../../src/i18n";
import sharedEn from "../../src/i18n/locales/en.json";
import filesEn from "../../src/components/files/locales/en.json";

const en = { ...sharedEn, ...filesEn };

test("regional catalogs remain distinct and base preferences retain their default", () => {
  const variants = ["en", "qaa-US", "qaa-GB", "pt-BR", "pt-PT"];
  expect(matchCatalog("qaa-gb", variants)).toBe("qaa-GB");
  expect(matchCatalog("qaa-US", variants)).toBe("qaa-US");
  expect(matchCatalog("pt-PT", variants)).toBe("pt-PT");
  expect(matchCatalog("pt", variants)).toBe("pt-BR");
  expect(matchCatalog("pt-Latn-BR", variants)).toBe("pt-BR");
  expect(matchCatalog("pt-Latn", variants)).toBe("pt-BR");
  expect(matchCatalog("pt-Cyrl-BR", variants)).toBeUndefined();
  expect(matchCatalog("qaa-Latn-GB", [...variants, "qaa-Latn-GB"])).toBe(
    "qaa-Latn-GB",
  );
  expect(matchCatalog("pt")).toBe("pt-BR");
});

test.each(supportedLanguages.filter((lang) => lang !== "en"))(
  "catalog %s covers every English key and preserves interpolation and markup",
  (lang) => {
    type Tree = { [key: string]: string | Tree };
    function check(source: Tree, translation: Tree, path: string) {
      expect(Object.keys(translation).sort(), path).toEqual(
        Object.keys(source).sort(),
      );
      for (const [key, value] of Object.entries(source)) {
        const translated = translation[key];
        const name = `${path}.${key}`;
        if (typeof value === "string" && typeof translated === "string") {
          const tokens = (text: string) =>
            (text.match(/{{[^}]+}}|<[^>]+>/g) ?? []).sort();
          expect(translated.trim(), name).not.toBe("");
          expect(tokens(translated), name).toEqual(tokens(value));
        } else if (typeof value === "object" && typeof translated === "object")
          check(value, translated, name);
        else throw new Error(`Catalog type mismatch: ${name}`);
      }
    }
    check(en, i18n.getResourceBundle(lang, "translation"), lang);
  },
);

test.each(supportedLanguages)(
  "%s loads file translations alongside the shared catalog",
  (lang) => {
    const catalogs = import.meta.glob<Record<string, unknown>>(
      "/src/components/files/locales/*.json",
      { eager: true, import: "default" },
    );
    const files = catalogs[`/src/components/files/locales/${lang}.json`];
    const shared = import.meta.glob<Record<string, unknown>>(
      "/src/i18n/locales/*.json",
      { eager: true, import: "default" },
    )[`/src/i18n/locales/${lang}.json`];
    expect(files).toHaveProperty("serverFileBrowser");
    expect(Object.keys(files ?? {}).sort()).toEqual(
      Object.keys(filesEn).sort(),
    );
    for (const key of Object.keys(filesEn))
      expect(shared).not.toHaveProperty(key);
    expect(i18n.getResourceBundle(lang, "translation")).toEqual({
      ...shared,
      ...files,
    });
  },
);

test("English fallback supports interpolation and plural forms", async () => {
  await i18n.changeLanguage("unsupported");
  expect(i18n.t("common.cancel")).toBe("Cancel");
  for (const count of [0, 1, 2])
    expect(i18n.t("sparksPage.count", { count })).toBe(
      `${count} Spark${count === 1 ? "" : "s"}`,
    );
  expect(i18n.t("users.displayLabel", { name: "Alex", username: "alex" })).toBe(
    "Alex (alex)",
  );
});

test("visible JSX text and accessibility labels belong in translation catalogs", () => {
  const attributes = new Set([
    "label",
    "title",
    "description",
    "placeholder",
    "aria-label",
    "aria-description",
    "aria-roledescription",
    "alt",
    "emptyMessage",
    "emptyDescription",
    "loadingLabel",
    "editLabel",
    "notice",
    "resource",
  ]);
  const sources = import.meta.glob<string>("/src/**/*.{ts,tsx}", {
    query: "?raw",
    import: "default",
    eager: true,
  });
  const failures: string[] = [];
  for (const [path, input] of Object.entries(sources)) {
    const parsed = ts.createSourceFile(
      path,
      input,
      ts.ScriptTarget.Latest,
      true,
      path.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
    );
    function visit(node: ts.Node) {
      const visible = ts.isJsxText(node)
        ? node.text
        : ts.isJsxAttribute(node) &&
            attributes.has(node.name.getText(parsed)) &&
            node.initializer &&
            ts.isStringLiteral(node.initializer)
          ? node.initializer.text
          : "";
      if (/[A-Za-z]/.test(visible))
        failures.push(
          `${path}:${parsed.getLineAndCharacterOfPosition(node.getStart(parsed)).line + 1}: ${visible.trim()}`,
        );
      ts.forEachChild(node, visit);
    }
    visit(parsed);
  }
  expect(failures).toEqual([]);
  expect(Object.keys(en).length).toBeGreaterThan(10);
});
