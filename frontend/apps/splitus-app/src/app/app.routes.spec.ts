import { sneatAuthGuard } from '@sneat/auth-core';
import { SPLITUS_START_CONTINUATION_URL } from '@sneat/extension-splitus-ui';
import { appRoutes } from './app.routes';

describe('appRoutes', () => {
  it('serves the home component at the root path', () => {
    const root = appRoutes.find((r) => r.path === '');
    expect(root?.pathMatch).toBe('full');
    // Root must render a landing component, NOT redirect to login (which would
    // bounce signed-in users straight back to the login page).
    expect(root?.redirectTo).toBeUndefined();
    expect(typeof root?.loadComponent).toBe('function');
  });

  it('keeps the root unguarded so guests can fill the Space form', () => {
    const root = appRoutes.find((r) => r.path === '');
    expect(root?.canActivate).toBeUndefined();
  });

  it('sends a saved guest bill draft to login instead of the guest root', () => {
    const startBill = appRoutes.find((r) => r.path === 'start-bill');
    expect(startBill?.providers).toContainEqual({
      provide: SPLITUS_START_CONTINUATION_URL,
      useValue: '/login',
    });
  });

  it('keeps the user profile authenticated', () => {
    const profile = appRoutes.find((r) => r.path === 'my');
    expect(profile?.canActivate).toContain(sneatAuthGuard);
  });

  it('mounts the space-scoped routes lazily', () => {
    const space = appRoutes.find((r) => r.path === 'space/:spaceType/:spaceID');
    expect(space).toBeDefined();
    expect(typeof space?.loadChildren).toBe('function');
  });

  it('keeps the invite join route unguarded so its value is shown before auth', () => {
    const join = appRoutes.find((r) => r.path === 'join/:spaceType');
    expect(join).toBeDefined();
    expect(join?.canActivate).toBeUndefined();
    expect(typeof join?.loadComponent).toBe('function');
  });
});
