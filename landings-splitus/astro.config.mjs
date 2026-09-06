// @ts-check
import { defineConfig } from "astro/config";
import sitemap from "@astrojs/sitemap";

// https://astro.build/config
export default defineConfig({
  // Custom domain: no repo-name base path needed.
  site: "https://splitus.app",
  output: "static",
  outDir: "./dist",
  integrations: [sitemap()],
});
