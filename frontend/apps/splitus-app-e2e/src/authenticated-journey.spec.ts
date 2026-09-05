import { expect, Page, test } from '@playwright/test';

function requiredEnvironment(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new Error(`${name} is required for the authenticated live journey`);
  }
  return value;
}

async function pickIonSelectOption(
  page: Page,
  testID: string,
  optionText: string,
): Promise<void> {
  await page.getByTestId(testID).click();
  const option = page
    .locator('ion-popover ion-radio')
    .filter({ hasText: optionText });
  await option.click();
  await expect(page.locator('ion-popover')).toHaveCount(0);
}

test.describe('real housemates bill journey', () => {
  test('@authenticated draft -> sign in -> housemates Space -> utility bill -> Debtus -> cold reload', async ({
    page,
  }) => {
    const email = requiredEnvironment('SPLITUS_E2E_EMAIL');
    const password = requiredEnvironment('SPLITUS_E2E_PASSWORD');
    const spaceTitle = requiredEnvironment('SPLITUS_E2E_HOUSEMATES_SPACE_TITLE');
    const firstHousemate = requiredEnvironment('SPLITUS_E2E_CONTACT_1_TITLE');
    const secondHousemate = requiredEnvironment('SPLITUS_E2E_CONTACT_2_TITLE');
    const title = `Electricity ${new Date().toISOString()}`;
    const amount = '123.45';

    await page.goto('/start-bill');
    await page.locator('ion-input[label="Title (optional)"] input').fill(title);
    await page.locator('ion-input[label="Amount"] input').fill(amount);
    await page.getByRole('button', { name: 'Continue' }).click();

    await page.waitForURL(/\/login(?:[/?#]|$)/);
    await page.locator('ion-segment-button[value="in"]').click();
    await page.locator('ion-input[name="email"] input').fill(email);
    await page.locator('ion-input[type="password"] input').fill(password);
    await page.getByRole('button', { name: /Sign in.*with password/ }).click();

    const spaceRow = page
      .locator('sneat-spaces-list ion-item')
      .filter({ hasText: spaceTitle });
    await expect(spaceRow).toBeVisible();
    await spaceRow.click();

    await page.waitForURL(/\/space\/group\/[^/]+\/new-bill(?:[/?#]|$)/);
    await expect(
      page.locator('ion-input[label="Title (optional)"] input'),
    ).toHaveValue(title);
    await expect(page.locator('ion-input[label="Amount paid"] input')).toHaveValue(
      amount,
    );

    await pickIonSelectOption(page, 'bill-kind', 'Utility bill');
    await pickIonSelectOption(page, 'utility-kind', 'Electricity');
    await page.getByTestId('provider-name').locator('input').fill('Electric Ireland');
    await page.getByTestId('period-start').locator('input').fill('2026-08-01');
    await page.getByTestId('period-end').locator('input').fill('2026-08-31');

    for (const contactTitle of [firstHousemate, secondHousemate]) {
      const contact = page.locator('ion-checkbox').filter({ hasText: contactTitle });
      await expect(contact).toBeVisible();
      await contact.click();
    }
    await page.getByRole('button', { name: 'Record bill' }).click();

    await page.waitForURL(/\/space\/group\/[^/]+\/bill\/[^/?#]+$/);
    const createdURL = page.url();
    await expect(page.getByText(title, { exact: true }).first()).toBeVisible();
    await expect(page.getByText('123.45 EUR', { exact: false })).toBeVisible();
    await expect(page.getByText('Electric Ireland', { exact: false })).toBeVisible();
    await expect(page.getByText(firstHousemate, { exact: true }).first()).toBeVisible();
    await expect(page.getByText(secondHousemate, { exact: true }).first()).toBeVisible();

    const settlement = page.getByRole('link', { name: 'Settle in Debtus' });
    await expect(settlement).toBeVisible({ timeout: 30_000 });
    await expect(settlement).toHaveAttribute('href', /sourceNamespace=splitus/);

    await page.reload();
    await expect(page).toHaveURL(createdURL);
    await expect(page.getByText(title, { exact: true }).first()).toBeVisible();

    await page.getByRole('button', { name: /back/i }).click();
    await page.waitForURL(/\/space\/group\/[^/]+\/bills$/);
    await expect(page.getByText(title, { exact: true })).toBeVisible();
  });
});
