/**
 * Zoneless vitest setup for `@sneat/extension-splitus-ui`.
 *
 * Self-contained rather than importing `@sneat/core/testing`: that subpath is
 * a sneat-libs workspace tsconfig path, not a published subpath of the
 * `@sneat/core` npm package (its `tsconfig.lib.json` excludes
 * `src/lib/testing/**`), so debtus — an external consumer of the published
 * package — cannot resolve it. Mirrors the shape sneat-libs itself uses for
 * its own external-style projects (`libs/api-public/src/test-setup.ts`,
 * `libs/core-public/src/test-setup.ts`).
 *
 * zone.js is not a dependency of this workspace: no `waitForAsync`, no
 * `fakeAsync`, no `tick()`. `provideZonelessChangeDetection()` is registered
 * on this dedicated test-environment module — not on a later
 * `TestBed.configureTestingModule({ providers })` call — because Angular runs
 * `TestBed.resetTestingModule()` after every spec, which discards providers
 * configured that way but keeps whatever was passed to
 * `TestBed.initTestEnvironment`.
 */
import { NgModule, provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import {
  BrowserDynamicTestingModule,
  platformBrowserDynamicTesting,
} from '@angular/platform-browser-dynamic/testing';

@NgModule({ providers: [provideZonelessChangeDetection()] })
class ZonelessTestEnvironmentModule {}

try {
  TestBed.initTestEnvironment(
    [BrowserDynamicTestingModule, ZonelessTestEnvironmentModule],
    platformBrowserDynamicTesting(),
  );
} catch (error) {
  if (!(error instanceof Error) || !error.message.includes('already')) {
    throw error;
  }
}
