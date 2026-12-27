import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import manifest from "./manifest.json" with { type: "json" };
import defaults from "./src/themes/default.json" with { type: "json" };

const { defaultTheme } = defaults;

interface CompiledTheme {
  id: string;
  name: string;
  background: string;
  css: string;
}

export function themeAssets(): Plugin {
  const backend = resolve(import.meta.dirname, "../backend");
  const directory = resolve(backend, "internal/campfire/themes");
  const compiled = process.env.CAMPFIRE_THEME_ASSETS;
  const themes = JSON.parse(
    compiled
      ? readFileSync(compiled, "utf8")
      : execFileSync("go", ["run", "./internal/campfire/themes/generate"], {
          cwd: backend,
          encoding: "utf8",
        }),
  ) as CompiledTheme[];
  const initial = themes.find(({ id }) => id === defaultTheme);
  if (!initial) throw new Error(`Unknown default theme: ${defaultTheme}`);

  const assets = new Map<string, string>();
  const choices = themes.map(({ css, ...theme }) => {
    const hash = createHash("sha256").update(css).digest("hex").slice(0, 16);
    const href = `/assets/theme-${theme.id}-${hash}.css`;
    assets.set(href, css);
    return { ...theme, href };
  });
  choices.sort(
    (a, b) =>
      Number(b.id === defaultTheme) - Number(a.id === defaultTheme) ||
      a.name.localeCompare(b.name, "en"),
  );
  assets.set(
    "/manifest.webmanifest",
    JSON.stringify({
      ...manifest,
      theme_color: initial.background,
      background_color: initial.background,
    }),
  );

  return {
    name: "campfire-themes",
    config: () => ({
      define: { __BUILTIN_THEMES__: JSON.stringify(choices) },
    }),
    transformIndexHtml() {
      return [
        {
          tag: "meta",
          attrs: { name: "theme-color", content: initial.background },
        },
        {
          tag: "style",
          children: `html:not([data-theme]):has(#root:empty){background:${initial.background}}`,
        },
      ];
    },
    generateBundle() {
      for (const [path, source] of assets)
        this.emitFile({ type: "asset", fileName: path.slice(1), source });
    },
    configureServer(server) {
      server.watcher.add(directory);
      server.watcher.on("all", (_, path) => {
        if (path.startsWith(directory) && /\.(go|json)$/.test(path))
          void server.restart();
      });
      server.middlewares.use((req, res, next) => {
        const path = req.url?.split("?")[0] ?? "";
        const content = assets.get(path);
        if (!content) return next();
        res.setHeader(
          "Content-Type",
          path.endsWith(".css") ? "text/css" : "application/manifest+json",
        );
        res.end(content);
      });
    },
  };
}

export default defineConfig(() => ({
  appType: "spa" as const,
  plugins: [react(), themeAssets()],
  server: {
    host: "127.0.0.1",
    port: 8081,
    strictPort: true,
    proxy: {
      "^/(api|mcp|mock/discord)(/|$|\\?)": {
        target: "http://127.0.0.1:8080",
        changeOrigin: false,
      },
    },
  },
  preview: {
    host: "127.0.0.1",
    port: 8081,
    strictPort: true,
  },
}));
