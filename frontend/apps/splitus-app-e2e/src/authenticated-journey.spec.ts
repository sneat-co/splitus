import {
  Browser,
  expect,
  Locator,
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
  await page.waitForURL(/\/$/, { timeout: 30_000 });
}

interface AuthEmulatorOobCode {
  readonly email?: string;
  readonly oobLink?: string;
  readonly requestType?: string;
}

async function resetPasswordThroughEmulator(
  page: Page,
  email: string,
  password: string,
  testInfo: TestInfo,
): Promise<void> {
  await page.goto('/login');
  await page.locator('ion-segment-button[value="in"]').click();
  await page.locator('ion-input[name="email"] input').fill(email);
  const resetRequest = page.waitForResponse(
    (response) =>
      response.request().method() === 'POST' &&
      response.url().includes('/accounts:sendOobCode'),
  );
  await page.getByRole('button', { name: /Forgot.*Reset/ }).click();
  await expectSuccessfulResponse(
    'owner-password-reset-request',
    await resetRequest,
    testInfo,
  );

  const oobResponse = await page.request.get(
    'http://127.0.0.1:9099/emulator/v1/projects/demo-local-sneat-app/oobCodes',
  );
  expect(oobResponse.ok()).toBe(true);
  const body = (await oobResponse.json()) as {
    readonly oobCodes?: readonly AuthEmulatorOobCode[];
  };
  const reset = body.oobCodes
    ?.filter(
      (item) => item.email === email && item.requestType === 'PASSWORD_RESET',
    )
    .at(-1);
  expect(reset?.oobLink).toBeTruthy();
  const resetURL = new URL(reset?.oobLink ?? '');
  resetURL.searchParams.set('newPassword', password);
  const resetResponse = await page.goto(resetURL.toString());
  expect(resetResponse?.ok()).toBe(true);
  await expect(page.locator('body')).toContainText(
    'The password has been successfully updated.',
  );
}

async function maybeResetOwnerPassword(
  page: Page,
  email: string,
  password: string,
  testInfo: TestInfo,
): Promise<void> {
  if (process.env['SPLITUS_E2E_RESET_OWNER_PASSWORD'] !== '1') {
    return;
  }
  await resetPasswordThroughEmulator(page, email, password, testInfo);
}

async function signInToDebtus(
  page: Page,
  debtusOrigin: string,
  email: string,
  password: string,
): Promise<void> {
  await page.goto(`${debtusOrigin}/login`);
  await signIn(page, email, password);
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
  testInfo: TestInfo,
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
  await nameInput.evaluate((input, value) => {
    input.dispatchEvent(
      new CustomEvent('ionInput', { bubbles: true, detail: { value } }),
    );
  }, title);
  await nameInput.press('Tab');
  await expect(nameInput).toHaveValue(title);
  const createSpaceRequest = page.waitForRequest(
    (request) =>
      request.method() === 'POST' &&
      new URL(request.url()).pathname.endsWith('/spaces/create_space'),
    { timeout: 30_000 },
  );
  await housematesCard.getByRole('button', { name: 'Create' }).click();
  const request = await createSpaceRequest;
  const createSpaceResponse = await request.response();
  if (!createSpaceResponse) {
    const requestURL = new URL(request.url());
    throw new Error(
      `create-housemates-space received no response from ${requestURL.origin}${requestURL.pathname}: ${request.failure()?.errorText ?? 'unknown network error'}`,
    );
  }
  await expectSuccessfulResponse(
    'create-housemates-space',
    createSpaceResponse,
    testInfo,
  );
  await page.waitForURL(/\/space\/group\/[^/]+\/new-bill(?:[/?#]|$)/, {
    timeout: 30_000,
  });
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
  await expectSuccessfulResponse(
    'create-member',
    await createMemberResponse,
    testInfo,
  );
  await expectSuccessfulResponse(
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

async function expectSuccessfulResponse(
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

interface DebtusSettlementIdentity {
  readonly lineID: string;
  readonly obligationID: string;
}

interface DebtusSourceStatusResponse {
  readonly source?: {
    readonly namespace?: string;
    readonly spaceID?: string;
    readonly recordID?: string;
  };
  readonly obligations?: readonly {
    readonly lineID?: string;
    readonly obligationIDs?: readonly string[];
  }[];
}

function parseDisplayedMinorAmount(text: string, currency: string): bigint {
  const match = text.match(
    new RegExp(`Outstanding:\\s*${currency}\\s+(\\d+)\\.(\\d{2})`),
  );
  if (!match) {
    throw new Error(
      `Could not read ${currency} outstanding amount from: ${text}`,
    );
  }
  return BigInt(`${match[1]}${match[2]}`);
}

function formatMinorAmount(minor: bigint): string {
  const digits = minor.toString().padStart(3, '0');
  return `${digits.slice(0, -2)}.${digits.slice(-2)}`;
}

function requiredLastPathSegment(url: string, label: string): string {
  const value = new URL(url).pathname.split('/').at(-1);
  if (!value) {
    throw new Error(`${label} URL has no record ID: ${url}`);
  }
  return value;
}

async function openDebtusSettlement(
  page: Page,
  settlementURL: URL,
  spaceID: string,
  billID: string,
  testInfo: TestInfo,
  expectedIdentity?: DebtusSettlementIdentity,
): Promise<{ obligation: Locator; identity: DebtusSettlementIdentity }> {
  const statusRequestPromise = page.waitForRequest(
    (request) =>
      request.method() === 'GET' &&
      new URL(request.url()).pathname.endsWith(
        '/api4debtus/source-obligations',
      ),
    { timeout: 30_000 },
  );
  await page.goto(settlementURL.toString());
  await expect(page).toHaveURL(settlementURL.toString());
  const statusRequest = await statusRequestPromise;
  const statusResponse = await statusRequest.response();
  if (!statusResponse) {
    throw new Error(
      `debtus-source-status received no response: ${statusRequest.failure()?.errorText ?? 'unknown network error'}`,
    );
  }
  await expectSuccessfulResponse(
    'debtus-source-status',
    statusResponse,
    testInfo,
  );
  const status = (await statusResponse.json()) as DebtusSourceStatusResponse;
  expect(status.source).toEqual({
    namespace: 'splitus',
    spaceID,
    recordID: billID,
  });
  expect(status.obligations).toHaveLength(1);
  const settlementPage = page.locator('debtus-source-obligations-page').last();
  await expect(
    settlementPage.getByText('Who owes what', { exact: true }),
  ).toBeVisible({ timeout: 30_000 });
  const obligation = settlementPage.getByTestId('debtus-obligation');
  await expect(obligation).toHaveCount(1);
  const identity = {
    lineID: (await obligation.getAttribute('data-line-id')) ?? '',
    obligationID: (await obligation.getAttribute('data-obligation-id')) ?? '',
  };
  expect(identity.lineID).toBeTruthy();
  expect(identity.obligationID).toBeTruthy();
  expect(status.obligations?.[0]?.lineID).toBe(identity.lineID);
  expect(status.obligations?.[0]?.obligationIDs).toContain(
    identity.obligationID,
  );
  if (expectedIdentity) {
    expect(identity).toEqual(expectedIdentity);
  }
  return { obligation, identity };
}

async function selectDebtusRepayment(obligation: Locator): Promise<void> {
  const repaymentButton = obligation.getByRole('button', {
    name: 'Record repayment',
  });
  if (await repaymentButton.isVisible()) {
    await repaymentButton.click();
  }
  await expect(
    obligation.page().locator('ion-card-title').getByText('Record repayment', {
      exact: true,
    }),
  ).toBeVisible();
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
  const signedUp = await joinButton
    .waitFor({ state: 'visible', timeout: 5_000 })
    .then(() => true)
    .catch(() => false);
  if (!signedUp) {
    await expect(page.getByText(/auth\/email-already-in-use/)).toBeVisible();
    await page.getByText(/already have an account.*sign in/i).click();
    await page.locator('ion-input[label="Email"] input').fill(email);
    await page.locator('ion-input[label="Password"] input').fill(password);
    await page.getByRole('button', { name: 'Sign in with email' }).click();
  }
  await expect(joinButton).toBeVisible({ timeout: 20_000 });
  await joinButton.click();
  return { page, close: () => context.close() };
}

test.describe('real housemates invitation and bill journey', () => {
  test.describe.configure({ timeout: 300_000 });

  test('@authenticated owner creates Space -> invitee joins -> both settle the persisted utility bill', async ({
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
    const amount = '100.00';

    await ownerPage
      .context()
      .grantPermissions(['clipboard-read', 'clipboard-write']);
    await maybeResetOwnerPassword(
      ownerPage,
      ownerEmail,
      ownerPassword,
      testInfo,
    );
    await startGuestDraftAndSignIn(
      ownerPage,
      ownerEmail,
      ownerPassword,
      draftTitle,
      amount,
    );
    const spaceID = await createHousematesSpace(
      ownerPage,
      spaceTitle,
      testInfo,
    );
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
        invitee.page
          .locator('splitus-housemates-page')
          .getByText(inviteeName, { exact: true }),
      ).toBeVisible({ timeout: 20_000 });
      await expect(
        invitee.page.locator('sneat-members-list ion-item-sliding'),
      ).toHaveCount(2, { timeout: 20_000 });
      await openSpaceMenuPage(ownerPage, 'Housemates');
      await expect(
        ownerPage
          .locator('splitus-housemates-page')
          .getByText(inviteeName, { exact: true }),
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
      await ownerPage
        .locator('ion-segment-button[value="exact-amount"]')
        .click();
      const shareInputs = ownerPage
        .locator('ion-card')
        .filter({ hasText: 'Who owes what' })
        .locator('ion-input input');
      await expect(shareInputs).toHaveCount(2);
      await shareInputs.nth(0).fill('60.00');
      await shareInputs.nth(1).fill('40.00');
      await expect(
        ownerPage.getByText('Shares reconcile to the total. ✓', {
          exact: true,
        }),
      ).toBeVisible();
      await ownerPage.getByRole('button', { name: 'Record bill' }).click();

      await ownerPage.waitForURL(/\/space\/group\/[^/]+\/bill\/[^/?#]+$/, {
        timeout: 30_000,
      });
      const billURL = ownerPage.url();
      const billID = requiredLastPathSegment(billURL, 'Created bill');
      await expect(
        ownerPage.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible();
      await expect(
        ownerPage.getByText('100.00 EUR', { exact: true }).first(),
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
      const inviteeBillListResponse = invitee.page.waitForResponse(
        (response) =>
          response.request().method() === 'POST' &&
          new URL(response.url()).pathname.endsWith('/api4splitus/bills/list'),
        { timeout: 30_000 },
      );
      await invitee.page.reload();
      await expectSuccessfulResponse(
        'invitee-list-bills',
        await inviteeBillListResponse,
        testInfo,
      );
      await expect(
        invitee.page.getByText(draftTitle, { exact: true }).first(),
      ).toBeVisible({ timeout: 30_000 });
      await invitee.page.getByText(draftTitle, { exact: true }).first().click();
      await expect(invitee.page).toHaveURL(billURL);
      await expect(
        invitee.page.getByText('100.00 EUR', { exact: true }).first(),
      ).toBeVisible();
      await invitee.page.screenshot({
        path: testInfo.outputPath('invitee-bill-details.png'),
        fullPage: true,
      });

      // The invitee records a real partial repayment in Debtus. A cold read
      // proves the persisted outstanding amount and activity before the owner
      // opens the same source obligation independently.
      const debtusOrigin = settlementURL.origin;
      const inviteeDebtusPage = await invitee.page.context().newPage();
      await signInToDebtus(
        inviteeDebtusPage,
        debtusOrigin,
        inviteeEmail,
        inviteePassword,
      );
      let inviteeSettlement = await openDebtusSettlement(
        inviteeDebtusPage,
        settlementURL,
        spaceID,
        billID,
        testInfo,
      );
      const settlementIdentity = inviteeSettlement.identity;
      const initialOutstandingMinor = parseDisplayedMinorAmount(
        (await inviteeSettlement.obligation.textContent()) ?? '',
        'EUR',
      );
      const partialRepaymentMinor = 123n;
      expect(initialOutstandingMinor).toBeGreaterThan(partialRepaymentMinor);
      const remainingMinor = initialOutstandingMinor - partialRepaymentMinor;
      await selectDebtusRepayment(inviteeSettlement.obligation);
      await inviteeDebtusPage
        .locator('ion-input[label="Amount"] input')
        .fill(formatMinorAmount(partialRepaymentMinor));
      const partialResponse = inviteeDebtusPage.waitForResponse(
        (response) =>
          response.request().method() === 'POST' &&
          response.url().includes('/api4debtus/source-obligation-repayment'),
      );
      await inviteeDebtusPage
        .getByRole('button', { name: 'Record partial repayment' })
        .click();
      await expectSuccessfulResponse(
        'invitee-partial-repayment',
        await partialResponse,
        testInfo,
      );
      await expect(
        inviteeDebtusPage.getByText('Repayment recorded.', { exact: true }),
      ).toBeVisible();
      inviteeSettlement = await openDebtusSettlement(
        inviteeDebtusPage,
        settlementURL,
        spaceID,
        billID,
        testInfo,
        settlementIdentity,
      );
      await expect(inviteeSettlement.obligation).toContainText(
        `Outstanding: EUR ${formatMinorAmount(remainingMinor)}`,
      );
      await expect(
        inviteeDebtusPage.getByText('EUR 1.23', { exact: true }),
      ).toBeVisible();

      // The owner sees the invitee's persisted partial repayment, records the
      // exact remainder, then both actors cold-read the settled obligation.
      const ownerDebtusPage = await ownerPage.context().newPage();
      await signInToDebtus(
        ownerDebtusPage,
        debtusOrigin,
        ownerEmail,
        ownerPassword,
      );
      let ownerSettlement = await openDebtusSettlement(
        ownerDebtusPage,
        settlementURL,
        spaceID,
        billID,
        testInfo,
        settlementIdentity,
      );
      await expect(ownerSettlement.obligation).toContainText(
        `Outstanding: EUR ${formatMinorAmount(remainingMinor)}`,
      );
      await expect(
        ownerDebtusPage.getByText('EUR 1.23', { exact: true }),
      ).toBeVisible();
      await selectDebtusRepayment(ownerSettlement.obligation);
      await ownerDebtusPage
        .getByRole('button', { name: 'Use full outstanding amount' })
        .click();
      const fullResponse = ownerDebtusPage.waitForResponse(
        (response) =>
          response.request().method() === 'POST' &&
          response.url().includes('/api4debtus/source-obligation-repayment'),
      );
      await ownerDebtusPage
        .getByRole('button', { name: 'Record full repayment' })
        .click();
      await expectSuccessfulResponse(
        'owner-full-repayment',
        await fullResponse,
        testInfo,
      );
      await expect(
        ownerDebtusPage.getByText('Repayment recorded.', { exact: true }),
      ).toBeVisible();
      ownerSettlement = await openDebtusSettlement(
        ownerDebtusPage,
        settlementURL,
        spaceID,
        billID,
        testInfo,
        settlementIdentity,
      );
      await expect(ownerSettlement.obligation).toContainText(
        'Outstanding: EUR 0.00',
      );
      await expect(
        ownerSettlement.obligation.getByText('settled', { exact: true }),
      ).toBeVisible();
      await expect(
        ownerDebtusPage.getByText(`EUR ${formatMinorAmount(remainingMinor)}`, {
          exact: true,
        }),
      ).toBeVisible();

      await ownerDebtusPage
        .getByRole('link', { name: 'Back to this bill in Splitus' })
        .click();
      await ownerDebtusPage.waitForURL(
        new RegExp(
          `/space/group/${encodeURIComponent(spaceID)}/bill/${encodeURIComponent(billID)}(?:[/?#]|$)`,
        ),
      );
      await expect(
        ownerDebtusPage.getByText('Debtus status: settled', { exact: true }),
      ).toBeVisible({ timeout: 30_000 });

      inviteeSettlement = await openDebtusSettlement(
        inviteeDebtusPage,
        settlementURL,
        spaceID,
        billID,
        testInfo,
        settlementIdentity,
      );
      await expect(inviteeSettlement.obligation).toContainText(
        'Outstanding: EUR 0.00',
      );
      await expect(
        inviteeSettlement.obligation.getByText('settled', { exact: true }),
      ).toBeVisible();
      await expect(
        inviteeDebtusPage.getByText(
          `EUR ${formatMinorAmount(remainingMinor)}`,
          { exact: true },
        ),
      ).toBeVisible();
      await inviteeDebtusPage
        .getByRole('link', { name: 'Back to this bill in Splitus' })
        .click();
      await inviteeDebtusPage.waitForURL(
        new RegExp(
          `/space/group/${encodeURIComponent(spaceID)}/bill/${encodeURIComponent(billID)}(?:[/?#]|$)`,
        ),
      );
      await expect(
        inviteeDebtusPage.getByText('Debtus status: settled', { exact: true }),
      ).toBeVisible({ timeout: 30_000 });
      await ownerDebtusPage.screenshot({
        path: testInfo.outputPath('owner-splitus-settled.png'),
        fullPage: true,
      });
      await inviteeDebtusPage.screenshot({
        path: testInfo.outputPath('invitee-splitus-settled.png'),
        fullPage: true,
      });
      console.info(
        'SPLITUS_E2E_RECEIPT',
        JSON.stringify({
          spaceID,
          billID,
          inviteeEmail,
          settlementIdentity,
          initialOutstanding: `EUR ${formatMinorAmount(initialOutstandingMinor)}`,
          partialRepayment: 'EUR 1.23',
          fullRepayment: `EUR ${formatMinorAmount(remainingMinor)}`,
        }),
      );
    } finally {
      await invitee.close();
    }
  });
});
