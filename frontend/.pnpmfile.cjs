'use strict';

/**
 * zone.js is not a dependency of this workspace (see the `zone.js` override
 * in pnpm-workspace.yaml) and the suite runs zoneless end to end. Two
 * upstream packages still declare it as an *optional* peer dependency —
 * @angular/core and @analogjs/vitest-angular — and pnpm's `auto-install-peers`
 * (default on; this repo never flips it) installs unmet peers even when
 * `peerDependenciesMeta` marks them optional. That is a known pnpm bug:
 * https://github.com/pnpm/pnpm/issues/11155. The documented workaround is a
 * `readPackage` hook that strips the peer declaration before pnpm's
 * peer-resolution phase ever sees it, so there is nothing left to
 * auto-install. Confirmed empirically: without this hook, a from-scratch
 * `pnpm install --no-frozen-lockfile` after removing the `zone.js`
 * devDependency still resolves a real `zone.js@0.16.2` under
 * `node_modules/.pnpm`; with it, `pnpm why -r zone.js` is empty.
 */
function stripOptionalZoneJsPeer(pkg) {
  if (pkg.peerDependencies && 'zone.js' in pkg.peerDependencies) {
    delete pkg.peerDependencies['zone.js'];
  }
  if (pkg.peerDependenciesMeta && 'zone.js' in pkg.peerDependenciesMeta) {
    delete pkg.peerDependenciesMeta['zone.js'];
  }
  return pkg;
}

module.exports = {
  hooks: {
    readPackage: stripOptionalZoneJsPeer,
  },
};
