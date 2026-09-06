import { expect, Page, test } from '@playwright/test';

function requiredEnvironment(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new Error(`${name} is required for the guest Space acceptance`);
  }
  return value;
}

async function signIn(
  page: Page,
  email: string,
  password: string,
): Promise<void> {
  await page.locator('ion-segment-button[value="in"]').click();
  await page.locator('ion-input[name="email"] input').fill(email);
  await page.locator('ion-input[type="password"] input').fill(password);
  await page.getByRole('button', { name: /Sign in.*with password/ }).click();
  await page.waitForURL(/\/$/);
}

async function signUp(
  page: Page,
  email: string,
  password: string,
): Promise<void> {
  await page.locator('ion-segment-button[value="up"]').click();
  await page.locator('ion-input[name="email"] input').fill(email);
  await page.locator('ion-input[type="password"] input').fill(password);
  await page.getByRole('button', { name: 'Sign up with email' }).click();
  await page.waitForURL(/\/$/);
}

async function authenticate(
  page: Page,
  email: string,
  password: string,
  createOwner: boolean,
): Promise<void> {
  await (createOwner
    ? signUp(page, email, password)
    : signIn(page, email, password));
}

test('@authenticated guest Space name survives sign-in and creates exactly once', async ({
  page,
}, testInfo) => {
  test.setTimeout(120_000);
  const ownerEmail = requiredEnvironment('SPLITUS_E2E_EMAIL');
  const ownerPassword = requiredEnvironment('SPLITUS_E2E_PASSWORD');
  const createOwner = process.env['SPLITUS_E2E_OWNER_SIGN_UP'] === '1';
  const spaceTitle = `Guest housemates ${Date.now()}`;
  const createRequests: Array<{
    readonly body: Record<string, unknown>;
    readonly status: number;
    readonly response: string;
  }> = [];
  page.on('response', async (response) => {
    if (
      response.request().method() !== 'POST' ||
      !response.url().includes('/spaces/create_space')
    ) {
      return;
    }
    createRequests.push({
      body: response.request().postDataJSON() as Record<string, unknown>,
      status: response.status(),
      response: await response.text().catch(() => ''),
    });
  });

  await page.goto('/');
  const housematesCard = page
    .locator('sneat-spaces-card')
    .filter({ hasText: 'Housemates' });
  await expect(housematesCard).toBeVisible();
  await housematesCard.getByRole('button', { name: 'Add' }).click();
  const nameInput = housematesCard.getByPlaceholder('New space name');
  await nameInput.fill(spaceTitle);
  await housematesCard.getByRole('button', { name: 'Create' }).click();

  await page.waitForURL(/\/login(?:[/?#]|$)/);
  expect(createRequests).toHaveLength(0);
  await authenticate(page, ownerEmail, ownerPassword, createOwner);

  await expect(housematesCard.getByPlaceholder('New space name')).toHaveValue(
    spaceTitle,
  );
  await expect(
    housematesCard.getByText(
      'Your space name is ready. Select Create to finish.',
    ),
  ).toBeVisible();
  expect(createRequests).toHaveLength(0);

  await housematesCard.getByRole('button', { name: 'Create' }).click();
  await expect.poll(() => createRequests.length, { timeout: 30_000 }).toBe(1);
  const create = createRequests[0];
  expect(
    create.status,
    `create_space failed (${create.status}): ${create.response}`,
  ).toBeGreaterThanOrEqual(200);
  expect(create.status).toBeLessThan(300);
  expect(create.body).toEqual({
    title: spaceTitle,
    type: 'group',
    groupKind: 'housemates',
  });

  await page.waitForURL(
    /\/space\/group\/[^/]+\/(?:bills|new-bill)(?:[/?#]|$)/,
    {
      timeout: 30_000,
    },
  );
  const spaceID = new URL(page.url()).pathname.split('/')[3];
  expect(spaceID).toBeTruthy();

  await page.goto('/');
  await expect(
    housematesCard.getByText(spaceTitle, { exact: true }).first(),
  ).toBeVisible({ timeout: 30_000 });
  await page.reload();
  await expect(
    housematesCard.getByText(spaceTitle, { exact: true }).first(),
  ).toBeVisible({ timeout: 30_000 });
  expect(createRequests).toHaveLength(1);

  await page.screenshot({
    path: testInfo.outputPath('guest-space-after-cold-reload.png'),
    fullPage: true,
  });
  console.info(
    'GUEST_SPACE_AUTH_RECEIPT',
    JSON.stringify({ spaceID, spaceTitle }),
  );
});
