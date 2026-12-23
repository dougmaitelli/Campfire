import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";

export default defineConfig({
  site: "https://dougmaitelli.github.io",
  base: "/Campfire",
  srcDir: ".",
  outDir: "./dist",
  redirects: { "/console": "/Campfire/servers/#console" },
  integrations: [
    starlight({
      title: "Campfire",
      description: "Host and manage game servers across your Linux machines.",
      logo: { src: "../web/public/brand/campfire.svg", alt: "Campfire" },
      favicon: "/favicon.png",
      customCss: ["./styles/docs.css"],
      components: {
        Hero: "./components/Hero.astro",
        MarkdownContent: "./components/MarkdownContent.astro",
      },
      editLink: {
        baseUrl: "https://github.com/dougmaitelli/Campfire/edit/master/docs/",
      },
      lastUpdated: true,
      social: [
        {
          icon: "github",
          label: "Campfire on GitHub",
          href: "https://github.com/dougmaitelli/Campfire",
        },
      ],
      sidebar: [
        { label: "Overview", slug: "" },
        {
          label: "Getting started",
          items: [
            { label: "How Campfire works", slug: "concepts" },
            { label: "Docker Compose", slug: "getting-started" },
            { label: "Linux binary", slug: "binary-installation" },
            { label: "Reverse proxy", slug: "reverse-proxy" },
            { label: "Your first server", slug: "first-server" },
          ],
        },
        {
          label: "Configuration",
          items: [
            { label: "Settings reference", slug: "configuration" },
            {
              label: "Accounts and access",
              items: [
                { label: "Users and roles", slug: "authentication" },
                {
                  label: "Permissions reference",
                  slug: "authentication/permissions",
                },
                {
                  label: "Authentication and OIDC",
                  slug: "authentication/oidc",
                },
                {
                  label: "My profile and security",
                  slug: "authentication/profile",
                },
                {
                  label: "API tokens and SSH keys",
                  slug: "authentication/tokens",
                },
              ],
            },
            { label: "Notifications", slug: "notifications" },
            { label: "Public status pages", slug: "status-pages" },
            { label: "Discord integration", slug: "discord" },
            { label: "Panel plugins", slug: "plugins" },
            { label: "Connect an MCP client", slug: "mcp" },
          ],
        },
        {
          label: "Managing games",
          items: [
            { label: "Sparks", slug: "spark-agent" },
            { label: "Embers", slug: "embers" },
            { label: "Servers", slug: "servers" },
            { label: "Files and SFTP", slug: "server-files" },
            { label: "Schedules", slug: "schedules" },
            { label: "Backups", slug: "server-backups" },
            { label: "Copies and transfers", slug: "server-transfers" },
          ],
        },
        {
          label: "Operations",
          items: [
            { label: "Upgrading Campfire", slug: "operations" },
            {
              label: "Backup and disaster recovery",
              slug: "operations/backups",
            },
            {
              label: "Administrator recovery",
              slug: "operations/administrator-recovery",
            },
            { label: "Security and storage", slug: "security" },
            { label: "Audit and retention", slug: "operations/audit" },
          ],
        },
        {
          label: "Panel API",
          items: [
            { label: "Make your first request", slug: "api" },
            { label: "Integration guide", slug: "api/guide" },
            { label: "Servers and monitoring", slug: "api/servers" },
            { label: "Files and backups", slug: "api/storage" },
            { label: "Schedules, jobs, and audit", slug: "api/automation" },
            { label: "Notifications and publishing", slug: "api/publishing" },
            {
              label: "Administration and accounts",
              slug: "api/administration",
            },
          ],
        },
        {
          label: "Development",
          items: [
            { label: "Local development", slug: "development" },
            { label: "Architecture", slug: "architecture" },
            { label: "Theme development", slug: "theme-development" },
            { label: "Ember schema", slug: "ember-schema" },
            {
              label: "Game integrations",
              items: [
                { label: "Getting started", slug: "game-integrations" },
                {
                  label: "Publishing state and events",
                  slug: "game-integrations/publishing",
                },
                {
                  label: "Screenshots and clips",
                  slug: "game-integrations/media",
                },
                { label: "API reference", slug: "game-integrations/api" },
              ],
            },
            {
              label: "Plugins",
              items: [
                { label: "Build a plugin", slug: "plugin-development" },
                { label: "Manifest schema", slug: "plugins/manifest" },
                { label: "Features", slug: "plugins/features" },
                { label: "API", slug: "plugins/api" },
                { label: "Examples", slug: "plugins/examples" },
              ],
            },
          ],
        },
        { label: "Roadmap", slug: "roadmap" },
      ],
    }),
  ],
});
