import { test, expect } from '@playwright/test';

test.describe('unauthenticated route smoke only', () => {
  // Smoke scope: assert the app boots and routes resolve without crashing.
  // The full persisted bill journey runs only with a real authenticated
  // session plus a live existing Space and contacts. The acceptance harness
  // deliberately does not seed or intercept data. The landing and draft route
  // stay guest-visible; protected Space routes still exercise their auth guard.

  test('app boots to the guest-visible Housemates landing', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(String(e)));

    await page.goto('/');

    // Angular bootstrapped and rendered the app shell.
    await expect(page.locator('splitus-root')).toBeAttached();

    await expect(
      page.locator('sneat-spaces-card').filter({ hasText: 'Housemates' }),
    ).toBeVisible();
    await expect(page).toHaveURL(/\/(?:[?#].*)?$/);

    expect(
      pageErrors,
      `uncaught page errors:\n${pageErrors.join('\n')}`,
    ).toEqual([]);
  });

  test('space-scoped bills route loads without crashing', async ({ page }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(String(e)));

    // Lazy-loads the Splitus space shell + bills route.
    // Unauthenticated, this redirects to login; the assertion is that the app
    // handles it without throwing.
    await page.goto('/space/group/smoke-test-space/bills');

    await expect(page.locator('splitus-root')).toBeAttached();

    expect(
      pageErrors,
      `uncaught page errors:\n${pageErrors.join('\n')}`,
    ).toEqual([]);
  });

  test('space-scoped new-bill route loads without crashing', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(String(e)));

    await page.goto('/space/group/smoke-test-space/new-bill');

    await expect(page.locator('splitus-root')).toBeAttached();

    expect(
      pageErrors,
      `uncaught page errors:\n${pageErrors.join('\n')}`,
    ).toEqual([]);
  });

  test('space-scoped bill details route loads without crashing', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(String(e)));

    await page.goto('/space/group/smoke-test-space/bill/some-id');

    await expect(page.locator('splitus-root')).toBeAttached();

    expect(
      pageErrors,
      `uncaught page errors:\n${pageErrors.join('\n')}`,
    ).toEqual([]);
  });

  // start-bill is the one route in this app that must stay reachable without
  // signing in (see StartSplitPageComponent / app.routes.ts) — unlike every
  // other test above, the assertion here is the ABSENCE of a login redirect.
  test('start-bill route is reachable without signing in', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on('pageerror', (e) => pageErrors.push(String(e)));

    await page.goto('/start-bill');

    await expect(page.locator('splitus-root')).toBeAttached();

    await expect(page.getByText("What's the bill?", { exact: true })).toBeVisible();
    await expect(page).toHaveURL(/\/start-bill(?:[/?#]|$)/);

    expect(
      pageErrors,
      `uncaught page errors:\n${pageErrors.join('\n')}`,
    ).toEqual([]);
  });
});
