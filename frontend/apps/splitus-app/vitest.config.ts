import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    coverage: {
      provider: 'v8',
      reporter: ['text', 'lcov'],
      reportsDirectory: 'coverage/splitus-app',
      // Nx 23 / Angular 22's vite tooling now eagerly transforms the
      // lazy-loaded route targets (libs/extensions/splitus/ui's page
      // components) for module-graph analysis, so without this exclude they
      // show up here as untouched 0%-covered files -- double-counted against
      // the ext-splitus-ui project, which already measures them against its
      // own specs. (Using `include` instead of `exclude` here flips on
      // vitest's coverage.all semantics, which then tries to statically
      // parse every matching file with rollup's plain-JS parser -- including
      // ones that were never transformed through Angular's pipeline -- and
      // breaks with PARSE_ERROR; `exclude` only trims files already loaded
      // during the run, so it doesn't have that side effect.)
      exclude: ['**/libs/extensions/**'],
    },
    environment: 'jsdom',
    environmentOptions: { jsdom: { url: 'http://localhost/' } },
    setupFiles: [
      fileURLToPath(new URL('../../vitest.app-setup.ts', import.meta.url)),
    ],
    server: { deps: { inline: [/@ionic/, /ionicons/, /@sneat/] } },
    deps: {
      optimizer: {
        web: { include: ['@ionic/angular', '@ionic/core', 'ionicons'] },
      },
    },
  },
});
