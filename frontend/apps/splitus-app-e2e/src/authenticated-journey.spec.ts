import {
  Browser,
  expect,
  Page,
  Response,
  test,
  TestInfo,
} from '@playwright/test';

function requiredEnvironment(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new Error(`${name} is required for the authenticated live journey`);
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

async function startGuestDraftAndSignIn(
  page: Page,
  email: string,
  password: string,
  draftTitle: string,
  amount: string,
): Promise<void> {
  await page.goto('/start-bill');
  await page
    .locator('ion-input[label="Title (optional)"] input')
    .fill(draftTitle);
  await page.locator('ion-input[label="Amount"] input').fill(amount);
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.waitForURL(/\/login(?:[/?#]|$)/);
  await signIn(page, email, password);
}

async function pickIonSelectOption(
  page: Page,
  testID: string,
  optionText: string,
): Promise<void> {
  await page.getByTestId(testID).click();
  await page
    .locator('ion-popover ion-radio')
    .filter({ hasText: optionText })
    .click();
  await expect(page.locator('ion-popover')).toHaveCount(0);
}

async function createHousematesSpace(
  page: Page,
  title: string,
): Promise<string> {
  const housematesCard = page
    .locator('sneat-spaces-card')
    .filter({ hasText: 'Housemates' });
  await expect(housematesCard).toBeVisible();
  const nameInput = housematesCard.getByPlaceholder('New space name');
  if (!(await nameInput.isVisible())) {
    await housematesCard.getByRole('button', { name: 'Add' }).click();
  }
  await expect(nameInput).toBeVisible();
  await nameInput.fill(title);
  await housematesCard.getByRole('button', { name: 'Create' }).click();
  await page.waitForURL(/\/space\/group\/[^/]+\/new-bill(?:[/?#]|$)/);
  const match = new URL(page.url()).pathname.match(
    /^\/space\/group\/([^/]+)\/new-bill$/,
  );
  expect(match).not.toBeNull();
  return decodeURIComponent(match?.[1] ?? '');
}

async function openSpaceMenuPage(page: Page, label: string): Promise<void> {
  const menu = page.locator('splitus-space-menu');
  await expect(menu).toBeVisible();
  await menu.getByText(label, { exact: true }).click();
}

async function createInvite(
  page: Page,
  inviteeName: string,
  inviteeEmail: string,
  testInfo: TestInfo,
): Promise<string> {
  await openSpaceMenuPage(page, 'Housemates');
  await page.waitForURL(/\/members(?:[/?#]|$)/);
  await page
    .locator('#main')
    .getByRole('link', { name: 'Invite housemate' })
    .click();
  await page.waitForURL(/\/invite\/member(?:[/?#]|$)/);
  await page.locator('ion-input[label="First name"] input').fill(inviteeName);
  await page
    .locator('ion-input[label^="Email (optional"] input')
    .fill(inviteeEmail);
  const createMemberResponse = page.waitForResponse(
    (response) =>
      response.request().method() === 'POST' &&
      response.url().includes('/contactus/create_member'),
  );
  const createInviteResponse = page.waitForResponse(
    (response) =>
      response.request().method() === 'POST' &&
      response.url().includes('/invites/create_invite_for_member'),
  );
  await page.getByRole('button', { name: 'Create invite link' }).click();
  await expectSuccessfulMutation(
    'create-member',
    await createMemberResponse,
    testInfo,
  );
  await expectSuccessfulMutation(
    'create-invite',
    await createInviteResponse,
    testInfo,
  );
  const link = page.locator('code');
  await expect(link).toBeVisible();
  const inviteURL = (await link.textContent())?.trim() ?? '';
  expect(inviteURL).toMatch(/\/join\/group\?id=.+#pin=.+/);
  await page.getByRole('button', { name: 'Copy link' }).click();
  await expect(page.getByRole('button', { name: 'Copied!' })).toBeVisible();
  return inviteURL;
}

async function expectSuccessfulMutation(
  label: string,
  response: Response,
  testInfo: TestInfo,
): Promise<void> {
  if (response.ok()) {
    return;
  }
  const body = (await response.text()).slice(0, 4_096);
  await testInfo.attach(`${label}-response.txt`, {
    body: `${response.status()} ${response.url()}\n${body}`,
    contentType: 'text/plain',
  });
  throw new Error(
    `${label} failed with HTTP ${response.status()}: ${body || '<empty response>'}`,
  );
}

async function joinThroughInvite(
  browser: Browser,
  inviteURL: string,
  spaceTitle: string,
  email: string,
  password: string,
): Promise<{ page: Page; close: () => Promise<void> }> {
  const context = await browser.newContext({
    permissions: ['clipboard-read', 'clipboard-write'],
  });
  const page = await context.newPage();
  await page.goto(inviteURL);

  // Invite value is visible before account creation.
  await expect(page.getByText(spaceTitle, { exact: true })).toBeVisible();
  await expect(page.getByText(/you are invited/i)).toBeVisible();
  await page.locator('ion-input[label="Email"] input').fill(email);
  await page.locator('ion-input[label="Password"] input').fill(password);
  await page.getByRole('button', { name: 'Sign up with email' }).click();
  const joinButton = page.getByRole('button', { name: `Join ${spaceTitle}` });
  await expect(joinButton).toBeVisible({ timeout: 20_000 });
  await joinButton.click();
  return { page, close: () => context.close() };
}

test.describe('real housemates invitation and bill journey', () => {
  test.describe.configure({ timeout: 180_000 });

  test('@authenticated owner creates Space -> invitee signs up and joins -> both see persisted utility bill', async ({
    page: ownerPage,
    browser,
  }, testInfo) => {
    const ownerEmail = requiredEnvironment('SPLITUS_E2E_EMAIL');
    const ownerPassword = requiredEnvironment('SPLITUS_E2E_PASSWORD');
    const inviteeEmail = requiredEnvironment('SPLITUS_E2E_INVITEE_EMAIL');
    const inviteePassword = requiredEnvironment('SPLITUS_E2E_INVITEE_PASSWORD');
    const runID = Date.now().toString();
    const spaceTitle = `Housemates ${runID}`;
    const inviteeName = `Jamie ${runID}`;
    const draftTitle = `Electricity ${runID}`;
    const amount = '123.45';

    await ownerPage
      .context()
      .grantPermissions(['clipboard-read', 'clipboard-write']);
    await startGuestDraftAndSignIn(
      ownerPage,
      ownerEmail,
      ownerPassword,
      draftTitle,
      amount,
    );
    const spaceID = await createHousematesSpace(ownerPage, spaceTitle);
    await expect(
      ownerPage.locator('ion-input[label="Title (optional)"] input'),
    ).toHaveValue(draftTitle);
    await expect(
      ownerPage.locator('ion-input[label="Amount paid"] input'),
    ).toHaveValue(amount);
    await expect(
      ownerPage.getByText(/Picking up your bill from earlier/),
    ).toBeVisible();
    const inviteURL = await createInvite(
      ownerPage,
      inviteeName,
      inviteeEmail,
      testInfo,
    );

    const invitee = await joinThroughInvite(
      browser,
      inviteURL,
      spaceTitle,
      inviteeEmail,
      inviteePassword,
    );
    try {
      await invitee.page.waitForURL(
        new RegExp(`/space/group/${spaceID}/bills(?:[/?#]|$)`),
        { timeout: 30_000 },
      );

      // Both sessions observe the invitee as a real linked Space member.
      await openSpaceMenuPage(invitee.page, 'Housemates');
      await expect(
        invitee.page.getByText(inviteeName, { exact: true }).first(),
      ).toBeVisible({ timeout: 20_000 });
      await expect(
        invitee.page.locator('sneat-members-list ion-item-sliding'),
      ).toHaveCount(2, { timeout: 20_000 });
      await openSpaceMenuPage(ownerPage, 'Housemates');
      await expect(
        ownerPage.getByText(inviteeName, { exact: true }).first(),
      ).toBeVisible({ timeout: 20_000 });

      // The owner's guest draft remains available after the member journey.
      await openSpaceMenuPage(ownerPage, 'Bills');
      await ownerPage.waitForURL(/\/bills(?:[/?#]|$)/);
      await ownerPage.getByRole('button', { name: 'New bill' }).click();
      await ownerPage.waitForURL(/\/new-bill(?:[/?#]|$)/);
      await expect(
        ownerPage.locator('ion-input[label="Title (optional)"] input'),
      ).toHaveValue(draftTitle);
      await expect(
        ownerPage.locator('ion-input[label="Amount paid"] input'),
      ).toHaveValue(amount);
      await pickIonSelectOption(ownerPage, 'bill-kind', 'Utility bill');
      await pickIonSelectOption(ownerPage, 'utility-kind', 'Electricity');
      await ownerPage
        .getByTestId('provider-name')
        .locator('input')
        .fill('Electric Ireland');
      await ownerPage
        .getByTestId('period-start')
        .locator('input')
        .fill('2026-08-01');
      await ownerPage
        .getByTestId('period-end')
        .locator('input')
        .fill('2026-08-31');
      const inviteeCheckbox = ownerPage
        .locator('ion-checkbox')
        .filter({ hasText: inviteeName });
      await expect(inviteeCheckbox).toBeVisible();
      await inviteeCheckbox.click();
      await ownerPage.getByRole('button', { name: 'Record bill' }).click();

      await ownerPage.waitForURL(/\/space\/group\/[^/]+\/bill\/[^/?#]+$/, {
        timeout: 30_000,
      });
      const billURL = ownerPage.url();
      const billID = new URL(billURL).pathname.split('/').at(-1);
      expect(billID).toBeTruthy();
      await expect(
        ownerPage.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible();
      await expect(
        ownerPage.getByText('123.45 EUR', { exact: true }).first(),
      ).toBeVisible();
      await expect(
        ownerPage.getByText('Electric Ireland', { exact: false }),
      ).toBeVisible();
      const settlement = ownerPage.getByRole('link', {
        name: 'Settle in Debtus',
      });
      await expect(settlement).toBeVisible({ timeout: 30_000 });
      const settlementURL = new URL(
        (await settlement.getAttribute('href')) as string,
      );
      expect(settlementURL.origin).toBe('http://localhost:4211');
      expect(settlementURL.pathname).toBe(
        `/space/group/${encodeURIComponent(spaceID)}/source-obligations`,
      );
      expect(settlementURL.searchParams.get('sourceNamespace')).toBe('splitus');
      expect(settlementURL.searchParams.get('sourceRecordID')).toBe(billID);
      await ownerPage.screenshot({
        path: testInfo.outputPath('owner-bill-details.png'),
        fullPage: true,
      });

      await ownerPage.reload();
      await expect(ownerPage).toHaveURL(billURL);
      await expect(
        ownerPage.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible();
      await ownerPage.getByRole('button', { name: /back/i }).click();
      await ownerPage.waitForURL(/\/bills$/);
      await expect(
        ownerPage.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible({ timeout: 30_000 });

      // The invitee independently observes the same persisted bill and details.
      await openSpaceMenuPage(invitee.page, 'Bills');
      await expect(
        invitee.page.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible({ timeout: 30_000 });
      await invitee.page.getByText(draftTitle, { exact: true }).first().click();
      await expect(invitee.page).toHaveURL(billURL);
      await expect(
        invitee.page.getByText('123.45 EUR', { exact: true }).first(),
      ).toBeVisible();
      await invitee.page.screenshot({
        path: testInfo.outputPath('invitee-bill-details.png'),
        fullPage: true,
      });
      console.info(
        'SPLITUS_E2E_RECEIPT',
        JSON.stringify({ spaceID, billID, inviteeEmail }),
      );
    } finally {
      await invitee.close();
    }
  });
});
