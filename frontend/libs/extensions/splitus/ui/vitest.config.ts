import { createRequire } from 'node:module';
import { defineConfig } from 'vitest/config';

const require = createRequire(import.meta.url);

// `@ionic/angular` (its fesm bundles) imports from the bare directory
// `@ionic/core/components`, which Node's strict ESM resolver rejects because
// `@ionic/core` exposes no `./components` subpath export. Inlining the Ionic
// packages routes them through Vite's transform pipeline, where this plugin
// rewrites the bare directory specifier to its concrete `index.js`.
const ionicComponentsDirImportFix = {
  name: 'ionic-core-components-dir-import-fix',
  enforce: 'pre' as const,
  resolveId(id: string) {
    if (id === '@ionic/core/components') {
      return require.resolve('@ionic/core/components/index.js');
    }
    return null;
  },
};

export default defineConfig({
  plugins: [ionicComponentsDirImportFix],
  resolve: {
    // Force a single physical copy of each @sneat lib. vitest 4.1's resolver
    // otherwise instantiates a package twice when it's reachable via more than
    // one dependency path (once directly, once transitively through a
    // component's template deps). Two instances mint two distinct copies of the
    // same InjectionToken, so a token a page provides differs from the one that
    // gets injected — NG0201 "No provider found" (and NG0912 component-ID
    // collisions). dedupe pins each to one instance. See debtus-vitest-blocked.
    dedupe: [
      '@angular/core',
      '@sneat/api',
      '@sneat/app',
      '@sneat/auth-core',
      '@sneat/auth-models',
      '@sneat/auth-ui',
      '@sneat/components',
      '@sneat/core',
      '@sneat/data',
      '@sneat/datagrid',
      '@sneat/dto',
      '@sneat/extension-calendarius-contract',
      '@sneat/extension-contactus-contract',
      '@sneat/extension-contactus',
      '@sneat/extension-contactus-ui',
      '@sneat/extension-debtus-contract',
      '@sneat/extension-splitus-contract',
      '@sneat/grid',
      '@sneat/logging',
      '@sneat/random',
      '@sneat/space-components',
      '@sneat/space-models',
      '@sneat/space-services',
      '@sneat/ui',
      '@sneat/wizard',
      '@sneat/wormhole',
    ],
  },
  ssr: {
    // @sneat packages share the same problem class: their esm2022 entries use
    // extensionless './index' imports that Node's strict ESM resolver rejects
    // when loaded natively (hit transitively via
    // @sneat/extension-contactus-contract → @sneat/core). Inlining routes them
    // through Vite's resolver, which accepts directory/extensionless imports.
    noExternal: [/@ionic\//, /@sneat\//],
  },
  test: {
    coverage: {
      provider: 'v8',
      reporter: ['text', 'lcov'],
      reportsDirectory: 'coverage/splitus-ui',
    },
    server: { deps: { inline: [/@ionic/, /@sneat/] } },
  },
});
