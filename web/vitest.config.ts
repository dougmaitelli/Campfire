import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { themeAssets } from "./vite.config.ts";

export default defineConfig({
  root: import.meta.dirname,
  plugins: [react(), themeAssets()],
  test: {
    environment: "jsdom",
    include: ["tests/unit/**/*.test.ts", "tests/functional/**/*.test.{ts,tsx}"],
    setupFiles: ["./tests/setup.ts"],
    restoreMocks: true,
    unstubGlobals: true,
  },
});
