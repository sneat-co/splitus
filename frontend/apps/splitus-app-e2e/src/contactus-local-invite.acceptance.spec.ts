import { expect, Page, test } from '@playwright/test';

function required(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new Error(`${name} is required`);
  }
  return value;
}

async function signIn(
  page: Page,
  email: string,
  password: string,
): Promise<void> {
  await page.goto('/login');
  await page.locator('ion-segment-button[value="in"]').click();
  await page.locator('ion-input[name="email"] input').fill(email);
  await page.locator('ion-input[type="password"] input').fill(password);
  await page.getByRole('button', { name: /Sign in.*with password/ }).click();
  await page.waitForURL(/\/$/);
}

test('@authenticated real Contactus invite request creates one invitation and joins a second account', async ({
  browser,
}, testInfo) => {
  test.setTimeout(120_000);
  const ownerEmail = required('SPLITUS_E2E_EMAIL');
  const ownerPassword = required('SPLITUS_E2E_PASSWORD');
  const inviteeEmail = required('SPLITUS_E2E_INVITEE_EMAIL');
  const inviteePassword = required('SPLITUS_E2E_INVITEE_PASSWORD');
  const spaceID = required('SPLITUS_E2E_SPACE_ID');
  const inviteeName = required('SPLITUS_E2E_INVITEE_NAME');
  const membersURL = `/space/group/${encodeURIComponent(spaceID)}/members`;

  const ownerContext = await browser.newContext({
    permissions: ['clipboard-read', 'clipboard-write'],
  });
  const ownerPage = await ownerContext.newPage();
  const mutationRequests: Array<{
    readonly url: string;
    readonly body: Record<string, unknown>;
  }> = [];
  ownerPage.on('request', (request) => {
    if (
      request.method() === 'POST' &&
      (request.url().includes('/contactus/create_member') ||
        request.url().includes('/invites/create_invite_for_member'))
    ) {
      mutationRequests.push({
        url: request.url(),
        body: request.postDataJSON() as Record<string, unknown>,
      });
    }
  });
  const inviteeContext = await browser.newContext();
  const inviteePage = await inviteeContext.newPage();
  try {
    await signIn(ownerPage, ownerEmail, ownerPassword);
    await ownerPage.goto(membersURL);
    await ownerPage
      .locator('#main')
      .getByRole('link', { name: 'Invite housemate' })
      .click();
    await ownerPage
      .locator('ion-input[label="First name"] input')
      .fill(inviteeName);
    await ownerPage
      .locator('ion-input[label^="Email (optional"] input')
      .fill(inviteeEmail);
    const inviteResponse = ownerPage.waitForResponse(
      (response) =>
        response.request().method() === 'POST' &&
        response.url().includes('/invites/create_invite_for_member'),
    );
    await ownerPage.getByRole('button', { name: 'Create invite link' }).click();
    const response = await inviteResponse;
    expect(response.ok(), `${response.status()}: ${(await response.text()).slice(0, 4096)}`).toBe(true);
    const inviteURL =
      (await ownerPage.locator('code').textContent())?.trim() ?? '';
    expect(inviteURL).toMatch(/\/join\/group\?id=.+#pin=.+/);
    const memberRequests = mutationRequests.filter(({ url }) =>
      url.includes('/contactus/create_member'),
    );
    const inviteRequests = mutationRequests.filter(({ url }) =>
      url.includes('/invites/create_invite_for_member'),
    );
    expect(memberRequests).toHaveLength(1);
    expect(inviteRequests).toHaveLength(1);
    const inviteBody = inviteRequests[0].body;
    const inviteTo = inviteBody['to'] as Record<string, unknown>;
    expect(inviteBody['contactID']).toBeTruthy();
    expect(inviteTo['contactID']).toBe(inviteBody['contactID']);
    expect(inviteTo['memberID']).toBeUndefined();
    await ownerPage.getByRole('button', { name: 'Copy link' }).click();
    await expect(
      ownerPage.getByRole('button', { name: 'Copied!' }),
    ).toBeVisible();

    await inviteePage.goto(inviteURL);
    await expect(inviteePage.getByText(/you are invited/i)).toBeVisible();
    await inviteePage
      .locator('ion-input[label="Email"] input')
      .fill(inviteeEmail);
    await inviteePage
      .locator('ion-input[label="Password"] input')
      .fill(inviteePassword);
    await inviteePage
      .getByRole('button', { name: 'Sign up with email' })
      .click();
    const joinButton = inviteePage.getByRole('button', { name: /^Join / });
    await expect(joinButton).toBeVisible({ timeout: 20_000 });
    await joinButton.click();
    await inviteePage.waitForURL(new RegExp(`/space/group/${spaceID}(?:/|$)`), {
      timeout: 30_000,
    });

    await inviteePage.goto(membersURL);
    await expect(
      inviteePage.getByText(inviteeName, { exact: true }).first(),
    ).toBeVisible({ timeout: 20_000 });
    await ownerPage.goto(membersURL);
    await expect(
      ownerPage.getByText(inviteeName, { exact: true }).first(),
    ).toBeVisible({ timeout: 20_000 });
    await ownerPage.screenshot({
      path: testInfo.outputPath('owner-members-after-join.png'),
      fullPage: true,
    });
    await inviteePage.screenshot({
      path: testInfo.outputPath('invitee-members-after-join.png'),
      fullPage: true,
    });
    console.info(
      'CONTACTUS_LOCAL_INVITE_RECEIPT',
      JSON.stringify({ spaceID, inviteeEmail, inviteeName }),
    );
  } finally {
    await ownerContext.close();
    await inviteeContext.close();
  }
});
