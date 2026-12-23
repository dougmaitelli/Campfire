import { defineCollection } from "astro:content";
import { glob } from "astro/loaders";
import { docsSchema } from "@astrojs/starlight/schema";

export const collections = {
  docs: defineCollection({
    loader: glob({
      base: ".",
      pattern: [
        "*.md",
        "*.mdx",
        "api/*.md",
        "authentication/*.md",
        "game-integrations/*.md",
        "operations/*.md",
        "plugins/*.md",
      ],
    }),
    schema: docsSchema(),
  }),
};
