import eslint from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";
import { dirname } from "node:path";

const basePath = dirname(import.meta.dirname);

export default tseslint.config(
  {
    ignores: ["**/dist/**", "**/node_modules/**"],
  },
  {
    basePath,
    files: ["web/src/**/*.{ts,tsx}", "web/vite.config.ts"],
    extends: [
      eslint.configs.recommended,
      ...tseslint.configs.recommendedTypeChecked,
      reactHooks.configs.flat.recommended,
    ],
    languageOptions: {
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    rules: {
      "@typescript-eslint/consistent-type-imports": "error",
      "@typescript-eslint/no-floating-promises": "error",
      "@typescript-eslint/no-misused-promises": "error",
      "@typescript-eslint/no-unnecessary-condition": "error",
      "@typescript-eslint/prefer-nullish-coalescing": "error",
    },
  },
  {
    basePath,
    files: ["e2e/**/*.ts", "web/tests/**/*.{ts,tsx}", "web/vitest.config.ts"],
    extends: [eslint.configs.recommended, ...tseslint.configs.recommended],
    languageOptions: { globals: { ...globals.browser, ...globals.node } },
    rules: { "@typescript-eslint/consistent-type-imports": "error" },
  },
  {
    basePath,
    files: ["web/{src,tests}/**/*.{ts,tsx}", "e2e/**/*.ts"],
    rules: {
      // Check bindings and type declarations, not imports, class members
      // (e.g. DOM test doubles), object literals or external property accesses.
      "@typescript-eslint/naming-convention": [
        "error",
        {
          selector: ["variableLike", "typeLike", "typeProperty", "typeMethod"],
          format: null,
          custom: {
            // Match acronym words, including plurals, but not Identity or Apiary.
            regex:
              "(Id|Url|Cpu|Api|Http|Https|Mfa|Oidc|Ssh|Uuid|Json|Html|Css|Totp|Ip|Qr|Ui|Otp|Tls|Ram|Sftp)s?($|[A-Z0-9])",
            match: false,
          },
        },
      ],
    },
  },
  {
    basePath,
    files: ["backend/internal/devfixture/integrations/discord-viewer/*.js"],
    extends: [eslint.configs.recommended],
    languageOptions: { globals: globals.browser },
  },
  {
    basePath,
    files: [
      "scripts/**/*.mjs",
      "demo/*.{cjs,mjs}",
      "e2e/scripts/**/*.mjs",
      "eslint.config.mjs",
      "web/eslint.config.mjs",
    ],
    extends: [eslint.configs.recommended],
    languageOptions: {
      globals: globals.node,
    },
  },
);
